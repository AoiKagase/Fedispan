package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func stagedOriginalDelete(t *testing.T) (*Store, IncomingActivity) {
	t.Helper()
	s, c := stagedActorFixture(t)
	d := stagedDelete(t, s, c)
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return s, d
}

func TestActorDeleteSparseSnapshotKeepsCursor(t *testing.T) {
	s, c := stagedActorFixture(t)
	second := incoming("second-sparse-create", "Create")
	second.Object = "https://source.example/second-sparse-note"
	if err := s.Ingest(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"messages", "deliveries", "activity_sources", "objects", "lifecycle_recipients", "activity_recipients"} {
		if _, err := s.db.Exec("UPDATE " + table + " SET rowid=1000000+rowid*100"); err != nil {
			t.Fatal(err)
		}
	}
	stagedDelete(t, s, c)
	if err := s.AdvanceActorDeletions(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "sparse.sqlite")
	if err := s.Snapshot(context.Background(), snapshot); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(context.Background(), snapshot, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	drainActorDeletions(t, restored)
	var state string
	if err := restored.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal("snapshot rowid renumbering skipped cancellation", state, err)
	}
	var undos int
	if err := restored.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&undos); err != nil || undos != 2 {
		t.Fatal("snapshot skipped remaining reference after durable cursor", undos, err)
	}
}

func TestActorDeleteExpiredNotificationIsDurable(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
	stats, err := s.AggregateLifecycle(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats["actor_notification_expired_recipients"] != 1 {
		t.Fatalf("expired notification silently completed: missed recipients=%d", stats["actor_notification_expired_recipients"])
	}
	var deliveries int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&deliveries); err != nil || deliveries != 0 {
		t.Fatal("expired original expanded", deliveries, err)
	}
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(context.Background(), path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.Cleanup(context.Background(), time.Now().Add(90*24*time.Hour), 7, 30, 1000); err != nil {
		t.Fatal(err)
	}
	stats, err = restored.AggregateLifecycle(context.Background())
	if err != nil || stats["actor_notification_expired_recipients"] != 1 {
		t.Fatal("expiry evidence lost after reopen/GC", stats, err)
	}
}

func TestActorDeleteExpiredNotificationKeepsFrozenEnrollment(t *testing.T) {
	for _, change := range []string{"follow_id=follow_id||'/next'", "inbox='https://destination.example/new-inbox'", "state='left'"} {
		t.Run(change, func(t *testing.T) {
			s, d := stagedOriginalDelete(t)
			if _, err := s.db.Exec("UPDATE members SET "+change+" WHERE host='destination.example'; UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
				t.Fatal(err)
			}
			drainActorDeletions(t, s)
			stats, err := s.AggregateLifecycle(context.Background())
			if err != nil || stats["actor_notification_expired_recipients"] != 0 || stats["actor_notification_expanded_recipients"] != 0 {
				t.Fatal("old enrollment counted or retargeted", stats, err)
			}
		})
	}
}

func TestActorDeleteNotificationDeliveryStatesSurviveGC(t *testing.T) {
	for _, state := range []string{"pending", "queued", "sent", "dead", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			s, d := stagedOriginalDelete(t)
			drainActorDeletions(t, s)
			if _, err := s.db.Exec("UPDATE deliveries SET state=? WHERE message_id=?", state, d.ID); err != nil {
				t.Fatal(err)
			}
			stats, err := s.AggregateLifecycle(context.Background())
			if err != nil || stats["actor_notification_expanded_recipients"] != 1 || stats["actor_notification_"+state+"_deliveries"] != 1 {
				t.Fatal("delivery outcome missing", stats, err)
			}
			if state == "pending" || state == "queued" {
				return
			}
			// Make the fixture eligible for terminal GC independently of Actor
			// identity history; only the durable task counters must survive.
			if _, err := s.db.Exec("UPDATE messages SET object_ref='' WHERE id=?", d.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Cleanup(context.Background(), time.Now().Add(90*24*time.Hour), 7, 30, 1000); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&n); err != nil || n != 0 {
				t.Fatal("fixture not garbage collected", n, err)
			}
			stats, err = s.AggregateLifecycle(context.Background())
			if err != nil || stats["actor_notification_"+state+"_deliveries"] != 1 {
				t.Fatal("terminal evidence lost", stats, err)
			}
		})
	}
}

func TestActorDeleteNotificationV15Migration(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	drainActorDeletions(t, s)
	if _, err := s.db.Exec(`DROP TRIGGER actor_notification_insert; DROP TRIGGER actor_notification_state;
ALTER TABLE actor_cancellation_members DROP COLUMN notification_checked;
ALTER TABLE actor_cancellations DROP COLUMN expired_recipients;
ALTER TABLE actor_cancellations DROP COLUMN expanded_recipients;
ALTER TABLE actor_cancellations DROP COLUMN notification_pending;
ALTER TABLE actor_cancellations DROP COLUMN notification_queued;
ALTER TABLE actor_cancellations DROP COLUMN notification_sent;
ALTER TABLE actor_cancellations DROP COLUMN notification_dead;
ALTER TABLE actor_cancellations DROP COLUMN notification_cancelled;
PRAGMA user_version=15;`); err != nil {
		t.Fatal(err)
	}
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(context.Background(), path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	stats, err := restored.AggregateLifecycle(context.Background())
	if err != nil || stats["actor_notification_expanded_recipients"] != 1 || stats["actor_notification_pending_deliveries"] != 1 {
		t.Fatal("existing v15 delivery not backfilled", stats, err)
	}
	if _, err := restored.db.Exec("UPDATE deliveries SET state='sent' WHERE message_id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	stats, err = restored.AggregateLifecycle(context.Background())
	if err != nil || stats["actor_notification_sent_deliveries"] != 1 || stats["actor_notification_pending_deliveries"] != 0 {
		t.Fatal("migrated state trigger missing", stats, err)
	}
}

func TestActorDeleteExpiryAccountingRollback(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_expiry BEFORE UPDATE OF expired_recipients ON actor_cancellations WHEN NEW.expired_recipients>OLD.expired_recipients BEGIN SELECT RAISE(ABORT,'fixture accounting failure'); END`); err != nil {
		t.Fatal(err)
	}
	failed := false
	for i := 0; i < 100; i++ {
		if err := s.AdvanceActorDeletions(context.Background(), 128); err != nil {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatal("expiry accounting failure not reached")
	}
	var checked int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellation_members r JOIN actor_cancellations c ON c.id=r.task_id WHERE c.notification_message=? AND notification_checked<>0", d.ID).Scan(&checked); err != nil || checked != 0 {
		t.Fatal("failed expiry batch committed tuple marker", checked, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_expiry"); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
	stats, err := s.AggregateLifecycle(context.Background())
	if err != nil || stats["actor_notification_expired_recipients"] != 1 {
		t.Fatal("retry lost or duplicated expiry", stats, err)
	}
}
