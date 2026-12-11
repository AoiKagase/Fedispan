package store

import (
	"context"
	"database/sql"
)

// RecountCapacity runs outside request admission. Between successful samples,
// admission only adds estimates; rollback and completion never lower the cache.
// The existing single SQLite writer serializes sampling with those additions.
func (s *Store) RecountCapacity(ctx context.Context) error {
	return s.tx(OutboxContext(ctx), func(t *sql.Tx) error {
		var ordinary int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state IN ('pending','queued') AND m.kind<>'Undo'`).Scan(&ordinary); err != nil {
			return err
		}
		s.capacityMu.Lock()
		s.ordinaryCapacity = ordinary
		s.capacityMu.Unlock()
		return nil
	})
}

func (s *Store) capacity(_ context.Context, _ *sql.Tx, n int) error {
	s.capacityMu.Lock()
	defer s.capacityMu.Unlock()
	if s.ordinaryCapacity+n > MaxOutstanding {
		return ErrCapacity
	}
	s.ordinaryCapacity += n
	return nil
}

// noteControlCapacity preserves the existing Delete admission bypass while
// keeping the non-Undo estimate conservative until the next recount.
func (s *Store) noteControlCapacity(n int) {
	s.capacityMu.Lock()
	s.ordinaryCapacity += n
	s.capacityMu.Unlock()
}
