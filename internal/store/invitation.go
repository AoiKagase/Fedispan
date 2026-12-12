package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

// ExcludedMembers is also the fail-closed startup gate. It exposes no inboxes.
func (s *Store) ExcludedMembers(ctx context.Context, allowed map[string]bool) ([]Member, error) {
	members, err := s.Members(ctx)
	if err != nil {
		return nil, err
	}
	var excluded []Member
	for _, m := range members {
		if !allowed[m.Host] && (m.State == "approved" || m.State == "pending") {
			excluded = append(excluded, m)
		}
	}
	return excluded, nil
}

func (s *Store) CheckInvitations(ctx context.Context, allowed map[string]bool) error {
	members, err := s.ExcludedMembers(ctx, allowed)
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	if err := s.stageInvitationExclusions(ctx, members); err != nil {
		return fmt.Errorf("invitation exclusion could not be recorded")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT m.host FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id JOIN members m ON m.actor=c.actor WHERE c.completed=0 AND e.reason='allowed_hosts_removed' ORDER BY m.host`)
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return fmt.Errorf("invitation check unavailable")
		}
		hosts = append(hosts, h)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	if len(hosts) == 0 {
		return nil
	}
	return fmt.Errorf("unresolved invitation exclusions: count=%d hosts=%v; stop service and run exclude-uninvited", len(hosts), hosts)
}

// ExcludeUninvited is an offline, data-lock protected CLI operation. Each
// enrollment is committed independently; a partial failure keeps serve barred.
func (s *Store) ExcludeUninvited(ctx context.Context, allowed map[string]bool) error {
	members, err := s.ExcludedMembers(ctx, allowed)
	if err != nil {
		return err
	}
	if err := s.stageInvitationExclusions(ctx, members); err != nil {
		return err
	}
	return s.finishInvitationExclusions(ctx)
}

func (s *Store) stageInvitationExclusions(ctx context.Context, members []Member) error {
	for _, m := range members {
		if err := s.tx(ctx, func(t *sql.Tx) error {
			var follow, state string
			if err := t.QueryRowContext(ctx, "SELECT follow_id,state FROM members WHERE actor=?", m.Actor).Scan(&follow, &state); err != nil {
				return err
			}
			if follow != m.FollowID || (state != "approved" && state != "pending") {
				return ErrConflict
			}
			return stageMembershipTx(ctx, t, m.Actor, follow, "left", "allowed_hosts_removed")
		}); err != nil {
			return err
		}
	}
	return nil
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
