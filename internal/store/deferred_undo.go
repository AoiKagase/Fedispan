package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

func currentUndoRecipient(ctx context.Context, t *sql.Tx, m Member) (bool, error) {
	var ok bool
	err := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM members r WHERE r.actor=? AND r.follow_id=? AND r.inbox=? AND r.state='approved'
 AND NOT EXISTS(SELECT 1 FROM actor_deletions x WHERE x.actor=r.actor)
 AND NOT EXISTS(SELECT 1 FROM communication_blocks b JOIN members blocked ON blocked.actor=b.actor WHERE blocked.host=r.host))`, m.Actor, m.FollowID, m.Inbox).Scan(&ok)
	return ok, err
}

// tryReferenceUndoTx returns false only when capacity defers an otherwise
// eligible notification. A changed Follow/Inbox never inherits the candidate.
func (s *Store) tryReferenceUndoTx(ctx context.Context, t *sql.Tx, original string, m Member) (bool, error) {
	ok, err := currentUndoRecipient(ctx, t, m)
	if err != nil || !ok {
		return !ok && err == nil, err
	}
	undo := s.base + "/activities/" + Hash("undo", original)
	var exists bool
	if err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deliveries WHERE id=?)", Hash(undo, m.Actor, m.FollowID)).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return true, nil
	}
	if !s.reserveUndoCapacity(m.Actor) {
		return false, nil
	}
	var body []byte
	var object string
	if err := t.QueryRowContext(ctx, "SELECT body,object_ref FROM messages WHERE id=? AND mode='reference' AND kind='Announce'", original).Scan(&body, &object); err != nil {
		return false, err
	}
	encoded, err := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": undo, "type": "Undo", "actor": s.base + "/actor", "object": json.RawMessage(body), "to": []string{"https://www.w3.org/ns/activitystreams#Public"}})
	if err != nil {
		return false, err
	}
	if _, err := t.ExecContext(ctx, "INSERT OR IGNORE INTO messages(id,kind,body,object_ref,created) VALUES(?,'Undo',?,?,?)", undo, encoded, object, now()); err != nil {
		return false, err
	}
	return true, insertFrozenActorDelivery(ctx, t, undo, m)
}

// QueueReferenceUndo keeps the existing message/recipient cursors restartable:
// a cursor advances only after expansion or durable deferred-tuple insertion.
func (s *Store) queueReferenceUndoTx(ctx context.Context, t *sql.Tx, kind, task, original string, m Member) (bool, error) {
	done, err := s.tryReferenceUndoTx(ctx, t, original, m)
	if err != nil || done {
		return done, err
	}
	var exists bool
	if err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deferred_undos WHERE task_kind=? AND task_id=? AND message_id=? AND recipient=?)", kind, task, original, m.Actor).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return true, nil
	}
	s.capacityMu.Lock()
	if s.deferredCapacity >= MaxDeferredUndos {
		s.capacityMu.Unlock()
		return false, nil
	}
	s.deferredCapacity++
	s.capacityMu.Unlock()
	_, err = t.ExecContext(ctx, `INSERT INTO deferred_undos(task_kind,task_id,message_id,recipient,recipient_follow,inbox,created) VALUES(?,?,?,?,?,?,?)`, kind, task, original, m.Actor, m.FollowID, m.Inbox, now())
	return err == nil, err
}

func deferredUndoPending(ctx context.Context, t *sql.Tx, kind, task string) (bool, error) {
	var pending bool
	err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deferred_undos WHERE task_kind=? AND task_id=?)", kind, task).Scan(&pending)
	return pending, err
}

// The primary-key tuple is also the persistent scan order. Full destinations
// cannot hide later recipients; one bounded page rotates on each invocation.
func (s *Store) advanceDeferredUndoTx(ctx context.Context, t *sql.Tx, kind, task, cursor string) (string, bool, error) {
	var after [2]string
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &after); err != nil {
			return cursor, true, err
		}
	}
	rows, err := t.QueryContext(ctx, `SELECT message_id,recipient,recipient_follow,inbox FROM deferred_undos
 WHERE task_kind=? AND task_id=? AND (message_id,recipient)>(?,?) ORDER BY message_id,recipient LIMIT 128`, kind, task, after[0], after[1])
	if err != nil {
		return cursor, true, err
	}
	type candidate struct {
		message string
		member  Member
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.message, &c.member.Actor, &c.member.FollowID, &c.member.Inbox); err != nil {
			rows.Close()
			return cursor, true, err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return cursor, true, err
	}
	for _, c := range candidates {
		done, err := s.tryReferenceUndoTx(ctx, t, c.message, c.member)
		if err != nil {
			return cursor, true, err
		}
		if done {
			if _, err := t.ExecContext(ctx, "DELETE FROM deferred_undos WHERE task_kind=? AND task_id=? AND message_id=? AND recipient=?", kind, task, c.message, c.member.Actor); err != nil {
				return cursor, true, err
			}
		}
		after = [2]string{c.message, c.member.Actor}
	}
	next := ""
	if len(candidates) == 128 {
		encoded, err := json.Marshal(after)
		if err != nil {
			return cursor, true, err
		}
		next = string(encoded)
	}
	pending, err := deferredUndoPending(ctx, t, kind, task)
	return next, pending, err
}
