package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func migrateMembershipEvents(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE membership_events (
 id INTEGER PRIMARY KEY, actor TEXT NOT NULL, follow_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('inbox_gone','remote_unfollow','admin_suspend','remote_block')),
 created INTEGER NOT NULL, cancelled INTEGER NOT NULL);
 CREATE INDEX membership_events_actor ON membership_events(actor,id);
 CREATE UNIQUE INDEX membership_events_gone ON membership_events(actor,follow_id) WHERE reason='inbox_gone';
 PRAGMA user_version=11;`)
	if err != nil {
		return err
	}
	return t.Commit()
}

type MembershipEvent struct {
	Completed               bool
	Actor, FollowID, Reason string
	Created                 time.Time
	Cancelled               int64
}

// MembershipEvents is an authenticated administration view, never public data.
// The bounded view does not prune the durable history or cumulative counter.
func (s *Store) MembershipEvents(ctx context.Context) ([]MembershipEvent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT actor,follow_id,reason,created,cancelled,NOT EXISTS(SELECT 1 FROM membership_cancellations c WHERE c.event_id=membership_events.id AND c.completed=0) FROM membership_events ORDER BY id DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []MembershipEvent
	for rows.Next() {
		var e MembershipEvent
		var at int64
		if err := rows.Scan(&e.Actor, &e.FollowID, &e.Reason, &at, &e.Cancelled, &e.Completed); err != nil {
			return nil, err
		}
		e.Created = time.Unix(at, 0).UTC()
		events = append(events, e)
	}
	return events, rows.Err()
}

func cancelledCount(ctx context.Context, t *sql.Tx) (int64, error) {
	var n int64
	err := t.QueryRowContext(ctx, "SELECT count(*) FROM deliveries WHERE state='cancelled'").Scan(&n)
	return n, err
}
func recordMembershipEvent(ctx context.Context, t *sql.Tx, actor, follow, reason string, before int64) error {
	after, err := cancelledCount(ctx, t)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, "INSERT INTO membership_events(actor,follow_id,reason,created,cancelled) VALUES(?,?,?,?,?)", actor, follow, reason, now(), after-before)
	return err
}

// HandleInboxGone is called only after a worker POST received 410. Snapshot
// fields are those used for that request, not claims made by the HTTP peer.
// All authority is re-read from SQLite; stale or terminal jobs are no-ops.
func (s *Store) HandleInboxGone(ctx context.Context, snapshot Delivery) (bool, error) {
	changed := false
	err := s.tx(ctx, func(t *sql.Tx) error {
		var actor, follow, inbox string
		err := t.QueryRowContext(ctx, `SELECT deliveries.recipient,deliveries.recipient_follow,deliveries.inbox FROM deliveries JOIN messages m ON m.id=deliveries.message_id
   WHERE deliveries.id=? AND deliveries.generation=? AND deliveries.state IN ('pending','queued') AND `+deliveryPolicySQL,
			snapshot.Job.DeliveryID, snapshot.Job.Generation).Scan(&actor, &follow, &inbox)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if actor != snapshot.Recipient || follow != snapshot.RecipientFollow || inbox != snapshot.Inbox {
			return nil
		}
		var approved int
		if err = t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=? AND follow_id=? AND inbox=? AND state='approved' AND NOT EXISTS(SELECT 1 FROM optouts WHERE actor=members.actor)", actor, follow, inbox).Scan(&approved); err != nil {
			return err
		}
		if approved != 1 {
			return nil
		}
		var party, author string
		if err = t.QueryRowContext(ctx, `SELECT `+partyColumnsSQL+` FROM deliveries JOIN messages m ON m.id=deliveries.message_id LEFT JOIN activity_sources a ON a.id=m.source_activity LEFT JOIN objects o ON o.id=m.object_ref WHERE deliveries.id=?`, snapshot.Job.DeliveryID).Scan(&party, &author); err != nil {
			return err
		}
		if ok, err := partiesAllowed(ctx, t, party, author); err != nil || !ok {
			return err
		}
		staged, err := stageMembershipNeeded(ctx, t)
		if err != nil {
			return err
		}
		var before int64
		if !staged {
			before, err = cancelledCount(ctx, t)
		}
		if err != nil {
			return err
		}
		// Mark this attempt dead before cancelling the rest, preserving event triggers.
		r, err := t.ExecContext(ctx, "UPDATE deliveries SET state='dead',last_error='HTTP 410',updated=? WHERE id=? AND generation=? AND state IN ('pending','queued')", now(), snapshot.Job.DeliveryID, snapshot.Job.Generation)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil || n != 1 {
			return err
		}
		if staged {
			if err := stageMembershipTx(ctx, t, actor, follow, "left", "inbox_gone"); err != nil {
				return err
			}
			changed = true
			return nil
		}
		if err = s.terminateEnrollmentTx(ctx, t, actor, "left", follow); err != nil {
			return err
		}
		if err = recordMembershipEvent(ctx, t, actor, follow, "inbox_gone", before); err != nil {
			return err
		}
		changed = true
		return nil
	})
	// A failed commit must never be reported as a completed transition.
	return changed && err == nil, err
}
