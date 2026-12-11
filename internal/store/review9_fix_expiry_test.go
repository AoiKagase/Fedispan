package store

import (
	"context"
	"testing"
	"time"
)

func TestReview9FixQueuedExpiryCannotStarve(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	jobs := review9WindowJobs(t, s, 5)
	s.EnableEnqueueWindows()
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[4]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := s.db.Exec("UPDATE deliveries SET state='queued',created=? WHERE id=?", now()-8*86400, jobs[4].DeliveryID); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		if _, err := s.db.Exec("UPDATE deliveries SET updated=updated+1 WHERE state='pending'"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CleanupExpiredDeliveriesBatch(ctx, time.Now(), 1); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Delivery(ctx, jobs[4])
	if err != nil || d.State != "dead" {
		t.Fatal("queued expiry starved behind moving pending", d.State, err)
	}
	var held int
	if err := s.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 0 {
		t.Fatal("expired queued retained slot", held, err)
	}
}
