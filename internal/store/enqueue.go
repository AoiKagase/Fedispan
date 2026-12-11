package store

import (
	"context"
	"database/sql"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"math/rand/v2"
)

// DeferEnqueue records ambiguous queue admission separately from HTTP retry.
// It never changes terminal deliveries or stores raw remote error strings.
func (s *Store) DeferEnqueue(ctx context.Context, j jobqueue.Job, cause error) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var active, attempts int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM deliveries WHERE id=? AND generation=? AND state='pending'", j.DeliveryID, j.Generation).Scan(&active); err != nil {
			return err
		}
		if active == 0 {
			return nil
		}
		if err := t.QueryRowContext(ctx, "SELECT coalesce((SELECT attempts FROM enqueue_retries WHERE delivery_id=? AND generation=?),0)", j.DeliveryID, j.Generation).Scan(&attempts); err != nil {
			return err
		}
		attempts = min(attempts+1, 30)
		delay := min(int64(1)<<min(attempts, 9), 600)
		delay += rand.Int64N(max(delay/5, 1))
		class := "unknown"
		if errors.Is(cause, jobqueue.ErrStoredIdentity) {
			class = "identity_mismatch"
		}
		_, err := t.ExecContext(ctx, `INSERT INTO enqueue_retries VALUES(?,?,?,?,?) ON CONFLICT(delivery_id) DO UPDATE SET generation=excluded.generation,attempts=excluded.attempts,next_at=excluded.next_at,error_class=excluded.error_class`, j.DeliveryID, j.Generation, attempts, now()+delay, class)
		return err
	})
}

func (s *Store) EnqueueUncertain(ctx context.Context, j jobqueue.Job) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM enqueue_retries WHERE delivery_id=? AND generation=? AND error_class<>'window_full') +
 (SELECT count(*) FROM enqueue_reservations WHERE delivery_id=? AND generation=? AND state='held')`, j.DeliveryID, j.Generation, j.DeliveryID, j.Generation).Scan(&n)
	return n > 0, err
}
