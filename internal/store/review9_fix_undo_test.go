package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestReview9FixUndoOverflowStillCompletesCancellation(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	review9WindowJobs(t, s, 1)
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('undo-overflow','Undo',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<10001)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'undo-overflow-'||x,'undo-overflow','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM n;`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecountCapacity(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://source.example/overflow-undo", "https://source.example/actor", "https://source.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	s.ConfigureStorage(StorageLimits{MaxDatabaseBytes: 1})
	for n := 0; n < 30; n++ {
		if err := s.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var complete, deferred int
	if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed<>0").Scan(&complete); err != nil || complete != 1 {
		t.Fatal("overflow pinned cancellation", complete, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM deferred_undos").Scan(&deferred); err != nil || deferred != 0 {
		t.Fatal("new Undo was deferred", deferred, err)
	}
}

func TestReview9FixLegacyDeferredUndoResumes(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := stageMembershipTx(ctx, tx, "https://source.example/actor", "https://source.example/follow", "left", "remote_unfollow"); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO deferred_undos SELECT 'membership',cast(c.event_id AS TEXT),d.message_id,d.recipient,d.recipient_follow,d.inbox,unixepoch() FROM membership_cancellations c CROSS JOIN deliveries d WHERE d.id=?;
 UPDATE membership_cancellations SET phase='undo_wait';PRAGMA user_version=19;`, j.DeliveryID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for n := 0; n < 10; n++ {
		if err := r.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var pending, complete int
	if err := r.db.QueryRow("SELECT count(*) FROM deferred_undos").Scan(&pending); err != nil || pending != 0 {
		t.Fatal(pending, err)
	}
	if err := r.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed<>0").Scan(&complete); err != nil || complete != 1 {
		t.Fatal(complete, err)
	}
	if err := r.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.state='pending'").Scan(&pending); err != nil || pending != 1 {
		t.Fatal("legacy Undo lost", pending, err)
	}
}

func TestReview9FixUndoTenStoppedDestinations(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	for n := 0; n < 10; n++ {
		host := fmt.Sprintf("stopped-%02d.example", n)
		if err := s.Subscribe(ctx, Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: s.base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<1100)
 INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode) SELECT 'undo-anchor-'||x,m.kind,m.body,m.source_actor,m.source_follow,m.object_ref,m.created,m.mode FROM n CROSS JOIN deliveries d JOIN messages m ON m.id=d.message_id WHERE d.id=?;
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated)
 SELECT m.id||'-'||r.host,m.id,r.actor,r.follow_id,r.inbox,'sent',unixepoch(),unixepoch() FROM messages m CROSS JOIN members r WHERE m.id LIKE 'undo-anchor-%' AND r.actor<>'https://source.example/actor';`, j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	// A removable terminal row with no public-object retention barrier proves
	// the actual delivery GC is paused and later resumes.
	if _, err := s.db.Exec("INSERT INTO messages(id,kind,body,created) VALUES('gc-resume','Accept',x'',unixepoch()-40*86400); INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated) VALUES('gc-resume','gc-resume','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox','sent',unixepoch()-40*86400,unixepoch()-40*86400)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://source.example/scale-undo", "https://source.example/actor", "https://source.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, time.Now(), 7, 7, 1000); err != nil {
		t.Fatal(err)
	}
	var retained int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE id='gc-resume'").Scan(&retained); err != nil || retained != 1 {
		t.Fatal("GC did not stop during cancellation", retained, err)
	}
	for n := 0; n < 500; n++ {
		if err := s.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
		var done int
		if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed=0").Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done == 0 {
			break
		}
		if n == 499 {
			t.Fatal("cancellation still pinned")
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.recipient='https://destination.example/actor'`).Scan(&count); err != nil || count < 1100 {
		t.Fatal("healthy destination Undo missing", count, err)
	}
	s.EnableEnqueueWindows()
	candidates, err := s.PrepareEnqueue(ctx, now(), 128)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range candidates {
		var recipient string
		if err := s.db.QueryRow("SELECT recipient FROM deliveries WHERE id=?", c.Job.DeliveryID).Scan(&recipient); err != nil {
			t.Fatal(err)
		}
		found = found || recipient == "https://destination.example/actor"
	}
	if !found {
		t.Fatal("healthy Undo not admitted")
	}
	if err := s.Cleanup(ctx, time.Now(), 7, 7, 1000); err != nil {
		t.Fatal("GC did not resume", err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE id='gc-resume'").Scan(&retained); err != nil || retained != 0 {
		t.Fatal("terminal row survived resumed GC", retained, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE id='gc-resume'").Scan(&retained); err != nil || retained != 0 {
		t.Fatal("orphan message survived resumed GC", retained, err)
	}
}
