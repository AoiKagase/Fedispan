package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
// The state index would rescan all outstanding rows for every cursor window.
// Force the already-selected bounded INTEGER PRIMARY KEY range instead.
const membershipDeliveryCancelSQL = `UPDATE deliveries NOT INDEXED SET state='cancelled',updated=unixepoch(),last_error='membership changed'
 WHERE rowid>? AND rowid<=? AND state IN ('pending','queued') AND
 ((recipient=? AND recipient_follow=?) OR EXISTS(SELECT 1 FROM messages m WHERE m.id=deliveries.message_id AND m.source_actor=? AND m.source_follow=? AND m.kind IN ('Create','Update','Announce')))`

func (s *Store) AdvanceMembershipCancellations(ctx context.Context) error {
	var selected int64
	err := s.tx(ctx, func(t *sql.Tx) error {
		var event, cursor, maxDelivery, maxMessage, maxSource int64
		var actor, follow, phase, recipientCursor string
		err := t.QueryRowContext(ctx, `SELECT event_id,actor,follow_id,phase,cursor,max_delivery,max_message,max_source,recipient_cursor FROM membership_cancellations WHERE completed=0 AND retry_after<=unixepoch() ORDER BY touched,event_id LIMIT 1`).Scan(&event, &actor, &follow, &phase, &cursor, &maxDelivery, &maxMessage, &maxSource, &recipientCursor)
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
		case "deliveries":
			rows, err := t.QueryContext(ctx, "SELECT rowid FROM deliveries WHERE rowid>? AND rowid<=? ORDER BY rowid LIMIT 128", cursor, maxDelivery)
			if err != nil {
				return err
			}
			for rows.Next() {
				if err = rows.Scan(&end); err != nil {
					rows.Close()
					return err
				}
				count++
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			_, err = t.ExecContext(ctx, membershipDeliveryCancelSQL, cursor, end, actor, follow, actor, follow)
			if err != nil {
				return err
			}
			if count < 128 {
				phase, end = "messages", 0
			}
		case "messages":
			var id string
			err := t.QueryRowContext(ctx, `SELECT rowid,id FROM messages WHERE rowid>? AND rowid<=? AND source_actor=? AND source_follow=? AND kind IN ('Create','Update','Announce') ORDER BY rowid LIMIT 1`, cursor, maxMessage, actor, follow).Scan(&end, &id)
			if errors.Is(err, sql.ErrNoRows) {
				phase, end = "sources", 0
				recipientCursor = ""
				break
			}
			if err != nil {
				return err
			}
			next, done, err := s.membershipReferenceUndoTx(ctx, t, id, recipientCursor)
			if err != nil {
				return err
			}
			if !done {
				end = cursor
				recipientCursor = next
				break
			}
			recipientCursor = ""
			if _, err = t.ExecContext(ctx, "UPDATE messages SET body=x'' WHERE id=? AND mode='original' AND kind IN ('Create','Update','Announce')", id); err != nil {
				return err
			}
		case "sources":
			rows, err := t.QueryContext(ctx, `SELECT rowid FROM activity_sources WHERE rowid>? AND rowid<=? AND source_actor=? AND source_follow=? AND kind IN ('Create','Update','Announce') ORDER BY rowid LIMIT 128`, cursor, maxSource, actor, follow)
			if err != nil {
				return err
			}
			for rows.Next() {
				if err = rows.Scan(&end); err != nil {
					rows.Close()
					return err
				}
				count++
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if _, err = t.ExecContext(ctx, `UPDATE activity_sources SET state='cancelled' WHERE rowid>? AND rowid<=? AND source_actor=? AND source_follow=? AND kind IN ('Create','Update','Announce') AND state='active'`, cursor, end, actor, follow); err != nil {
				return err
			}
			if count < 128 {
				phase, end = "done", 0
			}
		default:
			return ErrConflict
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

func (s *Store) membershipReferenceUndoTx(ctx context.Context, t *sql.Tx, id, after string) (string, bool, error) {
	var body []byte
	var object string
	err := t.QueryRowContext(ctx, "SELECT body,object_ref FROM messages WHERE id=? AND mode='reference' AND kind='Announce'", id).Scan(&body, &object)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	// Freeze eligibility to the historical recipient tuple. A rejoined actor
	// with a new Follow/Inbox must not inherit this old notification.
	rows, err := t.QueryContext(ctx, `SELECT `+memberColumns+` FROM members WHERE state='approved' AND actor>? AND EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=? AND d.recipient=members.actor AND d.recipient_follow=members.follow_id AND d.inbox=members.inbox) ORDER BY actor LIMIT 128`, after, id)
	if err != nil {
		return "", false, err
	}
	var recipients []Member
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			rows.Close()
			return "", false, err
		}
		recipients = append(recipients, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", false, err
	}
	undo := s.base + "/activities/" + Hash("undo", id)
	encoded, err := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": undo, "type": "Undo", "actor": s.base + "/actor", "object": json.RawMessage(body), "to": []string{"https://www.w3.org/ns/activitystreams#Public"}})
	if err != nil {
		return "", false, err
	}
	if _, err = t.ExecContext(ctx, "INSERT OR IGNORE INTO messages(id,kind,body,object_ref,created) VALUES(?,'Undo',?,?,?)", undo, encoded, object, now()); err != nil {
		return "", false, err
	}
	for _, m := range recipients {
		if _, err = t.ExecContext(ctx, "INSERT OR IGNORE INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,?,?,?,?,?,?)", Hash(undo, m.Actor, m.FollowID), undo, m.Actor, m.FollowID, m.Inbox, now(), now()); err != nil {
			return "", false, err
		}
	}
	if len(recipients) > 0 {
		after = recipients[len(recipients)-1].Actor
	}
	return after, len(recipients) < 128, nil
}
