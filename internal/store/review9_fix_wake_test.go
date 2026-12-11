package store

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"testing"
	"time"
)

func noReview9Wake(t *testing.T, s *Store) {
	t.Helper()
	select {
	case <-s.OutboxWake():
		t.Fatal("unnecessary outbox wake")
	default:
	}
}
func hasReview9Wake(t *testing.T, s *Store) {
	t.Helper()
	select {
	case <-s.OutboxWake():
	default:
		t.Fatal("freed window did not wake outbox")
	}
}
func TestReview9FixReleaseWakesOnlyOnChange(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	s.EnableEnqueueWindows()
	if err := s.ReleaseEnqueue(ctx, jobqueue.Job{DeliveryID: "missing"}, "ordering"); err != nil {
		t.Fatal(err)
	}
	noReview9Wake(t, s)
	if _, ok, err := s.ReserveEnqueue(OutboxContext(ctx), j); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.ReleaseEnqueue(ctx, j, "ordering"); err != nil {
		t.Fatal(err)
	}
	hasReview9Wake(t, s)
	if err := s.ReleaseEnqueue(ctx, j, "ordering"); err != nil {
		t.Fatal(err)
	}
	noReview9Wake(t, s)
	if _, ok, err := s.ReserveEnqueue(OutboxContext(ctx), j); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.Transition(OutboxContext(ctx), j, "pending", "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	hasReview9Wake(t, s)
}
func TestReview9FixIdleMaintenanceDoesNotWake(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	s.EnableEnqueueWindows()
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceActorDeletions(ctx, 128); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CleanupOriginalsBatch(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CleanupExpiredDeliveriesBatch(ctx, time.Now(), 100); err != nil {
		t.Fatal(err)
	}
	noReview9Wake(t, s)
}
