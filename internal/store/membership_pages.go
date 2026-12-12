package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
)

const membershipDeliveryPage = 1000
const membershipMessagePage = 128

const membershipRecipientPageSQL = `SELECT rowid FROM deliveries INDEXED BY deliveries_pending_recipient
 WHERE recipient=? AND recipient_follow=? AND state IN ('pending','queued') AND rowid>? AND rowid<=? ORDER BY rowid LIMIT ?`

const membershipSourceDeliveryPageSQL = `SELECT rowid FROM deliveries INDEXED BY deliveries_pending_message
 WHERE message_id=? AND state IN ('pending','queued') AND rowid>? AND rowid<=? ORDER BY rowid LIMIT ?`

const preserveClosingUndoSQL = ` AND NOT EXISTS(SELECT 1 FROM reverse_follows f
 WHERE f.undo_delivery_id=deliveries.id AND f.follow_id=deliveries.recipient_follow AND f.phase='closing')`

const membershipCancelSelectedSQL = `UPDATE deliveries NOT INDEXED SET state='cancelled',updated=unixepoch(),last_error='membership changed'
 WHERE rowid IN (SELECT value FROM json_each(?)) AND state IN ('pending','queued')` + preserveClosingUndoSQL

func membershipRowIDs(ctx context.Context, t *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := t.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func cancelMembershipRows(ctx context.Context, t *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, membershipCancelSelectedSQL, string(encoded))
	return err
}

type membershipMessage struct {
	row      int64
	id, kind string
}

func membershipMessages(ctx context.Context, t *sql.Tx, actor, follow string, cursor, maximum int64, limit int) ([]membershipMessage, error) {
	// Kind is filtered after the bounded page. A long Delete/Undo prefix must
	// not turn LIMIT into an unbounded scan, nor be erased as publication data.
	rows, err := t.QueryContext(ctx, `SELECT rowid,id,kind FROM messages INDEXED BY messages_member_enrollment
 WHERE source_actor=? AND source_follow=? AND rowid>? AND rowid<=? ORDER BY rowid LIMIT ?`, actor, follow, cursor, maximum, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []membershipMessage
	for rows.Next() {
		var m membershipMessage
		if err := rows.Scan(&m.row, &m.id, &m.kind); err != nil {
			return nil, err
		}
		page = append(page, m)
	}
	return page, rows.Err()
}

func membershipPublication(kind string) bool {
	return kind == "Create" || kind == "Update" || kind == "Announce"
}

func advanceMembershipSourceTx(ctx context.Context, t *sql.Tx, actor, follow string, cursor, maxMessage, maxDelivery int64, after string) (int64, string, bool, error) {
	var deliveryCursor int64
	if after != "" {
		var err error
		deliveryCursor, err = strconv.ParseInt(after, 10, 64)
		if err != nil || deliveryCursor < 0 {
			return cursor, after, false, ErrConflict
		}
	}
	page, err := membershipMessages(ctx, t, actor, follow, cursor, maxMessage, membershipMessagePage)
	if err != nil {
		return cursor, after, false, err
	}
	used := 0
	for _, m := range page {
		if used >= membershipDeliveryPage {
			return cursor, after, false, nil
		}
		used++
		if membershipPublication(m.kind) {
			remaining := membershipDeliveryPage - used
			if remaining == 0 {
				return cursor, after, false, nil
			}
			ids, err := membershipRowIDs(ctx, t, membershipSourceDeliveryPageSQL, m.id, deliveryCursor, maxDelivery, remaining)
			if err != nil {
				return cursor, after, false, err
			}
			if err := cancelMembershipRows(ctx, t, ids); err != nil {
				return cursor, after, false, err
			}
			used += len(ids)
			if len(ids) == remaining {
				return cursor, strconv.FormatInt(ids[len(ids)-1], 10), false, nil
			}
		}
		cursor, after, deliveryCursor = m.row, "", 0
	}
	return cursor, after, len(page) < membershipMessagePage, nil
}

func (s *Store) advanceMembershipMessagesTx(ctx context.Context, t *sql.Tx, actor, follow string, cursor, maxMessage int64, after string) (int64, string, bool, error) {
	page, err := membershipMessages(ctx, t, actor, follow, cursor, maxMessage, membershipMessagePage)
	if err != nil {
		return cursor, after, false, err
	}
	remaining := membershipMessagePage
	for _, m := range page {
		if membershipPublication(m.kind) {
			next, done, used, err := s.membershipReferenceUndoTx(ctx, t, m.id, after, remaining)
			if err != nil {
				return cursor, after, false, err
			}
			remaining -= used
			if !done {
				return cursor, next, false, nil
			}
			if _, err := t.ExecContext(ctx, "UPDATE messages SET body=x'' WHERE id=? AND mode='original' AND kind IN ('Create','Update','Announce')", m.id); err != nil {
				return cursor, after, false, err
			}
		}
		cursor, after = m.row, ""
		if remaining == 0 {
			return cursor, after, false, nil
		}
	}
	return cursor, after, len(page) < membershipMessagePage, nil
}
