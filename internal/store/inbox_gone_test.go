package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"example.com/fedispan/internal/jobqueue"
)

type goneHandler interface {
	HandleInboxGone(context.Context, Delivery) (bool, error)
}

func TestInboxGoneLifecycleScopeAndRestore(t *testing.T) {
	s, d, h := goneFixture(t)
	ctx := context.Background()
	// Destination contributes a boost of somebody else's public object.
	boost := IncomingActivity{ID: "https://destination.example/boost", Actor: "https://destination.example/bot", Author: "https://source.example/alice", Host: "destination.example", Kind: "Announce", Object: "https://source.example/note", Mode: "reference", Public: true}
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	// A legitimate pending control original from that source survives termination.
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,original_expires) VALUES('control','Delete',x'7b7d',?,?,?,unixepoch(),'original',unixepoch()+3600)`, d.Recipient, d.RecipientFollow, boost.Object); err != nil {
		t.Fatal(err)
	}
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		return insertDelivery(ctx, tx, "control", Member{Actor: "https://source.example/actor", FollowID: "https://source.example/follow", Inbox: "https://source.example/inbox"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO lifecycle_tombstones VALUES('historical','owner','Delete',unixepoch())"); err != nil {
		t.Fatal(err)
	}
	if changed, err := h.HandleInboxGone(ctx, d); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if err := s.Publish(ctx, "https://source.example/after-gone", "https://source.example/alice", "source.example", "https://source.example/after-gone/n"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", boost.Object).Scan(&state); err != nil || state != "public" {
		t.Fatal("termination withdrew another author's object", state, err)
	}
	if err := s.db.QueryRow("SELECT state FROM activity_sources WHERE id='https://source.example/create'").Scan(&state); err != nil || state != "active" {
		t.Fatal("unrelated source cancelled", state, err)
	}
	var n int
	if err := s.db.QueryRow("SELECT length(body) FROM messages WHERE id='control'").Scan(&n); err != nil || n != 2 {
		t.Fatal("control original erased", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM lifecycle_tombstones WHERE target='historical'").Scan(&n); err != nil || n != 1 {
		t.Fatal("tombstone lost", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM delivery_versions WHERE delivery_id=? AND http_success=0 AND attempted>0", d.Job.DeliveryID).Scan(&n); err != nil || n != 1 {
		t.Fatal("attempt barrier lost or invented HTTP success", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND state IN ('pending','queued')", d.Recipient).Scan(&n); err != nil || n != 0 {
		t.Fatal("work sent to vanished inbox", n, err)
	}
	// Other peers can still receive control traffic after this membership leaves.
	var controlJob jobqueue.Job
	if err := s.db.QueryRow("SELECT id,generation FROM deliveries WHERE message_id='control'").Scan(&controlJob.DeliveryID, &controlJob.Generation); err != nil {
		t.Fatal(err)
	}
	control, err := s.Delivery(ctx, controlJob)
	if err != nil {
		t.Fatal(err)
	}
	if eligible, err := s.Eligible(ctx, control); err != nil || !eligible {
		t.Fatal("valid control stopped at another peer", eligible, err)
	}
	// Persisted termination must survive a SQLite snapshot and Redis-independent replay.
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if changed, err := restored.HandleInboxGone(ctx, d); err != nil || changed {
		t.Fatal("restored transition replayed", changed, err)
	}
	events, err := restored.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Reason != "inbox_gone" || events[0].FollowID != d.RecipientFollow || events[0].Created.IsZero() {
		t.Fatal(events, err)
	}
}

func TestInboxGoneMigrationV10(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	ctx := context.Background()
	path := s.path
	if _, err := s.db.Exec("DROP TABLE membership_events; PRAGMA user_version=10"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	events, err := migrated.MembershipEvents(ctx)
	if err != nil || len(events) != 0 {
		t.Fatal("migration fabricated history", events, err)
	}
	members, err := migrated.Members(ctx)
	if err != nil || len(members) != 2 {
		t.Fatal(members, err)
	}
	for _, m := range members {
		if m.State != "approved" {
			t.Fatal("migration changed membership", m)
		}
	}
}

func goneFixture(t *testing.T) (*Store, Delivery, goneHandler) {
	t.Helper()
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Ingest(ctx, incoming("create", "Create")); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	if allowed, err := s.BeginAttempt(ctx, d.Job); err != nil || !allowed {
		t.Fatal("fixture cannot begin delivery", allowed, err)
	}
	h, ok := any(s).(goneHandler)
	if !ok {
		t.Fatal("transactional Gone handler unavailable")
	}
	return s, d, h
}

func TestInboxGoneSnapshotAndLedgerGuards(t *testing.T) {
	for _, change := range []string{"actor", "inbox", "follow", "job generation", "sent", "dead", "cancelled", "current inbox", "current follow", "suspend", "superseded"} {
		t.Run(change, func(t *testing.T) {
			s, d, h := goneFixture(t)
			ctx := context.Background()
			job := d.Job
			switch change {
			case "actor":
				d.Recipient = "https://destination.example/users/alice"
			case "inbox":
				d.Inbox = "https://destination.example/users/alice/inbox"
			case "follow":
				d.RecipientFollow = "other"
			case "job generation":
				d.Job.Generation++
			case "sent", "dead", "cancelled":
				if err := s.Finish(ctx, job, change, ""); err != nil {
					t.Fatal(err)
				}
			case "current inbox":
				if _, err := s.db.Exec("UPDATE members SET inbox=inbox||'/new' WHERE actor=?", d.Recipient); err != nil {
					t.Fatal(err)
				}
			case "current follow":
				if _, err := s.db.Exec("UPDATE members SET follow_id=follow_id||'/new' WHERE actor=?", d.Recipient); err != nil {
					t.Fatal(err)
				}
			case "suspend":
				if err := s.Suspend(ctx, d.Recipient); err != nil {
					t.Fatal(err)
				}
			case "superseded":
				if _, err := s.db.Exec("UPDATE activity_sources SET state='superseded'"); err != nil {
					t.Fatal(err)
				}
			}
			beforeMembers, err := s.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			beforeDelivery, err := s.Delivery(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			changed, err := h.HandleInboxGone(ctx, d)
			if err != nil || changed {
				t.Fatal("invalid snapshot terminated enrollment", changed, err)
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM membership_events WHERE reason='inbox_gone'").Scan(&n); err != nil || n != 0 {
				t.Fatal(n, err)
			}
			afterMembers, err := s.Members(ctx)
			if err != nil || !reflect.DeepEqual(beforeMembers, afterMembers) {
				t.Fatal("guard mutated membership", afterMembers, err)
			}
			afterDelivery, err := s.Delivery(ctx, job)
			if err != nil || afterDelivery.State != beforeDelivery.State {
				t.Fatal("guard overwrote delivery", afterDelivery.State, err)
			}
		})
	}
}

func TestInboxGoneAtomicRollbackAndIdempotency(t *testing.T) {
	s, d, h := goneFixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`CREATE TRIGGER fail_gone BEFORE INSERT ON membership_events BEGIN SELECT RAISE(ABORT,'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if changed, err := h.HandleInboxGone(ctx, d); err == nil || changed {
		t.Fatal("failed transaction reported success", changed, err)
	}
	current, err := s.Delivery(ctx, d.Job)
	if err != nil || current.State != "pending" {
		t.Fatal("partial commit", current.State, err)
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM members WHERE actor=?", d.Recipient).Scan(&state); err != nil || state != "approved" {
		t.Fatal(state, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_gone"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.HandleInboxGone(ctx, d); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM membership_events WHERE reason='inbox_gone'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	current, err = s.Delivery(ctx, d.Job)
	if err != nil || current.State != "dead" {
		t.Fatal(current.State, err)
	}
	stats, err := s.AggregateLifecycle(ctx)
	if err != nil || stats["inbox_gone_total"] != 1 {
		t.Fatal(stats, err)
	}
	if err := s.Retry(ctx, d.Job.DeliveryID); err == nil {
		t.Fatal("retry resurrected departed enrollment")
	}
}
