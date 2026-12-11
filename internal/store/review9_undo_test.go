package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestReview9DeferredUndoCapacityAndSnapshot(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Subscribe(ctx, Member{Actor: "https://other.example/actor", Host: "other.example", Inbox: "https://other.example/inbox", FollowID: "https://other.example/follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 5; n++ {
		c := incoming(fmt.Sprintf("undo-window-%d", n), "Create")
		c.Object = fmt.Sprintf("https://source.example/undo-note-%d", n)
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	for n := 0; n < 65; n++ {
		if _, err := s.db.Exec("INSERT INTO messages(id,kind,body,created) VALUES(?,'Accept',x'',unixepoch())", fmt.Sprintf("undo-padding-%d", n)); err != nil {
			t.Fatal(err)
		}
	}
	s.undoLimit, s.undoDestinationLimit = 2, 1
	if err := s.Undo(ctx, "https://source.example/undo-follow", "https://source.example/actor", "https://source.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 30; n++ {
		if err := s.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var pending, deferred, complete int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.state IN ('pending','queued')").Scan(&pending); err != nil || pending != 2 {
		t.Fatal("Undo fanout ignored bounded capacity", pending, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM deferred_undos").Scan(&deferred); err != nil || deferred != 8 {
		t.Fatal("deferred recipients lost", deferred, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed<>0").Scan(&complete); err != nil || complete != 0 {
		t.Fatal("unfinished notifications reported complete", complete, err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) == 0 || events[0].Completed {
		t.Fatal("administration completed while deferred Undo remains", err)
	}
	path := filepath.Join(t.TempDir(), "undo-snapshot.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, path, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.undoLimit, r.undoDestinationLimit = 2, 1
	for n := 0; n < 30; n++ {
		if _, err := r.db.Exec(`UPDATE deliveries SET state='sent' WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE kind='Undo')`); err != nil {
			t.Fatal(err)
		}
		if err := r.RecountCapacity(ctx); err != nil {
			t.Fatal(err)
		}
		if err := r.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var total int
	if err := r.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo'").Scan(&total); err != nil || total != 10 {
		t.Fatal("snapshot replay lost or duplicated Undo", total, err)
	}
	if err := r.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed<>0").Scan(&complete); err != nil || complete != 1 {
		t.Fatal("drained task did not complete", complete, err)
	}
}

func TestReview9ActorDeferredUndoRetainsFrozenTuple(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	for n := 0; n < 3; n++ {
		next := c
		next.ID = fmt.Sprintf("https://source.example/actor-undo-%d", n)
		next.Object = fmt.Sprintf("https://source.example/actor-note-%d", n)
		if err := s.Ingest(ctx, next); err != nil {
			t.Fatal(err)
		}
	}
	s.undoLimit, s.undoDestinationLimit = 1, 1
	stagedDelete(t, s, c)
	for n := 0; n < 40; n++ {
		if err := s.AdvanceActorDeletions(ctx, 128); err != nil {
			t.Fatal(err)
		}
	}
	var candidates, deferred int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellation_members").Scan(&candidates); err != nil || candidates != 0 {
		t.Fatal("frozen candidate cleanup did not progress", candidates, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM deferred_undos WHERE task_kind='actor' AND recipient_follow='https://destination.example/follow' AND inbox='https://destination.example/inbox'`).Scan(&deferred); err != nil || deferred != 3 {
		t.Fatal("deferred Undo lost frozen identity", deferred, err)
	}
	if err := s.Undo(ctx, "https://destination.example/undo-follow", "https://destination.example/actor", "https://destination.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, Member{Actor: "https://destination.example/actor", Host: "destination.example", Inbox: "https://destination.example/new-inbox", FollowID: "https://destination.example/new-follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 10; n++ {
		if err := s.AdvanceActorDeletions(ctx, 128); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.QueryRow("SELECT count(*) FROM deferred_undos WHERE task_kind='actor'").Scan(&deferred); err != nil || deferred != 0 {
		t.Fatal("obsolete candidate did not retire", deferred, err)
	}
	var inherited int
	if err := s.db.QueryRow(`SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.recipient_follow='https://destination.example/new-follow'`).Scan(&inherited); err != nil || inherited != 0 {
		t.Fatal("new Follow inherited old notification", inherited, err)
	}
}
