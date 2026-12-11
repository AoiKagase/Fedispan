package store

import "testing"

// Historical fixtures must contain the historical schema and trigger set.
// Leaving v19 tables behind is not a v18-or-earlier migration fixture.
func dropReview9FixtureSchema(t *testing.T, s *Store) {
	t.Helper()
	for _, statement := range []string{
		"DROP TRIGGER enqueue_reservation_delivery", "DROP TRIGGER enqueue_reservation_member", "DROP TRIGGER enqueue_reservation_source",
		"DROP INDEX deliveries_pending_recipient", "DROP INDEX deliveries_pending_message",
		"DROP TABLE enqueue_reservations", "DROP TABLE deferred_undos",
	} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}
