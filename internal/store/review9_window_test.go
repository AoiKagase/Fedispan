package store

import (
	"context"
	"fmt"
	"testing"

	"example.com/fedispan/internal/jobqueue"
)

func review9WindowJobs(t *testing.T, s *Store, n int) []jobqueue.Job {
	t.Helper()
	for i := 0; i < n; i++ {
		c := incoming(fmt.Sprintf("window-%d", i), "Create")
		c.Object = fmt.Sprintf("https://source.example/note-%d", i)
		if err := s.Ingest(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(context.Background(), "pending", now(), n+10)
	if err != nil || len(jobs) != n {
		t.Fatal("window fixture", len(jobs), err)
	}
	return jobs
}

func TestReview9WindowUntilBeginAttempt(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	jobs := review9WindowJobs(t, s, 6)
	s.EnableEnqueueWindows()
	for _, j := range jobs[:4] {
		first, ok, err := s.ReserveEnqueue(ctx, j)
		if err != nil || !ok {
			t.Fatal("reservation", ok, err)
		}
		second, ok, err := s.ReserveEnqueue(ctx, j)
		if err != nil || !ok || first != second {
			t.Fatal("same reservation consumed another slot", first, second, ok, err)
		}
	}
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[4]); err != nil || ok {
		t.Fatal("normal destination window exceeded", ok, err)
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal("BeginAttempt", ok, err)
	}
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[4]); err != nil || !ok {
		t.Fatal("BeginAttempt did not free slot", ok, err)
	}
	if err := s.ReleaseEnqueue(ctx, jobs[1], "ordering"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[5]); err != nil || !ok {
		t.Fatal("ordering wait did not free slot", ok, err)
	}
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('control-fixture','Undo',x'',unixepoch())`); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		id := fmt.Sprintf("control-%d", n)
		if _, err := s.db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,'control-fixture','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch())`, id); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.ReserveEnqueue(ctx, jobqueue.Job{DeliveryID: id}); err != nil || ok != (n < 2) {
			t.Fatal("control destination window", n, ok, err)
		}
	}
}

func TestReview9LateAdmissionAckCannotRestoreReservation(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	s.EnableEnqueueWindows()
	old, ok, err := s.ReserveEnqueue(ctx, j)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.ReleaseEnqueue(ctx, j, "lineage"); err != nil {
		t.Fatal(err)
	}
	current, ok, err := s.ReserveEnqueue(ctx, j)
	if err != nil || !ok || current == old {
		t.Fatal("reservation token reused", old, current, ok, err)
	}
	if err := s.AcknowledgeEnqueue(ctx, j, old); err != nil {
		t.Fatal(err)
	}
	d, err := s.Delivery(ctx, j)
	if err != nil || d.State != "pending" {
		t.Fatal("stale ack changed current admission", d.State, err)
	}
	if err := s.Finish(ctx, j, "cancelled", "fixture"); err != nil {
		t.Fatal(err)
	}
	var held int
	if err := s.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 0 {
		t.Fatal("terminal delivery retained slot", held, err)
	}
}

func TestReview9ActorDeletionReleasesReservationsAtCommit(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("fixture queued work", len(jobs), err)
	}
	s.EnableEnqueueWindows()
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[0]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	stagedDelete(t, s, c)
	var held int
	if err := s.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 0 {
		t.Fatal("logical Actor Delete retained reservation", held, err)
	}
}
