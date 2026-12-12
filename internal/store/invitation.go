package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Rebuild only the existing audit table to extend its reason CHECK. The
// transaction preserves event IDs, indices and the accounting trigger.
func migrateInvitationExclusion(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	rows, err := t.QueryContext(ctx, "SELECT name,sql FROM sqlite_schema WHERE type='trigger' AND instr(sql,'membership_events')>0")
	if err != nil {
		return err
	}
	type savedTrigger struct{ name, sql string }
	var triggers []savedTrigger
	for rows.Next() {
		var saved savedTrigger
		if err = rows.Scan(&saved.name, &saved.sql); err != nil {
			rows.Close()
			return err
		}
		triggers = append(triggers, saved)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, saved := range triggers {
		if _, err = t.ExecContext(ctx, fmt.Sprintf("DROP TRIGGER %q", saved.name)); err != nil {
			return err
		}
	}
	_, err = t.ExecContext(ctx, `CREATE TABLE membership_events_v21 (
 id INTEGER PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('inbox_gone','remote_unfollow','admin_suspend','remote_block','actor_deleted','allowed_hosts_removed')),
 created INTEGER NOT NULL,cancelled INTEGER NOT NULL);
INSERT INTO membership_events_v21 SELECT id,actor,follow_id,reason,created,cancelled FROM membership_events;
DROP TABLE membership_events;
ALTER TABLE membership_events_v21 RENAME TO membership_events;
CREATE INDEX membership_events_actor ON membership_events(actor,id);
CREATE UNIQUE INDEX membership_events_gone ON membership_events(actor,follow_id) WHERE reason='inbox_gone';`)
	if err != nil {
		return err
	}
	for _, saved := range triggers {
		if _, err = t.ExecContext(ctx, saved.sql); err != nil {
			return err
		}
	}
	if _, err = t.ExecContext(ctx, "PRAGMA user_version=21"); err != nil {
		return err
	}
	return t.Commit()
}

func (s *Store) CheckInvitations(ctx context.Context, allowed map[string]bool) error {
	t, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	defer t.Rollback()
	r, err := invitationReport(ctx, t, allowed)
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	return r.Gate()
}

// ValidateTargets is used before opening a writable database and inside the transaction.
func (r InvitationReport) ValidateTargets(hosts []string) error {
	if r.Pending != 0 {
		return r.Gate()
	}
	if len(hosts) == 0 || len(hosts) != len(r.Excluded) {
		return fmt.Errorf("specify exactly the hosts reported by check-invitations")
	}
	ordered := slices.Clone(hosts)
	slices.Sort(ordered)
	for i, m := range r.Excluded {
		if m.Host != ordered[i] {
			return fmt.Errorf("target mismatch; run check-invitations")
		}
	}
	return nil
}

// ExcludeUninvited commits the entire reviewed set before bounded cleanup.
func (s *Store) ExcludeUninvited(ctx context.Context, allowed map[string]bool, review InvitationReport, hosts []string) error {
	if err := s.stageInvitationExclusions(ctx, allowed, review, hosts); err != nil {
		return err
	}
	return s.finishInvitationExclusions(ctx)
}

func (s *Store) stageInvitationExclusions(ctx context.Context, allowed map[string]bool, review InvitationReport, hosts []string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		current, err := invitationReport(ctx, t, allowed)
		if err != nil {
			return err
		}
		if err := current.ValidateTargets(hosts); err != nil {
			return err
		}
		if review.Pending != 0 || !slices.Equal(current.Excluded, review.Excluded) {
			return ErrConflict
		}
		for _, m := range current.Excluded {
			if err := stageMembershipTx(ctx, t, m.actor, m.follow, "left", "allowed_hosts_removed"); err != nil {
				return err
			}
		}
		return nil
	})
}

// Use the existing bounded runner only for invitation exclusions. Lack of
// progress (including capacity/backoff) is an error, never successful cleanup.
func (s *Store) finishInvitationExclusions(ctx context.Context) error {
	for {
		var event, cursor, retry int64
		var phase, recipient string
		err := s.db.QueryRowContext(ctx, `SELECT c.event_id,c.phase,c.cursor,c.recipient_cursor,c.retry_after FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE c.completed=0 AND e.reason='allowed_hosts_removed' ORDER BY c.event_id LIMIT 1`).Scan(&event, &phase, &cursor, &recipient, &retry)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if retry > now() {
			return fmt.Errorf("invitation cleanup is waiting for retry")
		}
		if err := s.advanceMembershipCancellation(ctx, event); err != nil {
			return err
		}
		var nextPhase, nextRecipient string
		var nextCursor, completed int64
		if err := s.db.QueryRowContext(ctx, "SELECT phase,cursor,recipient_cursor,completed FROM membership_cancellations WHERE event_id=?", event).Scan(&nextPhase, &nextCursor, &nextRecipient, &completed); err != nil {
			return err
		}
		if completed == 0 && phase == nextPhase && cursor == nextCursor && recipient == nextRecipient {
			return fmt.Errorf("invitation cleanup made no progress; startup remains blocked")
		}
	}
}
