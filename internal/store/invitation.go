package store

import (
	"context"
	"database/sql"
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
	if len(members) == 0 {
		return nil
	}
	hosts := make([]string, len(members))
	for i, m := range members {
		hosts[i] = m.Host
	}
	return fmt.Errorf("uninvited active memberships: count=%d hosts=%v; stop service and run exclude-uninvited", len(members), hosts)
}

// ExcludeUninvited is an offline, data-lock protected CLI operation. Each
// enrollment is committed independently; a partial failure keeps serve barred.
func (s *Store) ExcludeUninvited(ctx context.Context, allowed map[string]bool) error {
	members, err := s.ExcludedMembers(ctx, allowed)
	if err != nil {
		return err
	}
	for _, m := range members {
		if err := s.tx(ctx, func(t *sql.Tx) error {
			var follow, state string
			if err := t.QueryRowContext(ctx, "SELECT follow_id,state FROM members WHERE actor=?", m.Actor).Scan(&follow, &state); err != nil {
				return err
			}
			if follow != m.FollowID || (state != "approved" && state != "pending") {
				return ErrConflict
			}
			staged, err := stageMembershipNeeded(ctx, t)
			if err != nil {
				return err
			}
			if staged {
				return stageMembershipTx(ctx, t, m.Actor, follow, "left", "allowed_hosts_removed")
			}
			before, err := cancelledCount(ctx, t)
			if err != nil {
				return err
			}
			if err = s.terminateEnrollmentTx(ctx, t, m.Actor, "left", follow); err != nil {
				return err
			}
			return recordMembershipEvent(ctx, t, m.Actor, follow, "allowed_hosts_removed", before)
		}); err != nil {
			return err
		}
	}
	return nil
}
