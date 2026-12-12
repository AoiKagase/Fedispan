package store

import (
	"context"
	"testing"
	"time"
)

func TestActorDeleteDeadlinePriorityYieldsToCleanup(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	if _, err := s.db.Exec("UPDATE actor_cancellations SET touched=CASE WHEN notification_message='' THEN 1 ELSE 2 END"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceActorDeletions(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	var touched int
	if err := s.db.QueryRow("SELECT touched FROM actor_cancellations WHERE notification_message=?", d.ID).Scan(&touched); err != nil || touched != 3 {
		t.Fatal("deadline notification not prioritized", touched, err)
	}
	if err := s.AdvanceActorDeletions(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT touched FROM actor_cancellations WHERE notification_message=''").Scan(&touched); err != nil || touched != 4 {
		t.Fatal("cleanup starved", touched, err)
	}
}

func TestOriginalCleanupScheduleTracksRetryAndExpiry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("scheduled-original", "Create")
	c.Mode, c.Signature, c.Body = "original", "fixture", []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("missing delivery", err)
	}
	check := func(want int) {
		t.Helper()
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM original_cleanup_due WHERE message_id=?", c.ID).Scan(&n); err != nil || n != want {
			t.Fatal("cleanup scheduling mismatch", n, want, err)
		}
	}
	check(1)
	if err = s.Finish(ctx, jobs[0], "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	check(0)
	if err = s.Retry(ctx, jobs[0].DeliveryID); err != nil {
		t.Fatal(err)
	}
	check(1)
	if _, err = s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", c.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.CleanupOriginals(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestFinishDoesNotCleanUnrelatedOriginal(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("local-finish", "Create")
	c.Mode, c.Signature, c.Body = "original", "fixture", []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("missing delivery", err)
	}
	if _, err = s.db.Exec(`INSERT INTO messages(id,kind,body,created,mode,original_expires) VALUES('unrelated-original','Delete',x'7b7d',1,'original',1);
 CREATE TRIGGER reject_unrelated_cleanup BEFORE UPDATE OF body ON messages WHEN OLD.id='unrelated-original' BEGIN SELECT RAISE(ABORT,'unrelated cleanup'); END;`); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(ctx, jobs[0], "sent", ""); err != nil {
		t.Fatal("Finish touched unrelated history", err)
	}
	var n int
	if err = s.db.QueryRow("SELECT length(body) FROM messages WHERE id=?", c.ID).Scan(&n); err != nil || n != 0 {
		t.Fatal("local body retained", n, err)
	}
}

func TestSmallActorDeleteGCUsesRealActorReference(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("small-gc-create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	d := incoming("small-gc-delete", "Delete")
	d.Actor, d.Author, d.Object = c.Actor, c.Actor, c.Actor
	d.Mode, d.Signature, d.Body = "original", "fixture", []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE deliveries SET state='sent'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, time.Now().Add(90*24*time.Hour), 7, 30, 1000); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE id=?", d.ID).Scan(&n); err != nil || n != 0 {
		t.Fatal("Actor Delete message retained", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM actor_deletions WHERE actor=?", c.Actor).Scan(&n); err != nil || n != 1 {
		t.Fatal("Actor deletion barrier lost", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM actor_notification_results WHERE notification=? AND result='sent' AND finalized>0", d.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("recipient result lost after GC", n, err)
	}
}

func TestExpiredActorDeleteRecipientEvidenceSurvivesGC(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
	if err := s.Cleanup(context.Background(), time.Now().Add(90*24*time.Hour), 7, 30, 1000); err != nil {
		t.Fatal(err)
	}
	var recipient, follow, inbox, result string
	if err := s.db.QueryRow("SELECT recipient,follow_id,inbox,result FROM actor_notification_results WHERE notification=? AND audience=1", d.ID).Scan(&recipient, &follow, &inbox, &result); err != nil {
		t.Fatal(err)
	}
	if recipient != "https://destination.example/actor" || follow != "https://destination.example/follow" || inbox != "https://destination.example/inbox" || result != "expired" {
		t.Fatal("frozen recipient evidence changed")
	}
}
