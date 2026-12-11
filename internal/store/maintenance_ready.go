package store

import "context"

// Read-only probes avoid opening eight empty writer transactions each tick.
// They are scheduling hints only; each advancing transaction still reselects
// and validates its own durable task.
func (s *Store) ActorCancellationReady(ctx context.Context) (bool, error) {
	var ready bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM actor_cancellations WHERE completed=0 AND retry_after<=unixepoch())").Scan(&ready)
	return ready, err
}

func (s *Store) MembershipCancellationReady(ctx context.Context) (bool, error) {
	var ready bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM membership_cancellations WHERE completed=0 AND retry_after<=unixepoch())").Scan(&ready)
	return ready, err
}
