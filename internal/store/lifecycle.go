package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type ObjectChange struct {
	Activity, Actor, Host, Object, Kind string
	Public                              bool
}

func (s *Store) Reject(ctx context.Context, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if err := legacyAction(ctx, t, actor); err != nil {
			return err
		}
		return s.rejectTx(ctx, t, actor)
	})
}
func (s *Store) rejectTx(ctx context.Context, t *sql.Tx, actor string) error {
	m, err := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE actor=?", actor))
	if err != nil {
		return err
	}
	if m.State != "pending" {
		return ErrConflict
	}
	if err := s.capacity(ctx, t, 1); err != nil {
		return err
	}
	id := s.base + "/activities/" + Hash("reject", m.FollowID)
	body, err := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Reject", "actor": s.base + "/actor", "to": []string{actor}, "object": map[string]any{"id": m.FollowID, "type": "Follow", "actor": actor, "object": m.Target}})
	if err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "UPDATE members SET state='left' WHERE actor=?", actor); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,created) VALUES(?,'Reject',?,?)", id, body, now()); err != nil {
		return err
	}
	return insertDelivery(ctx, t, id, m)

}

func (s *Store) Block(ctx context.Context, id, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		fresh, err := receipt(ctx, t, id, actor, "Block")
		if err != nil || !fresh {
			return err
		}
		var instance int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=?", actor).Scan(&instance); err != nil {
			return err
		}
		if instance == 1 {
			if _, err := t.ExecContext(ctx, "INSERT INTO optouts(actor,activity_id) VALUES(?,?) ON CONFLICT(actor) DO UPDATE SET activity_id=excluded.activity_id", actor, id); err != nil {
				return err
			}
			return s.terminateTx(ctx, t, actor, "suspended", "remote_block")
		}
		return s.optOutTx(ctx, t, actor, id)
	})
}

func (s *Store) terminateTx(ctx context.Context, t *sql.Tx, actor, state, reason string) error {
	var follow, oldState string
	if err := t.QueryRowContext(ctx, "SELECT follow_id,state FROM members WHERE actor=?", actor).Scan(&follow, &oldState); err != nil {
		return err
	}
	staged, err := stageMembershipNeeded(ctx, t)
	if err != nil {
		return err
	}
	var before int64
	if staged {
		if oldState != state {
			if err = stageMembershipTx(ctx, t, actor, follow, state, reason); err != nil {
				return err
			}
		}
	} else {
		before, err = cancelledCount(ctx, t)
		if err != nil {
			return err
		}
	}
	// The staged event must exist before its first cancellation fires the trigger.
	if err = closeReverse(ctx, t, follow, reason, reason == "remote_unfollow" || reason == "mutual_end" || reason == "reverse_timeout"); err != nil || staged {
		return err
	}
	if err = s.terminateEnrollmentTx(ctx, t, actor, state, ""); err != nil {
		return err
	}
	if oldState == state {
		return nil
	}
	return recordMembershipEvent(ctx, t, actor, follow, reason, before)
}

func (s *Store) terminateEnrollmentTx(ctx context.Context, t *sql.Tx, actor, state, follow string) error {
	var exists int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=?", actor).Scan(&exists); err != nil {
		return err
	}
	if exists != 1 {
		return ErrForbidden
	}
	// Exclude the departed Inbox before generating our own Undo destinations.
	if _, err := t.ExecContext(ctx, "UPDATE members SET state=? WHERE actor=?", state, actor); err != nil {
		return err
	}
	// Legacy publications have no source activity row. New lifecycle work is
	// cancelled per source below: enrollment never owns another actor's object.
	rows, err := t.QueryContext(ctx, "SELECT id FROM objects WHERE source_actor=? AND state='public' AND ?='' AND EXISTS(SELECT 1 FROM messages m WHERE m.object_ref=objects.id AND m.source_activity='' AND m.kind='Announce' AND m.object_id IS NOT NULL) ORDER BY id", actor, follow)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.withdrawTx(ctx, t, id); err != nil {
			return err
		}
	}
	if follow != "" {
		// Legacy relay references belong to this enrollment, not to the object
		// author. Cancel only that source and preserve the public object.
		if _, err = t.ExecContext(ctx, `UPDATE deliveries SET state='cancelled',last_error='membership changed',updated=? WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE source_activity='' AND source_actor=? AND source_follow=? AND kind='Announce')`, now(), actor, follow); err != nil {
			return err
		}
		if err = s.referenceUndosTx(ctx, t, "source_activity='' AND source_actor=? AND source_follow=?", actor, follow); err != nil {
			return err
		}
	}
	if err = s.cancelSourceSetTx(ctx, t, "source_actor=? AND (?='' OR source_follow=?) AND kind IN ('Create','Announce','Update') AND state='active'", actor, follow, follow); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',last_error='membership changed',updated=? WHERE recipient=? AND (?='' OR recipient_follow=?) AND state IN ('pending','queued')"+preserveClosingUndoSQL, now(), actor, follow, follow); err != nil {
		return err
	}
	return nil
}

func (s *Store) ChangeObject(ctx context.Context, c ObjectChange) error {
	if c.Kind != "Update" && c.Kind != "Delete" {
		return ErrForbidden
	}
	return s.tx(ctx, func(t *sql.Tx) error {
		var quarantined int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM object_quarantine WHERE object_ref=?", c.Object).Scan(&quarantined); err != nil {
			return err
		}
		if quarantined != 0 {
			return ErrForbidden
		}
		var deleted int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM actor_deletions WHERE actor=?", c.Actor).Scan(&deleted); err != nil {
			return err
		}
		if deleted != 0 {
			return ErrForbidden
		}
		var author, source, follow, state string
		err := t.QueryRowContext(ctx, "SELECT author,source_actor,source_follow,state FROM objects WHERE id=?", c.Object).Scan(&author, &source, &follow, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		// Historical rows with no recorded author require explicit migration;
		// same-origin membership alone never authorizes a different user.
		if author == "" || author != c.Actor {
			return ErrForbidden
		}
		var eligible int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=? AND host=? AND follow_id=? AND state='approved'", source, c.Host, follow).Scan(&eligible); err != nil {
			return err
		}
		if eligible != 1 {
			return ErrForbidden
		}
		fresh, err := receipt(ctx, t, c.Activity, c.Actor, c.Kind)
		if err != nil || !fresh {
			return err
		}
		if state == "withdrawn" {
			return nil
		}
		if c.Kind == "Delete" || !c.Public {
			return s.withdrawTx(ctx, t, c.Object)
		}
		// A public edit causes a new reference announcement; the object body is
		// fetched from its authenticated origin by receiving servers.
		rows, err := t.QueryContext(ctx, "SELECT DISTINCT "+"m.actor,m.host,m.inbox,m.follow_id,m.target,m.state"+" FROM members m JOIN deliveries d ON d.recipient=m.actor JOIN messages x ON x.id=d.message_id WHERE x.object_ref=? AND x.kind='Announce' AND EXISTS(SELECT 1 FROM members r WHERE r.actor=m.actor AND "+readyRecipientSQL+") ORDER BY m.actor", c.Object)
		if err != nil {
			return err
		}
		var members []Member
		for rows.Next() {
			m, err := scanMember(rows)
			if err != nil {
				rows.Close()
				return err
			}
			members = append(members, m)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if err := s.capacity(ctx, t, len(members)); err != nil {
			return err
		}
		id := s.base + "/activities/" + Hash("update", c.Activity)
		body, err := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Announce", "actor": s.base + "/actor", "object": c.Object, "to": []string{"https://www.w3.org/ns/activitystreams#Public"}, "cc": []string{s.base + "/followers"}})
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created) VALUES(?,'Announce',?,?,?,?,?)", id, body, source, follow, c.Object, now()); err != nil {
			return err
		}
		for _, m := range members {
			if err := insertDelivery(ctx, t, id, m); err != nil {
				return err
			}
		}
		return nil
	})
}

// withdrawTx cancels only nonterminal work. Undo is sent even to destinations
// with ambiguous delivery results, since an in-flight POST may have succeeded.
func (s *Store) withdrawTx(ctx context.Context, t *sql.Tx, object string) error {
	if _, err := t.ExecContext(ctx, "UPDATE messages SET body=x'' WHERE object_ref=? AND mode='original' AND kind IN ('Create','Announce','Update')", object); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "UPDATE activity_sources SET state='cancelled' WHERE object_ref=? AND kind IN ('Create','Announce','Update')", object); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "UPDATE objects SET state='withdrawn',updated=? WHERE id=?", now(), object); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',updated=?,last_error='object withdrawn' WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE object_ref=? AND kind IN ('Announce','Create','Update'))", now(), object); err != nil {
		return err
	}
	rows, err := t.QueryContext(ctx, `SELECT DISTINCT x.id,x.body,m.actor,m.host,m.inbox,m.follow_id,m.target,m.state
FROM messages x JOIN deliveries d ON d.message_id=x.id JOIN members m ON m.actor=d.recipient
WHERE x.object_ref=? AND x.kind='Announce' AND x.mode='reference' AND m.state='approved' ORDER BY x.id,m.actor`, object)
	if err != nil {
		return err
	}
	type undo struct {
		id     string
		body   []byte
		member Member
	}
	var work []undo
	for rows.Next() {
		var u undo
		m := &u.member
		if err := rows.Scan(&u.id, &u.body, &m.Actor, &m.Host, &m.Inbox, &m.FollowID, &m.Target, &m.State); err != nil {
			rows.Close()
			return err
		}
		work = append(work, u)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// Withdrawal is control-plane work derived from already admitted messages.
	// Do not reject opt-out/deletion because normal admission is full. New
	// publication remains backpressured until cancellation deliveries drain.
	for _, u := range work {
		id := s.base + "/activities/" + Hash("undo", u.id)
		var audience struct {
			To []string `json:"to"`
			CC []string `json:"cc"`
		}
		if err := json.Unmarshal(u.body, &audience); err != nil {
			return err
		}
		body, err := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Undo", "actor": s.base + "/actor", "object": json.RawMessage(u.body), "to": audience.To, "cc": audience.CC})
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,object_ref,created) VALUES(?,'Undo',?,?,?) ON CONFLICT(id) DO NOTHING", id, body, object, now()); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, "INSERT OR IGNORE INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,?,?,?,?,?,?)", Hash(id, u.member.Actor, u.member.FollowID), id, u.member.Actor, u.member.FollowID, u.member.Inbox, now(), now()); err != nil {
			return err
		}
	}
	return nil
}
