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

// A changed Follow/Inbox never inherits the candidate. Expansion is bounded by
// the task cursor, not by outstanding notifications or physical database size.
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
