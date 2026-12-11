package store

import (
	"context"
	"database/sql"
	"time"
)

// RecountCapacity runs outside request admission. Between successful samples,
// admission only adds estimates. Failed transactions invalidate lower samples
// before the next transaction can use them. The transaction gate fences failures
// that release SQLite's single connection before returning.
func (s *Store) RecountCapacity(ctx context.Context) error {
	return s.tx(OutboxContext(ctx), func(t *sql.Tx) error {
		ordinary, err := countCapacity(ctx, t)
		if err != nil {
			return err
		}
		s.capacitySampled = true
		s.capacityMu.Lock()
		s.ordinaryCapacity = ordinary
		s.capacityActual = ordinary
		s.capacityChecked = time.Now()
		s.capacityRecounted = s.capacityChecked
		s.capacityMu.Unlock()
		return nil
	})
}

func (s *Store) capacity(ctx context.Context, t *sql.Tx, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.capacityMu.Lock()
	defer s.capacityMu.Unlock()
	if s.ordinaryCapacity+n > MaxOutstanding {
		if time.Since(s.capacityChecked) >= time.Second {
			actual, err := countCapacity(ctx, t)
			if err != nil {
				return err
			}
			s.capacitySampled = true
			s.capacityActual = actual
			s.capacityChecked = time.Now()
		}
		s.ordinaryCapacity = s.capacityActual
		if s.ordinaryCapacity+n > MaxOutstanding {
			return ErrCapacity
		}
	}
	s.ordinaryCapacity += n
	s.capacityActual += n
	return nil
}

// Periodic sampling is deliberately less frequent than local cancellation.
func (s *Store) RefreshCapacity(ctx context.Context) error {
	s.capacityMu.Lock()
	due := time.Since(s.capacityRecounted) >= 10*time.Second
	if due {
		s.capacityRecounted = time.Now()
	}
	s.capacityMu.Unlock()
	if !due {
		return nil
	}
	return s.RecountCapacity(ctx)
}

// noteControlCapacity preserves the existing Delete admission bypass while
// keeping the non-Undo estimate conservative until the next recount.
func (s *Store) noteControlCapacity(n int) {
	s.capacityMu.Lock()
	s.ordinaryCapacity += n
	s.capacityActual += n
	s.capacityMu.Unlock()
}
