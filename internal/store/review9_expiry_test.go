package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

func TestReview9BeginAttemptRejectsExpiredGeneration(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	if _, err := s.db.Exec("UPDATE deliveries SET created=? WHERE id=?", now()-7*86400-1, j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.BeginAttempt(ctx, j); ok {
		t.Fatal("BeginAttempt authorized expired delivery")
	}
}

func TestReview9ExpiryAllKindsBoundedAndRetry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	at := time.Now()
	for n, kind := range []string{"Announce", "Undo", "Accept", "Reject", "Delete"} {
		id := fmt.Sprintf("expiry-kind-%d", n)
		if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES(?,?,x'7b7d',?)`, id, kind, at.Unix()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated) VALUES(?,?,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox','queued',?,?)`, id, id, at.Add(-DeliveryLifetime-2*time.Minute).Unix(), at.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	// The first page rotates pending -> queued; only two queued rows may be
	// inspected and changed in the next page.
	for n := 0; n < 2; n++ {
		if _, err := s.CleanupExpiredDeliveriesBatch(ctx, at, 2); err != nil {
			t.Fatal(err)
		}
	}
	var dead int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE last_error='delivery expired' AND state='dead'").Scan(&dead); err != nil || dead != 2 {
		t.Fatal("expiry exceeded inspected-row budget", dead, err)
	}
	path := filepath.Join(t.TempDir(), "expiry-snapshot.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, path, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for n := 0; n < 6; n++ {
		if _, err := r.CleanupExpiredDeliveriesBatch(ctx, at, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.db.QueryRow("SELECT count(*) FROM deliveries WHERE last_error='delivery expired' AND state='dead'").Scan(&dead); err != nil || dead != 5 {
		t.Fatal("snapshot did not resume expiry", dead, err)
	}
	if err := r.RetryGeneration(ctx, "expiry-kind-1", 0); err != nil {
		t.Fatal("expired Undo could not be explicitly retried", err)
	}
	for n := 0; n < 4; n++ {
		if _, err := r.CleanupExpiredDeliveriesBatch(ctx, at, 2); err != nil {
			t.Fatal(err)
		}
	}
	d, err := r.Delivery(ctx, jobqueue.Job{DeliveryID: "expiry-kind-1", Generation: 1})
	if err != nil || d.State != "pending" || d.Created < at.Unix()-1 {
		t.Fatal("old expiry affected retried generation", d.State, err)
	}
}

func TestReview9ExpiryGraceAndRollback(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	s.EnableEnqueueWindows()
	if _, ok, err := s.ReserveEnqueue(ctx, j); err != nil || !ok {
		t.Fatal(ok, err)
	}
	at := time.Now()
	if _, err := s.db.Exec("UPDATE deliveries SET created=? WHERE id=?", at.Add(-DeliveryLifetime-30*time.Second).Unix(), j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.BeginAttempt(ctx, j); ok {
		t.Fatal("grace extended HTTP eligibility")
	}
	for n := 0; n < 3; n++ {
		if _, err := s.CleanupExpiredDeliveriesBatch(ctx, at, 100); err != nil {
			t.Fatal(err)
		}
	}
	if d, err := s.Delivery(ctx, j); err != nil || d.State != "pending" {
		t.Fatal("maintenance ignored grace", d.State, err)
	}
	if _, err := s.db.Exec(`DELETE FROM metadata WHERE key='delivery_expiry_cursor'; CREATE TRIGGER reject_expiry_cursor BEFORE INSERT ON metadata WHEN NEW.key='delivery_expiry_cursor' BEGIN SELECT RAISE(ABORT,'fixture expiry commit failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CleanupExpiredDeliveriesBatch(ctx, at.Add(time.Minute), 100); err == nil {
		t.Fatal("fixture expiry transaction did not fail")
	}
	if d, err := s.Delivery(ctx, j); err != nil || d.State != "pending" {
		t.Fatal("failed cursor commit changed delivery", d.State, err)
	}
	var held int
	if err := s.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 1 {
		t.Fatal("failed expiry commit released reservation", held, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_expiry_cursor"); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		if _, err := s.CleanupExpiredDeliveriesBatch(ctx, at.Add(time.Minute), 100); err != nil {
			t.Fatal(err)
		}
	}
	if d, err := s.Delivery(ctx, j); err != nil || d.State != "dead" {
		t.Fatal("expired generation not dead", d.State, err)
	}
}
