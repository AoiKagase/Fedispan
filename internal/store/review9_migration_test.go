package store

import (
	"context"
	"testing"
)

// Historical fixtures must contain the historical schema and trigger set.
// Leaving v19 tables behind is not a v18-or-earlier migration fixture.
func dropReview9FixtureSchema(t *testing.T, s *Store) {
	t.Helper()
	for _, statement := range []string{
		"DROP TRIGGER enqueue_reservation_delivery", "DROP TRIGGER enqueue_reservation_member", "DROP TRIGGER enqueue_reservation_source",
		"DROP TRIGGER enqueue_reservation_actor",
		"DROP INDEX deliveries_pending_recipient", "DROP INDEX deliveries_pending_message",
		"DROP TABLE enqueue_reservations", "DROP TABLE deferred_undos",
	} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReview9MigrationPreservesOutstandingAdmission(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	jobs := review9WindowJobs(t, s, 8)
	for _, j := range jobs {
		if err := s.Transition(ctx, j, "pending", "queued", ""); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	s.EndAttempt(jobs[0])
	dropReview9FixtureSchema(t, s)
	if _, err := s.db.Exec("PRAGMA user_version=18"); err != nil {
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
	var held int
	if err := r.db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 7 {
		t.Fatal("migration lost unattempted/unknown queue admission", held, err)
	}
}
