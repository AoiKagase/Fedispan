package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

const DeliveryLifetime = 7 * 24 * time.Hour
const DeliveryExpiryGrace = time.Minute

var ErrDeliveryExpired = errors.New("delivery expired")

func (s *Store) holdAttempt(j jobqueue.Job) {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	if s.activeAttempts == nil {
		s.activeAttempts = make(map[jobqueue.Job]int)
	}
	s.activeAttempts[j]++
}

// EndAttempt covers HTTP and its durable result, not just receipt of headers.
// Nothing in this process-local guard is used as delivery authorization.
func (s *Store) EndAttempt(j jobqueue.Job) {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	if s.activeAttempts[j] > 1 {
		s.activeAttempts[j]--
	} else {
		delete(s.activeAttempts, j)
	}
}

func (s *Store) attemptActive(j jobqueue.Job) bool {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	return s.activeAttempts[j] > 0
}

type deliveryExpiryCursor struct {
	State   string
	Updated int64
	ID      string
}

// CleanupExpiredDeliveriesBatch pages the existing state/updated/id index.
// Both inspected rows and changed rows are bounded; a durable cursor avoids
// rescanning an arbitrarily large live prefix. Age says nothing about Redis
// membership and does not authorize automatic resubmission.
func (s *Store) CleanupExpiredDeliveriesBatch(ctx context.Context, at time.Time, limit int) (bool, error) {
	if limit < 1 || limit > 1000 {
		return false, ErrConflict
	}
	more := false
	freed := false
	err := s.tx(OutboxContext(ctx), func(t *sql.Tx) error {
		var legacyQueued *deliveryExpiryCursor
		for _, state := range []string{"pending", "queued"} {
			key := "delivery_expiry_cursor"
			if state == "queued" {
				key = "delivery_expiry_queued_cursor"
			}
			cursor := deliveryExpiryCursor{State: state, Updated: -1}
			if state == "queued" && legacyQueued != nil {
				cursor = *legacyQueued
			}
			var saved string
			err := t.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", key).Scan(&saved)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				if err := json.Unmarshal([]byte(saved), &cursor); err != nil {
					return ErrConflict
				}
			}
			if cursor.State != "pending" && cursor.State != "queued" {
				return ErrConflict
			}
			if cursor.State != state {
				if cursor.State == "queued" {
					old := cursor
					legacyQueued = &old
				}
				cursor = deliveryExpiryCursor{State: state, Updated: -1}
			}
			rows, err := t.QueryContext(ctx, `SELECT id,generation,created,updated FROM deliveries INDEXED BY deliveries_state_updated
 WHERE state=? AND (updated,id)>(?,?) ORDER BY updated,id LIMIT ?`, cursor.State, cursor.Updated, cursor.ID, limit)
			if err != nil {
				return err
			}
			type candidate struct {
				job     jobqueue.Job
				created int64
				updated int64
			}
			var page []candidate
			for rows.Next() {
				var c candidate
				if err := rows.Scan(&c.job.DeliveryID, &c.job.Generation, &c.created, &c.updated); err != nil {
					rows.Close()
					return err
				}
				page = append(page, c)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			cutoff := at.Add(-DeliveryLifetime - DeliveryExpiryGrace).Unix()
			for _, c := range page {
				cursor.Updated, cursor.ID = c.updated, c.job.DeliveryID
				if c.created > cutoff || s.attemptActive(c.job) {
					continue
				}
				r, err := t.ExecContext(ctx, `UPDATE deliveries SET state='dead',updated=?,last_error='delivery expired'
	WHERE id=? AND generation=? AND state IN ('pending','queued') AND created<=?`, at.Unix(), c.job.DeliveryID, c.job.Generation, cutoff)
				if err != nil {
					return err
				}
				n, err := r.RowsAffected()
				if err != nil {
					return err
				}
				freed = freed || n > 0
			}
			more = more || len(page) == limit
			if len(page) < limit {
				cursor = deliveryExpiryCursor{State: state, Updated: -1}
			}
			encoded, err := json.Marshal(cursor)
			if err != nil {
				return err
			}
			_, err = t.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(encoded))
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && freed {
		s.wakeOutbox()
	}
	return more, err
}
