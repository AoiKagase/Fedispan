package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

func migrateMembershipStaging(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS membership_cancellations(
 event_id INTEGER PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,
 phase TEXT NOT NULL,cursor INTEGER NOT NULL DEFAULT 0,recipient_cursor TEXT NOT NULL DEFAULT '',
 max_delivery INTEGER NOT NULL,max_message INTEGER NOT NULL,max_source INTEGER NOT NULL,
 touched INTEGER NOT NULL DEFAULT 0,completed INTEGER NOT NULL DEFAULT 0,retry_after INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS membership_cancellation_progress ON membership_cancellations(completed,touched,event_id);
 CREATE INDEX IF NOT EXISTS membership_cancellation_touched ON membership_cancellations(touched);
 CREATE INDEX IF NOT EXISTS messages_member_enrollment ON messages(source_actor,source_follow);
 CREATE TRIGGER IF NOT EXISTS membership_cancellation_count AFTER UPDATE OF state ON deliveries
 WHEN NEW.state='cancelled' AND OLD.state IN ('pending','queued') BEGIN
 UPDATE membership_events SET cancelled=cancelled+1 WHERE id IN
 (SELECT c.event_id FROM membership_cancellations c WHERE c.completed=0 AND NEW.rowid<=c.max_delivery AND
 ((NEW.recipient=c.actor AND NEW.recipient_follow=c.follow_id) OR EXISTS(SELECT 1 FROM messages m WHERE m.id=NEW.message_id AND m.rowid<=c.max_message AND m.source_actor=c.actor AND m.source_follow=c.follow_id AND m.kind IN ('Create','Update','Announce')))); END;
 PRAGMA user_version=18;`)
	if err != nil {
		return err
	}
	return t.Commit()
}

// A bounded existence probe chooses the staged path without counting the ledger.
func stageMembershipNeeded(ctx context.Context, t *sql.Tx) (bool, error) {
	for _, table := range []string{"deliveries", "messages", "activity_sources"} {
		var n int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT rowid FROM "+table+" LIMIT 65)").Scan(&n); err != nil {
			return false, err
		}
		if n > 64 {
			return true, nil
		}
	}
	return false, nil
}

func stageMembershipTx(ctx context.Context, t *sql.Tx, actor, follow, state, reason string) error {
	if _, err := t.ExecContext(ctx, "UPDATE members SET state=? WHERE actor=? AND follow_id=?", state, actor, follow); err != nil {
		return err
	}
	r, err := t.ExecContext(ctx, "INSERT INTO membership_events(actor,follow_id,reason,created,cancelled) VALUES(?,?,?,?,0)", actor, follow, reason, now())
	if err != nil {
		return err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, `INSERT INTO membership_cancellations(event_id,actor,follow_id,phase,max_delivery,max_message,max_source)
 VALUES(?,?,?,'deliveries',(SELECT coalesce(max(rowid),0) FROM deliveries),(SELECT coalesce(max(rowid),0) FROM messages),(SELECT coalesce(max(rowid),0) FROM activity_sources))`, id, actor, follow)
	return err
}

// AdvanceMembershipCancellations commits one bounded phase. The immediate
// membership state/follow mismatch already denies old workers, retries and GETs.
// Cursors, accounting and generated Undo rows commit together and resume safely.
func (s *Store) AdvanceMembershipCancellations(ctx context.Context) error {
	return s.advanceMembershipCancellation(ctx, 0)
}

// A nonzero event selects an existing cancellation for offline cleanup.
func (s *Store) advanceMembershipCancellation(ctx context.Context, target int64) error {
	ctx = observeOutboxContext(ctx)
	var selected int64
	err := s.tx(ctx, func(t *sql.Tx) error {
		var event, cursor, maxDelivery, maxMessage, maxSource int64
		var actor, follow, phase, recipientCursor string
		query := `SELECT event_id,actor,follow_id,phase,cursor,max_delivery,max_message,max_source,recipient_cursor FROM membership_cancellations WHERE completed=0 AND retry_after<=unixepoch()`
		var args []any
		if target != 0 {
			query += " AND event_id=?"
			args = append(args, target)
		}
		query += " ORDER BY touched,event_id LIMIT 1"
		err := t.QueryRowContext(ctx, query, args...).Scan(&event, &actor, &follow, &phase, &cursor, &maxDelivery, &maxMessage, &maxSource, &recipientCursor)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		selected = event
		end := cursor
		count := 0
		switch phase {
		case "deliveries", "recipient_deliveries":
			if phase == "deliveries" {
				// Resume an old global cursor by seeking the scoped index from
				// its beginning. Previously cancelled rows cannot be recounted.
				cursor = 0
			}
			ids, err := membershipRowIDs(ctx, t, membershipRecipientPageSQL, actor, follow, cursor, maxDelivery, membershipDeliveryPage)
			if err != nil {
				return err
			}
			if err := cancelMembershipRows(ctx, t, ids); err != nil {
				return err
			}
			phase = "recipient_deliveries"
			if len(ids) > 0 {
				end = ids[len(ids)-1]
			}
			if len(ids) < membershipDeliveryPage {
				phase, end, recipientCursor = "source_deliveries", 0, ""
			}
		case "source_deliveries":
			var done bool
			end, recipientCursor, done, err = advanceMembershipSourceTx(ctx, t, actor, follow, cursor, maxMessage, maxDelivery, recipientCursor)
			if err != nil {
				return err
			}
			if done {
				phase, end, recipientCursor = "messages", 0, ""
			}
		case "messages":
			var done bool
			end, recipientCursor, done, err = s.advanceMembershipMessagesTx(ctx, t, strconv.FormatInt(event, 10), actor, follow, cursor, maxMessage, recipientCursor)
			if err != nil {
				return err
			}
			if done {
				phase, end, recipientCursor = "sources", 0, ""
			}
		case "sources":
			rows, err := t.QueryContext(ctx, `SELECT rowid,kind FROM activity_sources WHERE rowid>? AND rowid<=? AND source_actor=? AND source_follow=? ORDER BY rowid LIMIT 128`, cursor, maxSource, actor, follow)
			if err != nil {
				return err
			}
			var selected []int64
			for rows.Next() {
				var kind string
				if err = rows.Scan(&end, &kind); err != nil {
					rows.Close()
					return err
				}
				count++
				if membershipPublication(kind) {
					selected = append(selected, end)
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(selected)
			if err != nil {
				return err
			}
			if _, err = t.ExecContext(ctx, `UPDATE activity_sources NOT INDEXED SET state='cancelled' WHERE rowid IN (SELECT value FROM json_each(?)) AND state='active'`, string(encoded)); err != nil {
				return err
			}
			if count < 128 {
				phase, end = "done", 0
			}
		case "undo_wait":
			var pending bool
			recipientCursor, pending, err = s.advanceDeferredUndoTx(ctx, t, "membership", strconv.FormatInt(event, 10), recipientCursor)
			if err != nil {
				return err
			}
			if !pending {
				phase, end = "done", 0
			}
		default:
			return ErrConflict
		}
		if phase == "done" {
			pending, err := deferredUndoPending(ctx, t, "membership", strconv.FormatInt(event, 10))
			if err != nil {
				return err
			}
			if pending {
				phase, recipientCursor = "undo_wait", ""
			}
		}
		_, err = t.ExecContext(ctx, `UPDATE membership_cancellations SET phase=?,cursor=?,recipient_cursor=?,retry_after=0,failures=0,touched=(SELECT coalesce(max(touched),0)+1 FROM membership_cancellations),completed=CASE WHEN ?='done' THEN unixepoch() ELSE 0 END WHERE event_id=?`, phase, end, recipientCursor, phase, event)
		return err
	})
	if err != nil && selected != 0 {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
		defer cancel()
		_, _ = s.db.ExecContext(c, `UPDATE membership_cancellations SET failures=failures+1,retry_after=unixepoch()+5,touched=(SELECT coalesce(max(touched),0)+1 FROM membership_cancellations) WHERE event_id=? AND completed=0`, selected)
	}
	return err
}

func (s *Store) membershipReferenceUndoTx(ctx context.Context, t *sql.Tx, task, id, after string, limit int) (string, bool, int, error) {
	var reference bool
	err := t.QueryRowContext(ctx, "SELECT mode='reference' AND kind='Announce' FROM messages WHERE id=?", id).Scan(&reference)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true, 0, nil
	}
	if err != nil {
		return "", false, 0, err
	}
	if !reference {
		return "", true, 0, nil
	}
	var body []byte
	if err := t.QueryRowContext(ctx, "SELECT body FROM messages WHERE id=?", id).Scan(&body); err != nil {
		return "", false, 0, err
	}
	if !json.Valid(body) {
		return "", false, 0, ErrConflict
	}
	// Freeze eligibility to the historical recipient tuple. A rejoined actor
	// with a new Follow/Inbox must not inherit this old notification.
	rows, err := t.QueryContext(ctx, `SELECT `+memberColumns+` FROM members WHERE state='approved' AND actor>? AND EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=? AND d.recipient=members.actor AND d.recipient_follow=members.follow_id AND d.inbox=members.inbox) ORDER BY actor LIMIT ?`, after, id, limit)
	if err != nil {
		return "", false, 0, err
	}
	var recipients []Member
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			rows.Close()
			return "", false, 0, err
		}
		recipients = append(recipients, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", false, 0, err
	}
	for i, m := range recipients {
		advanced, err := s.tryReferenceUndoTx(ctx, t, id, m)
		if err != nil || !advanced {
			return after, false, i, err
		}
		after = m.Actor
	}
	return after, len(recipients) < limit, len(recipients), nil
}
