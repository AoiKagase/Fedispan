package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func stagedActorFixture(t *testing.T) (*Store, IncomingActivity) {
	t.Helper()
	s := lifecycleStore(t)
	c := incoming("staged-create", "Create")
	if err := s.Ingest(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	// Exceed the bounded synchronous path using unrelated control messages.
	for i := 0; i < 65; i++ {
		if _, err := s.db.Exec("INSERT INTO messages(id,kind,body,created) VALUES(?,'Accept',x'7b7d',1)", fmt.Sprintf("fixture-control-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	return s, c
}
func stagedDelete(t *testing.T, s *Store, c IncomingActivity) IncomingActivity {
	t.Helper()
	d := incoming("staged-delete", "Delete")
	d.ID = c.ID + "#actor-delete"
	d.Actor, d.Author, d.Object = c.Actor, c.Actor, c.Actor
	d.Public = false
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return d
}
func drainActorDeletions(t *testing.T, s *Store) {
	t.Helper()
	// Simulate expiry of the fixed retry delay after an explicitly repaired
	// fixture; fairness tests assert the delay before invoking this helper.
	if _, err := s.db.Exec("UPDATE actor_cancellations SET retry_after=0 WHERE completed=0"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		var pending int
		if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellations WHERE completed=0").Scan(&pending); err != nil {
			t.Fatal(err)
		}
		if pending == 0 {
			return
		}
		if err := s.AdvanceActorDeletions(context.Background(), 8); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("cancellation did not finish within bounded batches")
}
func TestActorDeleteStagedAdmission(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellations WHERE actor=? AND completed=0", c.Actor).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := s.Announcement(context.Background(), s.base+"/activities/"+Hash("reference", c.ID)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("public reference not barred", err)
	}
	if err := s.Ingest(context.Background(), c); !errors.Is(err, ErrForbidden) {
		t.Fatal("deleted actor replay accepted", err)
	}
}
func TestActorDeleteStagedAdmissionRollback(t *testing.T) {
	s, c := stagedActorFixture(t)
	if _, err := s.db.Exec("CREATE TRIGGER reject_intent BEFORE INSERT ON actor_cancellations BEGIN SELECT RAISE(ABORT,'fixture intent failure'); END"); err != nil {
		t.Fatal(err)
	}
	d := incoming("failed-staged-delete", "Delete")
	d.Object = d.Actor
	if err := s.Ingest(context.Background(), d); err == nil {
		t.Fatal("failed intent committed")
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_deletions WHERE actor=?", c.Actor).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err := s.Announcement(context.Background(), s.base+"/activities/"+Hash("reference", c.ID)); err != nil {
		t.Fatal("failed intent hid reference", err)
	}
}
func TestActorDeleteStagedLateFinish(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	jobs, err := s.Batch(ctx, "pending", now(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var chosen bool
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.ObjectRef != c.Object {
			continue
		}
		allowed, err := s.BeginAttempt(ctx, j)
		if err != nil || !allowed {
			t.Fatal(allowed, err)
		}
		stagedDelete(t, s, c)
		if err = s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
		d, err = s.Delivery(ctx, j)
		if err != nil || d.State != "cancelled" {
			t.Fatal(d.State, err)
		}
		var success int
		if err = s.db.QueryRow("SELECT coalesce(sum(http_success),0) FROM delivery_versions WHERE delivery_id=?", j.DeliveryID).Scan(&success); err != nil || success != 0 {
			t.Fatal("cancelled HTTP marked successful", success, err)
		}
		chosen = true
		break
	}
	if !chosen {
		t.Fatal("no eligible fixture delivery")
	}
}
func TestActorDeleteStagedResume(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	for i := 0; i < 3; i++ {
		if err := s.AdvanceActorDeletions(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
	}
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	drainActorDeletions(t, reopened)
	var state string
	if err := reopened.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal(state, err)
	}
	var n int
	if err := reopened.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != 1 {
		t.Fatal("Undo expansion", n, err)
	}
	if err := reopened.Cleanup(context.Background(), time.Now().Add(90*24*time.Hour), 7, 30, 1000); err != nil {
		t.Fatal(err)
	}
}

func TestActorDeleteStagedMigration(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	for _, q := range []string{"DROP TRIGGER actor_cancellation_count", "DROP TABLE actor_cancellation_members", "DROP TABLE actor_cancellations", "PRAGMA user_version=14"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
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
	var version int
	if err = restored.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatal(version, err)
	}
	if err = restored.AdvanceActorDeletions(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
}
func TestActorDeleteStagedFrozenRecipients(t *testing.T) {
	for _, change := range []string{"follow", "inbox"} {
		t.Run(change, func(t *testing.T) {
			s, c := stagedActorFixture(t)
			stagedDelete(t, s, c)
			q := "UPDATE members SET follow_id=follow_id||'/next' WHERE host='destination.example'"
			if change == "inbox" {
				q = "UPDATE members SET inbox='https://destination.example/new-inbox' WHERE host='destination.example'"
			}
			if _, err := s.db.Exec(q); err != nil {
				t.Fatal(err)
			}
			drainActorDeletions(t, s)
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo'").Scan(&n); err != nil || n != 0 {
				t.Fatal("retargeted old Undo", n, err)
			}
		})
	}
}
func TestActorDeleteStagedBatchRollback(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	if _, err := s.db.Exec("CREATE TRIGGER reject_undo BEFORE INSERT ON messages WHEN NEW.kind='Undo' BEGIN SELECT RAISE(ABORT,'fixture full storage'); END"); err != nil {
		t.Fatal(err)
	}
	var failed bool
	for i := 0; i < 100; i++ {
		var before string
		if err := s.db.QueryRow("SELECT phase||':'||cursor||':'||member_cursor FROM actor_cancellations WHERE actor=?", c.Actor).Scan(&before); err != nil {
			t.Fatal(err)
		}
		err := s.AdvanceActorDeletions(context.Background(), 1)
		if err == nil {
			continue
		}
		var after string
		if err = s.db.QueryRow("SELECT phase||':'||cursor||':'||member_cursor FROM actor_cancellations WHERE actor=?", c.Actor).Scan(&after); err != nil || before != after {
			t.Fatal("failed batch moved cursor", before, after, err)
		}
		failed = true
		break
	}
	if !failed {
		t.Fatal("injected Undo failure not reached")
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_undo"); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
func TestActorDeleteStagedCleanupPinsEvidence(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	if _, err := s.db.Exec("UPDATE deliveries SET state='sent',updated=1; UPDATE messages SET created=1; UPDATE objects SET state='withdrawn'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(context.Background(), time.Now(), 7, 30, 1000); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=?", c.ID).Scan(&n); err != nil || n == 0 {
		t.Fatal("pending intent lost historical audience", n, err)
	}
	drainActorDeletions(t, s)
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
func TestActorDeleteStagedControlUpgrade(t *testing.T) {
	s, c := stagedActorFixture(t)
	d := stagedDelete(t, s, c)
	// Upgrade is a new authenticated notification and captures its own audience.
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT length(body) FROM messages WHERE id=?", d.ID).Scan(&n); err != nil || n == 0 {
		t.Fatal("pending notification lost original", n, err)
	}
	drainActorDeletions(t, s)
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("original control audience", n, err)
	}
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT length(body) FROM messages WHERE id=?", d.ID).Scan(&n); err != nil || n != 0 {
		t.Fatal("expired original revived", n, err)
	}
}
func TestActorDeleteStagedMemberEnrollment(t *testing.T) {
	s, c := stagedActorFixture(t)
	other := incoming("other-author", "Create")
	other.Actor = "https://other.example/author"
	other.Author = other.Actor
	other.Object = "https://other.example/note"
	if err := s.Ingest(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	c.Actor, c.Author = "https://source.example/actor", "https://source.example/actor"
	stagedDelete(t, s, c)
	var state string
	if err := s.db.QueryRow("SELECT state FROM members WHERE actor=?", c.Actor).Scan(&state); err != nil || state != "left" {
		t.Fatal(state, err)
	}
	drainActorDeletions(t, s)
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", other.Object).Scan(&state); err != nil || state != "public" {
		t.Fatal("relay deletion withdrew another author", state, err)
	}
	var n int
	if err := s.db.QueryRow("SELECT cancelled FROM membership_events WHERE actor=? AND reason='actor_deleted'", c.Actor).Scan(&n); err != nil || n < 2 {
		t.Fatal("member cancellation count", n, err)
	}
}
func TestActorDeleteStagedSourceRecovery(t *testing.T) {
	s, c := stagedActorFixture(t)
	// Model a suppressed Create: verified observation with no message, whose
	// authenticated recovery can legitimately replace its source enrollment.
	other := incoming("suppressed", "Create")
	other.Actor = "https://other.example/author"
	other.Author = other.Actor
	other.Object = "https://other.example/suppressed"
	if err := s.Ingest(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM deliveries WHERE message_id IN (SELECT id FROM messages WHERE source_activity=?)", other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM messages WHERE source_activity=?", other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE objects SET create_seen=0 WHERE id=?", other.Object); err != nil {
		t.Fatal(err)
	}
	c.Actor, c.Author = "https://source.example/actor", "https://source.example/actor"
	stagedDelete(t, s, c)
	other.Host = "destination.example"
	if err := s.Ingest(context.Background(), other); err != nil {
		t.Fatal("authenticated recovery rejected", err)
	}
	drainActorDeletions(t, s)
	var source, state string
	if err := s.db.QueryRow("SELECT source_actor,state FROM activity_sources WHERE id=?", other.ID).Scan(&source, &state); err != nil || source != "https://destination.example/actor" || state != "active" {
		t.Fatal("old intent cancelled recovered source", source, state, err)
	}
}

func TestActorDeleteStagedUpdateRecovery(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	if err := s.Subscribe(ctx, Member{Actor: "https://third.example/actor", Host: "third.example", Inbox: "https://third.example/inbox", FollowID: "https://third.example/follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	c.ID = "https://source.example/recovery-create"
	c.Object = "https://source.example/recovery-note"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	update := incoming("old-update", "Update")
	update.Object = c.Object
	update.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, update); err != nil {
		t.Fatal(err)
	}
	c.Actor, c.Author = "https://source.example/actor", "https://source.example/actor"
	stagedDelete(t, s, c)
	update.ID = "https://destination.example/recovered-update"
	update.Host = "destination.example"
	if err := s.Ingest(ctx, update); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=? AND d.recipient='https://third.example/actor'", update.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("old pending source suppressed same-version recovery", n, err)
	}
}
func TestActorDeleteStagedSnapshotRestore(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	if err := s.AdvanceActorDeletions(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := s.Snapshot(context.Background(), snapshot); err != nil {
		t.Fatal(err)
	}
	if err := CheckSnapshot(context.Background(), snapshot, s.base); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(context.Background(), snapshot, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	drainActorDeletions(t, restored)
	var n int
	if err := restored.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestActorDeleteStagedProgress(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	stats, err := s.AggregateLifecycle(context.Background())
	if err != nil || stats["actor_cancellation_pending"] != 1 {
		t.Fatal(stats, err)
	}
	progress, err := s.ActorCancellations(context.Background())
	if err != nil || len(progress) != 1 || progress[0].Completed {
		t.Fatal("missing pending progress", progress, err)
	}
	drainActorDeletions(t, s)
	progress, err = s.ActorCancellations(context.Background())
	if err != nil || len(progress) != 1 || !progress[0].Completed || progress[0].Cancelled != 1 {
		t.Fatal("missing completed progress", progress, err)
	}
}

func TestActorDeleteStagedProcessRestart(t *testing.T) {
	const marker = "actor-cancellation-checkpoint"
	if path := os.Getenv("FEDISPAN_CANCEL_CHILD_DB"); path != "" {
		s, err := Open(context.Background(), path, "https://relay.example")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.AdvanceActorDeletions(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
		fmt.Println(marker)
		for {
			time.Sleep(time.Hour)
		}
	}
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe, "-test.run=^TestActorDeleteStagedProcessRestart$")
	child.Env = append(os.Environ(), "FEDISPAN_CANCEL_CHILD_DB="+path)
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			if scanner.Text() == marker {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("child failed before durable checkpoint")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("child checkpoint timeout")
	}
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	restored, err := Open(context.Background(), path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	drainActorDeletions(t, restored)
	var n int
	if err = restored.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != 1 {
		t.Fatal("checkpoint lost after killed process", n, err)
	}
}
func TestActorDeleteStagedSQLiteFull(t *testing.T) {
	s, c := stagedActorFixture(t)
	body, err := json.Marshal(map[string]any{"id": s.base + "/activities/" + Hash("reference", c.ID), "type": "Announce", "object": c.Object, "fixture": strings.Repeat("x", 200000)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE messages SET body=? WHERE source_activity=?", body, c.ID); err != nil {
		t.Fatal(err)
	}
	stagedDelete(t, s, c)
	var pages int
	if err = s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(fmt.Sprintf("PRAGMA max_page_count=%d", pages)); err != nil {
		t.Fatal(err)
	}
	failed := false
	for i := 0; i < 100; i++ {
		var before string
		if err = s.db.QueryRow("SELECT phase||':'||cursor||':'||member_cursor FROM actor_cancellations WHERE actor=?", c.Actor).Scan(&before); err != nil {
			t.Fatal(err)
		}
		err = s.AdvanceActorDeletions(context.Background(), 1)
		if err == nil {
			continue
		}
		if !strings.Contains(strings.ToLower(err.Error()), "full") {
			t.Fatal("unexpected failure", err)
		}
		var after string
		if err = s.db.QueryRow("SELECT phase||':'||cursor||':'||member_cursor FROM actor_cancellations WHERE actor=?", c.Actor).Scan(&after); err != nil || after != before {
			t.Fatal("full storage advanced cursor", before, after, err)
		}
		failed = true
		break
	}
	if !failed {
		t.Fatal("SQLite page limit did not exercise full storage")
	}
	if _, err = s.db.Exec("PRAGMA max_page_count=2147483646"); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
}
func TestActorDeleteStagedExpiredNotification(t *testing.T) {
	s, c := stagedActorFixture(t)
	d := stagedDelete(t, s, c)
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&n); err != nil || n != 0 {
		t.Fatal("expired notification generated delivery", n, err)
	}
}

func TestActorDeleteStagedTransitionBarrier(t *testing.T) {
	for _, to := range []string{"dead", "queued", "pending"} {
		t.Run(to, func(t *testing.T) {
			s, c := stagedActorFixture(t)
			ctx := context.Background()
			jobs, err := s.Batch(ctx, "pending", now(), 20)
			if err != nil {
				t.Fatal(err)
			}
			for _, j := range jobs {
				d, err := s.Delivery(ctx, j)
				if err != nil {
					t.Fatal(err)
				}
				if d.ObjectRef != c.Object {
					continue
				}
				if err = s.Transition(ctx, j, "pending", "queued", ""); err != nil {
					t.Fatal(err)
				}
				stagedDelete(t, s, c)
				if err = s.Transition(ctx, j, "queued", to, "fixture Redis reconciliation"); err != nil {
					t.Fatal(err)
				}
				d, err = s.Delivery(ctx, j)
				if err != nil || d.State != "cancelled" {
					t.Fatal("late reconciliation overrode cancellation", d.State, err)
				}
				return
			}
			t.Fatal("missing fixture delivery")
		})
	}
}
func TestActorDeleteStagedRejectBlocked(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	// A legitimate previously queued Reject uses a left recipient. The Delete
	// receipt must bar it immediately, without waiting for the cleanup cursor.
	if _, err := s.db.Exec("UPDATE members SET state='left' WHERE host='destination.example'; INSERT INTO messages(id,kind,body,created) VALUES('fixture-reject','Reject',x'7b7d',unixepoch()); INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES('fixture-reject-delivery','fixture-reject','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch())"); err != nil {
		t.Fatal(err)
	}
	j := jobqueue.Job{DeliveryID: "fixture-reject-delivery", Generation: 0}
	allowed, err := s.BeginAttempt(ctx, j)
	if err != nil || !allowed {
		t.Fatal("Reject fixture was not eligible", allowed, err)
	}
	c.Actor, c.Author = "https://destination.example/actor", "https://destination.example/actor"
	d := incoming("delete-reject-recipient", "Delete")
	d.Actor, d.Author, d.Object = c.Actor, c.Actor, c.Actor
	d.Host = "destination.example"
	d.Public = false
	// Register owner history so departed transport is allowed its own control.
	// Use the historical authored activity of this enrolled Actor.
	if _, err = s.db.Exec("INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) VALUES('fixture-owner-history',?,'Create','fixture-owner-object',?,'','reference','','active',0,1,?,?); INSERT INTO activity_recipients VALUES('fixture-owner-history','https://source.example/actor')", c.Actor, c.Actor, c.Actor, "https://destination.example/follow"); err != nil {
		t.Fatal(err)
	}
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	if allowed, err = s.BeginAttempt(ctx, j); err != nil || allowed {
		t.Fatal("deleted recipient Reject reached HTTP attempt", allowed, err)
	}
	if err = s.Finish(ctx, j, "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err = s.Retry(ctx, j.DeliveryID); !errors.Is(err, ErrConflict) {
		t.Fatal("deleted recipient Reject retried", err)
	}
}
func TestActorDeleteStagedHistoryDoesNotCountControlExpiry(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	// Original control from this source remains valid after enrollment removal.
	control := incoming("retained-control", "Delete")
	control.Mode = "original"
	control.Signature = "fixture"
	control.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, control); err != nil {
		t.Fatal(err)
	}
	c.Actor, c.Author = "https://source.example/actor", "https://source.example/actor"
	stagedDelete(t, s, c)
	drainActorDeletions(t, s)
	var before, after int
	if err := s.db.QueryRow("SELECT cancelled FROM membership_events WHERE actor=? AND reason='actor_deleted'", c.Actor).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", control.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT cancelled FROM membership_events WHERE actor=? AND reason='actor_deleted'", c.Actor).Scan(&after); err != nil || before != after {
		t.Fatal("completed history changed for control expiry", before, after, err)
	}
}
func TestActorDeleteStagedFrozenMembersReleased(t *testing.T) {
	s, c := stagedActorFixture(t)
	stagedDelete(t, s, c)
	drainActorDeletions(t, s)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellation_members").Scan(&n); err != nil || n != 0 {
		t.Fatal("completed task retained obsolete Inbox snapshots", n, err)
	}
}

func TestActorDeleteStagedFailedIntentYields(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	stagedDelete(t, s, c)
	other := incoming("healthy-create", "Create")
	other.Actor, other.Author = "https://source.example/bob", "https://source.example/bob"
	other.Object = "https://source.example/healthy-note"
	if err := s.Ingest(ctx, other); err != nil {
		t.Fatal(err)
	}
	stagedDelete(t, s, other)
	if _, err := s.db.Exec("UPDATE actor_cancellations SET touched=100 WHERE actor=?", other.Actor); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER reject_one_undo BEFORE INSERT ON messages WHEN NEW.kind='Undo' AND NEW.object_ref='https://source.example/note' BEGIN SELECT RAISE(ABORT,'fixture expansion failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceActorDeletions(ctx, 128); err == nil {
		t.Fatal("fixture failure not reached")
	}
	if err := s.AdvanceActorDeletions(ctx, 128); err != nil {
		t.Fatal("failed intent starved healthy intent", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_one_undo; UPDATE actor_cancellations SET retry_after=0"); err != nil {
		t.Fatal(err)
	}
	drainActorDeletions(t, s)
}
func TestActorDeleteStagedAdmissionUsesStateIndex(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN SELECT actor,follow_id,inbox FROM members WHERE state='approved' ORDER BY actor LIMIT 1025")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	indexed := false
	for rows.Next() {
		var a, b, c int
		var detail string
		if err = rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "members_state_actor") {
			indexed = true
		}
	}
	if err = rows.Err(); err != nil || !indexed {
		t.Fatal("admission snapshot scans dormant membership", err)
	}
}
func TestActorDeleteStagedReferenceSkipsUnrelatedCandidates(t *testing.T) {
	s, c := stagedActorFixture(t)
	for i := 0; i < 100; i++ {
		host := fmt.Sprintf("candidate-%d.example", i)
		if _, err := s.db.Exec("INSERT INTO members VALUES(?,?,?,?,?,'approved')", "https://"+host+"/actor", host, "https://"+host+"/inbox", "https://"+host+"/follow", s.base+"/actor"); err != nil {
			t.Fatal(err)
		}
	}
	stagedDelete(t, s, c)
	// With one historical recipient, 16 work units must move past messages.
	if err := s.AdvanceActorDeletions(context.Background(), 16); err != nil {
		t.Fatal(err)
	}
	var cursor int64
	if err := s.db.QueryRow("SELECT cursor FROM actor_cancellations WHERE actor=?", c.Actor).Scan(&cursor); err != nil || cursor < 4 {
		t.Fatal("reference scans unrelated frozen candidates", cursor, err)
	}
}

func TestActorDeleteStagedSparseRowids(t *testing.T) {
	s, c := stagedActorFixture(t)
	for _, table := range []string{"messages", "deliveries", "activity_sources", "objects", "lifecycle_recipients", "activity_recipients"} {
		if _, err := s.db.Exec("UPDATE " + table + " SET rowid=1000000+rowid*100"); err != nil {
			t.Fatal(err)
		}
	}
	stagedDelete(t, s, c)
	drainActorDeletions(t, s)
	var state string
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal("sparse cursor skipped scope", state, err)
	}
}
