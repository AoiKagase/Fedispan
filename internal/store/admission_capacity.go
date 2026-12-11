package store

import (
	"context"
	"database/sql"
)

const MaxUndoOutstanding = 10000
const MaxUndoDestination = 1000
const MaxDeferredUndos = 100000

// RecountCapacity runs outside request admission. Between successful samples,
// admission only adds estimates; rollback and completion never lower the cache.
// The existing single SQLite writer serializes sampling with those additions.
func (s *Store) RecountCapacity(ctx context.Context) error {
	return s.tx(OutboxContext(ctx), func(t *sql.Tx) error {
		var ordinary, deferred int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state IN ('pending','queued') AND m.kind<>'Undo'`).Scan(&ordinary); err != nil {
			return err
		}
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM deferred_undos").Scan(&deferred); err != nil {
			return err
		}
		rows, err := t.QueryContext(ctx, `SELECT d.recipient,count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state IN ('pending','queued') AND m.kind='Undo' GROUP BY d.recipient`)
		if err != nil {
			return err
		}
		defer rows.Close()
		byActor := map[string]int{}
		total := 0
		for rows.Next() {
			var actor string
			var n int
			if err := rows.Scan(&actor, &n); err != nil {
				return err
			}
			byActor[actor], total = n, total+n
		}
		if err := rows.Err(); err != nil {
			return err
		}
		s.capacityMu.Lock()
		s.ordinaryCapacity, s.undoCapacity, s.deferredCapacity = ordinary, total, deferred
		s.undoByActor = byActor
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

func (s *Store) reserveUndoCapacity(actor string) bool {
	s.capacityMu.Lock()
	defer s.capacityMu.Unlock()
	global, destination := s.undoLimit, s.undoDestinationLimit
	if global == 0 {
		global = MaxUndoOutstanding
	}
	if destination == 0 {
		destination = MaxUndoDestination
	}
	if s.undoCapacity >= global || s.undoByActor[actor] >= destination {
		return false
	}
	s.undoCapacity++
	s.undoByActor[actor]++
	return true
}
