package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/jobqueue"
)

type quietOutboxKey struct{}
type observeOutboxKey struct{}

func observeOutboxContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, observeOutboxKey{}, true)
}

// OutboxContext prevents the producer's own bookkeeping from waking itself.
func OutboxContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietOutboxKey{}, true)
}

func (s *Store) EnableEnqueueWindows() { s.windows.Store(true) }

func (s *Store) OutboxWake() <-chan struct{} { return s.outboxWake }

func (s *Store) wakeOutbox() {
	if !s.windows.Load() {
		return
	}
	select {
	case s.outboxWake <- struct{}{}:
	default:
	}
}

// ReserveEnqueue bounds work awaiting its first HTTP attempt, not retries
// already admitted to the worker. A token fences late producer acknowledgments.
func (s *Store) ReserveEnqueue(ctx context.Context, j jobqueue.Job) (int64, bool, error) {
	var token int64
	allowed := false
	err := s.tx(ctx, func(t *sql.Tx) error {
		var inbox string
		var control bool
		if err := t.QueryRowContext(ctx, `SELECT d.inbox,m.kind IN `+controlKindsSQL+` FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE d.id=? AND d.generation=? AND d.state='pending' AND `+reverseCandidateSQL, j.DeliveryID, j.Generation, s.attemptIDs()).Scan(&inbox, &control); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if !s.windows.Load() {
			allowed = true
			return nil
		}
		var state string
		err := t.QueryRowContext(ctx, "SELECT token,state FROM enqueue_reservations WHERE delivery_id=? AND generation=?", j.DeliveryID, j.Generation).Scan(&token, &state)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if state == "held" {
			allowed = true
			return nil
		}
		host := federation.Host(inbox)
		limit := 4
		if control {
			limit = 2
		}
		var used int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM enqueue_reservations WHERE state='held' AND host=? AND control=?", host, control).Scan(&used); err != nil {
			return err
		}
		if used >= limit {
			return nil
		}
		token++
		_, err = t.ExecContext(ctx, `INSERT INTO enqueue_reservations(delivery_id,generation,token,host,control,state,reserved,touched)
 VALUES(?,?,?,?,?,'held',?,?) ON CONFLICT(delivery_id,generation) DO UPDATE SET token=excluded.token,host=excluded.host,
 control=excluded.control,state='held',reserved=excluded.reserved,touched=excluded.touched,wait_kind=''`, j.DeliveryID, j.Generation, token, host, control, now(), now())
		allowed = err == nil
		return err
	})
	return token, allowed, err
}

func releaseEnqueueTx(ctx context.Context, t *sql.Tx, j jobqueue.Job, reason string) error {
	_, err := t.ExecContext(ctx, `UPDATE enqueue_reservations SET state='released',touched=?,wait_kind=?
 WHERE delivery_id=? AND generation=? AND state='held'`, now(), reason, j.DeliveryID, j.Generation)
	return err
}

// ReleaseEnqueue is used only for terminal work or the ordering/lineage wait
// exceptions. Connection, circuit and proxy waits deliberately retain slots.
func (s *Store) ReleaseEnqueue(ctx context.Context, j jobqueue.Job, reason string) error {
	if !s.windows.Load() {
		return nil
	}
	var held bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM enqueue_reservations WHERE delivery_id=? AND generation=? AND state='held')", j.DeliveryID, j.Generation).Scan(&held); err != nil {
		return err
	}
	if !held {
		return nil
	}
	ctx = context.WithValue(ctx, quietOutboxKey{}, false)
	ctx = observeOutboxContext(ctx)
	return s.tx(ctx, func(t *sql.Tx) error { return releaseEnqueueTx(ctx, t, j, reason) })
}

func (s *Store) AcknowledgeEnqueue(ctx context.Context, j jobqueue.Job, token int64) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if s.windows.Load() {
			var current int64
			if err := t.QueryRowContext(ctx, "SELECT token FROM enqueue_reservations WHERE delivery_id=? AND generation=?", j.DeliveryID, j.Generation).Scan(&current); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil
				}
				return err
			}
			if current != token {
				return nil
			}
		}
		return transitionTx(ctx, t, j, "pending", "queued", "")
	})
}

// ObserveEnqueueWait records application-directed waiting, not authoritative
// membership in mkq's delayed/active collections.
func (s *Store) ObserveEnqueueWait(ctx context.Context, j jobqueue.Job, kind string, delay time.Duration) error {
	if !s.windows.Load() {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE enqueue_reservations SET wait_kind=?,touched=? WHERE delivery_id=? AND generation=?`, kind, now()+int64(delay/time.Second), j.DeliveryID, j.Generation)
	return err
}
