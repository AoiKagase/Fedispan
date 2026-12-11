package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"time"
)

const actorSnapshotLimit = 1024

// migrateActorNotificationCounts preserves notification outcomes after delivery GC.
// Pre-migration expired recipients cannot be reconstructed from completed cursors.
func migrateActorNotificationCounts(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	var migrated bool
	if err = t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('actor_cancellations') WHERE name='expired_recipients')").Scan(&migrated); err != nil {
		return err
	}
	if !migrated {
		if _, err = t.ExecContext(ctx, `ALTER TABLE actor_cancellations ADD COLUMN expired_recipients INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN expanded_recipients INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellation_members ADD COLUMN notification_checked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN notification_pending INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN notification_queued INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN notification_sent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN notification_dead INTEGER NOT NULL DEFAULT 0;
ALTER TABLE actor_cancellations ADD COLUMN notification_cancelled INTEGER NOT NULL DEFAULT 0;
UPDATE actor_cancellations SET expanded_recipients=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message),notification_pending=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message AND d.state='pending'),notification_queued=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message AND d.state='queued'),notification_sent=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message AND d.state='sent'),notification_dead=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message AND d.state='dead'),notification_cancelled=(SELECT count(*) FROM deliveries d WHERE d.message_id=actor_cancellations.notification_message AND d.state='cancelled') WHERE notification_message<>'';`); err != nil {
			return err
		}
	}
	if _, err = t.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS actor_cancellations_notification ON actor_cancellations(notification_message) WHERE notification_message<>'';
CREATE TRIGGER IF NOT EXISTS actor_notification_insert AFTER INSERT ON deliveries BEGIN
UPDATE actor_cancellations SET expanded_recipients=expanded_recipients+1,notification_pending=notification_pending+(NEW.state='pending'),notification_queued=notification_queued+(NEW.state='queued'),notification_sent=notification_sent+(NEW.state='sent'),notification_dead=notification_dead+(NEW.state='dead'),notification_cancelled=notification_cancelled+(NEW.state='cancelled') WHERE notification_message=NEW.message_id AND notification_message<>'';
END;
CREATE TRIGGER IF NOT EXISTS actor_notification_state AFTER UPDATE OF state ON deliveries WHEN OLD.state<>NEW.state BEGIN
UPDATE actor_cancellations SET notification_pending=notification_pending+(NEW.state='pending')-(OLD.state='pending'),notification_queued=notification_queued+(NEW.state='queued')-(OLD.state='queued'),notification_sent=notification_sent+(NEW.state='sent')-(OLD.state='sent'),notification_dead=notification_dead+(NEW.state='dead')-(OLD.state='dead'),notification_cancelled=notification_cancelled+(NEW.state='cancelled')-(OLD.state='cancelled') WHERE notification_message=NEW.message_id AND notification_message<>'';
END;
PRAGMA user_version=16;`); err != nil {
		return err
	}
	return t.Commit()
}

func migrateActorCancellations(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS deliveries_message_recipient ON deliveries(message_id,recipient);
 CREATE TABLE IF NOT EXISTS actor_cancellations(
 id TEXT PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,phase TEXT NOT NULL,cursor INTEGER NOT NULL DEFAULT 0,
 member_cursor TEXT NOT NULL DEFAULT '',max_message INTEGER NOT NULL,max_delivery INTEGER NOT NULL,max_source INTEGER NOT NULL,
 max_object INTEGER NOT NULL,max_tentative INTEGER NOT NULL,max_lifecycle INTEGER NOT NULL,max_activity INTEGER NOT NULL,
 notification_message TEXT NOT NULL DEFAULT '',event_id INTEGER NOT NULL DEFAULT 0,created INTEGER NOT NULL,touched INTEGER NOT NULL DEFAULT 0,completed INTEGER NOT NULL DEFAULT 0,cancelled INTEGER NOT NULL DEFAULT 0,retry_after INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS members_state_actor ON members(state,actor);
 CREATE INDEX IF NOT EXISTS activity_sources_author_kind ON activity_sources(author,kind,id);
 CREATE INDEX IF NOT EXISTS actor_cancellations_actor ON actor_cancellations(actor,notification_message,completed);
 CREATE INDEX IF NOT EXISTS actor_cancellations_touched ON actor_cancellations(touched);
 CREATE INDEX IF NOT EXISTS actor_cancellations_progress ON actor_cancellations(completed,touched,id);
 CREATE TABLE IF NOT EXISTS actor_cancellation_members(task_id TEXT NOT NULL REFERENCES actor_cancellations(id),actor TEXT NOT NULL,follow_id TEXT NOT NULL,inbox TEXT NOT NULL,PRIMARY KEY(task_id,actor));
 CREATE TRIGGER IF NOT EXISTS actor_cancellation_count AFTER UPDATE OF state ON deliveries
 WHEN NEW.state='cancelled' AND OLD.state IN ('pending','queued') BEGIN
 UPDATE membership_events SET cancelled=cancelled+1 WHERE id IN
 (SELECT c.event_id FROM actor_cancellations c JOIN messages m ON m.id=NEW.message_id
 WHERE c.event_id<>0 AND c.notification_message='' AND c.completed=0 AND c.actor IN (NEW.recipient,m.source_actor)
 AND NEW.rowid<=c.max_delivery AND m.rowid<=c.max_message AND c.follow_id<>'' AND
 (NEW.recipient=c.actor AND NEW.recipient_follow=c.follow_id OR m.kind IN ('Create','Update','Announce') AND m.source_actor=c.actor AND m.source_follow=c.follow_id));
 UPDATE actor_cancellations SET cancelled=cancelled+1 WHERE notification_message='' AND completed=0 AND NEW.rowid<=max_delivery
 AND actor IN (NEW.recipient,(SELECT source_actor FROM messages WHERE id=NEW.message_id),
 (SELECT activity_author FROM messages WHERE id=NEW.message_id),
 (SELECT a.actor FROM activity_sources a JOIN messages m ON m.source_activity=a.id WHERE m.id=NEW.message_id),
 (SELECT v.author FROM verified_objects v JOIN messages m ON m.object_ref=v.object_ref WHERE m.id=NEW.message_id)) AND EXISTS(
 SELECT 1 FROM messages m WHERE m.id=NEW.message_id AND m.rowid<=actor_cancellations.max_message AND (
 (NEW.recipient=actor_cancellations.actor AND NEW.recipient_follow=actor_cancellations.follow_id AND actor_cancellations.follow_id<>'') OR
 (m.kind IN ('Create','Update','Announce') AND (
 (m.source_actor=actor_cancellations.actor AND m.source_follow=actor_cancellations.follow_id AND actor_cancellations.follow_id<>'') OR
 EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND a.actor=actor_cancellations.actor) OR
 EXISTS(SELECT 1 FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE o.id=m.object_ref AND v.author=actor_cancellations.actor AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id))))));
 END;
 PRAGMA user_version=15;`)
	if err != nil {
		return err
	}
	return t.Commit()
}

// This probe bounds every collection consumed by the legacy synchronous path.
// A large unrelated collection deliberately selects staging as well.
func actorDeleteNeedsStaging(ctx context.Context, t *sql.Tx) (bool, error) {
	for _, table := range []string{"members", "messages", "deliveries", "activity_sources", "objects", "tentative_objects", "lifecycle_recipients", "activity_recipients"} {
		var n int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM "+table+" LIMIT 65)").Scan(&n); err != nil {
			return false, err
		}
		if n > 64 {
			return true, nil
		}
	}
	return false, nil
}

type actorCancellation struct {
	id, actor, follow, phase, memberCursor, notification                                                    string
	cursor, maxMessage, maxDelivery, maxSource, maxObject, maxTentative, maxLifecycle, maxActivity, eventID int64
}

func snapshotActorCancellation(ctx context.Context, t *sql.Tx, id, actor, follow, notification string, eventID int64) error {
	rows, err := t.QueryContext(ctx, "SELECT actor,follow_id,inbox FROM members WHERE state='approved' ORDER BY actor LIMIT ?", actorSnapshotLimit+1)
	if err != nil {
		return err
	}
	var members []Member
	for rows.Next() {
		var m Member
		if err = rows.Scan(&m.Actor, &m.FollowID, &m.Inbox); err != nil {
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
	if len(members) > actorSnapshotLimit {
		return ErrCapacity
	}
	phase := "messages"
	if notification != "" {
		phase = "lifecycle"
	}
	_, err = t.ExecContext(ctx, `INSERT INTO actor_cancellations(id,actor,follow_id,phase,max_message,max_delivery,max_source,max_object,max_tentative,max_lifecycle,max_activity,notification_message,event_id,created)
 VALUES(?,?,?, ?, (SELECT coalesce(max(rowid),0) FROM messages),(SELECT coalesce(max(rowid),0) FROM deliveries),
 (SELECT coalesce(max(rowid),0) FROM activity_sources),(SELECT coalesce(max(rowid),0) FROM objects),
 (SELECT coalesce(max(rowid),0) FROM tentative_objects),(SELECT coalesce(max(rowid),0) FROM lifecycle_recipients),
 (SELECT coalesce(max(rowid),0) FROM activity_recipients),?,?,?)`, id, actor, follow, phase, notification, eventID, now())
	if err != nil {
		return err
	}
	for _, m := range members {
		if _, err = t.ExecContext(ctx, "INSERT INTO actor_cancellation_members(task_id,actor,follow_id,inbox) VALUES(?,?,?,?)", id, m.Actor, m.FollowID, m.Inbox); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) stageActorDeleteTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	fresh, err := receipt(ctx, t, c.ID, c.Actor, "Delete")
	if err != nil {
		return err
	}
	if !fresh {
		return ErrConflict
	}
	if err = saveActivityDigest(ctx, t, c); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, "INSERT INTO actor_deletions VALUES(?,?,?)", c.Actor, c.ID, now()); err != nil {
		return err
	}
	var follow, state string
	err = t.QueryRowContext(ctx, "SELECT follow_id,state FROM members WHERE actor=?", c.Actor).Scan(&follow, &state)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var eventID int64
	if err == nil {
		if follow == "" {
			return ErrForbidden
		}
		if state != "left" {
			r, e := t.ExecContext(ctx, "INSERT INTO membership_events(actor,follow_id,reason,created,cancelled) VALUES(?,?,'actor_deleted',?,0)", c.Actor, follow, now())
			if e != nil {
				return e
			}
			eventID, e = r.LastInsertId()
			if e != nil {
				return e
			}
		}
	}
	// Freeze candidates before the target enrollment is retired.
	if err = snapshotActorCancellation(ctx, t, Hash("actor-cancel", c.Actor), c.Actor, follow, "", eventID); err != nil {
		return err
	}
	if follow != "" {
		if _, err = t.ExecContext(ctx, "UPDATE members SET state='left' WHERE actor=? AND follow_id=?", c.Actor, follow); err != nil {
			return err
		}
	}
	if _, err = t.ExecContext(ctx, `INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) VALUES(?,?,'Delete',?,?,'',?,?,'active',0,?,?,?)`, c.ID, c.Actor, c.Actor, c.Actor, c.Mode, c.Signature, now(), source.Actor, source.FollowID); err != nil {
		return err
	}
	if c.Public && c.Mode == "original" {
		return s.stageActorNotificationTx(ctx, t, c, source)
	}
	return nil
}

func (s *Store) stageActorNotificationTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	retention := c.Retention
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	if retention > 7*24*time.Hour {
		retention = 7 * 24 * time.Hour
	}
	expires := time.Now().Add(retention)
	if !c.Expires.IsZero() && c.Expires.Before(expires) {
		expires = c.Expires
	}
	if expires.Unix() <= now() {
		return ErrForbidden
	}
	_, err := t.ExecContext(ctx, `INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_author)
 VALUES(?,'Delete',?,?,?,?,?,'original',?,?,?)`, c.ID, c.Body, source.Actor, source.FollowID, c.Actor, now(), c.ID, expires.Unix(), c.Author)
	if err != nil {
		return err
	}
	taskID := Hash("actor-notification", c.ID)
	if err = snapshotActorCancellation(ctx, t, taskID, c.Actor, "", c.ID, 0); err != nil {
		return err
	}
	// Frozen candidates already live in actor_cancellation_members until the
	// task completes. Only confirmed historical audience belongs in the
	// permanent result ledger; recordActorNotificationResult/the delivery
	// trigger create those rows in the same transaction as expansion.
	// Legacy unexpanded/unknown rows remain intact and are never inferred.
	return nil
}

// Only already-present C/U/A messages belong to the cleanup scope. Message
// source tuples are immutable; suppressed Create recovery has no message yet.
const actorCancellationMessageScope = `m.kind IN ('Create','Update','Announce') AND (
 EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND a.actor=?) OR
 EXISTS(SELECT 1 FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE o.id=m.object_ref AND v.author=? AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id)) OR
 (m.source_actor=? AND m.source_follow=? AND ?<>''))`

// A late worker must consult this before recording success, even when the
// physical delivery cursor has not reached its row yet.
const actorCancellationDeliveryBarrier = `EXISTS(SELECT 1 FROM actor_cancellations c
 WHERE c.notification_message='' AND c.completed=0 AND deliveries.rowid<=c.max_delivery AND m.rowid<=c.max_message
 AND c.actor IN (deliveries.recipient,m.source_actor,m.activity_author,
 (SELECT a.actor FROM activity_sources a WHERE a.id=m.source_activity),
 (SELECT v.author FROM verified_objects v WHERE v.object_ref=m.object_ref)) AND (
 (deliveries.recipient=c.actor AND deliveries.recipient_follow=c.follow_id AND c.follow_id<>'') OR
 (m.kind IN ('Create','Update','Announce') AND (
 m.source_actor=c.actor AND m.source_follow=c.follow_id AND c.follow_id<>'' OR
 EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND a.actor=c.actor) OR
 EXISTS(SELECT 1 FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE o.id=m.object_ref AND v.author=c.actor AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id))))))`

// Pending rows from a deleted forwarding enrollment do not suppress a
// same-version authenticated recovery. Attempt evidence remains independent.
const actorCancellationPendingSource = `NOT EXISTS(SELECT 1 FROM actor_deletions x WHERE x.actor=p.source_actor)`

func actorCancellationBarred(ctx context.Context, t *sql.Tx, j jobqueue.Job) (bool, error) {
	var barred bool
	err := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM deliveries JOIN messages m ON m.id=deliveries.message_id WHERE deliveries.id=? AND deliveries.generation=? AND deliveries.state IN ('pending','queued') AND `+actorCancellationDeliveryBarrier+`)`, j.DeliveryID, j.Generation).Scan(&barred)
	return barred, err
}

// AdvanceActorDeletions performs one durable SQLite maintenance batch. Redis
// availability and mkq identity never participate in this local transaction.
func (s *Store) AdvanceActorDeletions(ctx context.Context, limit int) error {
	if limit < 1 || limit > 128 {
		return fmt.Errorf("invalid actor cancellation batch")
	}
	var selected string
	err := s.tx(ctx, func(t *sql.Tx) error {
		var c actorCancellation
		e := t.QueryRowContext(ctx, `SELECT id,actor,follow_id,phase,cursor,member_cursor,max_message,max_delivery,max_source,max_object,max_tentative,max_lifecycle,max_activity,notification_message,event_id
FROM actor_cancellations WHERE completed=0 AND retry_after<=unixepoch()
ORDER BY CASE WHEN (SELECT coalesce(max(touched),0) FROM actor_cancellations)%2=0 AND notification_message<>''
 THEN coalesce((SELECT original_expires FROM messages WHERE id=notification_message),9223372036854775807)
 ELSE 9223372036854775807 END,touched,id LIMIT 1`).Scan(&c.id, &c.actor, &c.follow, &c.phase, &c.cursor, &c.memberCursor, &c.maxMessage, &c.maxDelivery, &c.maxSource, &c.maxObject, &c.maxTentative, &c.maxLifecycle, &c.maxActivity, &c.notification, &c.eventID)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		selected = c.id
		if c.phase == "messages" {
			e = s.expandActorReferenceBatch(ctx, t, &c, limit)
		} else {
			e = s.advanceActorRows(ctx, t, &c, limit)
		}
		if e != nil {
			return e
		}
		_, e = t.ExecContext(ctx, "UPDATE actor_cancellations SET phase=?,cursor=?,member_cursor=?,retry_after=0,failures=0,touched=(SELECT coalesce(max(touched),0)+1 FROM actor_cancellations),completed=CASE WHEN ?='done' THEN unixepoch() ELSE 0 END WHERE id=?", c.phase, c.cursor, c.memberCursor, c.phase, c.id)
		return e
	})
	if err != nil && selected != "" {
		// Persist only generic retry metadata, never raw SQLite/body errors. A full
		// database can also reject this update; the original cursor still rolled back.
		retry, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
		defer cancel()
		_, _ = s.db.ExecContext(retry, "UPDATE actor_cancellations SET retry_after=unixepoch()+5,failures=failures+1,touched=(SELECT coalesce(max(touched),0)+1 FROM actor_cancellations) WHERE id=? AND completed=0", selected)
	}
	return err
}

func (s *Store) expandActorReferenceBatch(ctx context.Context, t *sql.Tx, c *actorCancellation, limit int) error {
	for n := 0; n < limit && c.phase == "messages"; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.expandActorReferenceUnit(ctx, t, c, 1); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) expandActorReferenceUnit(ctx context.Context, t *sql.Tx, c *actorCancellation, limit int) error {
	var row int64
	var id, mode, kind, object string
	var body []byte
	var scoped bool
	err := t.QueryRowContext(ctx, `SELECT m.rowid,m.id,m.mode,m.kind,m.body,m.object_ref,(`+actorCancellationMessageScope+`) FROM messages m WHERE m.rowid>? AND m.rowid<=? ORDER BY m.rowid LIMIT 1`, c.actor, c.actor, c.actor, c.follow, c.follow, c.cursor, c.maxMessage).Scan(&row, &id, &mode, &kind, &body, &object, &scoped)
	if errors.Is(err, sql.ErrNoRows) {
		c.phase = "deliveries"
		c.cursor = 0
		c.memberCursor = ""
		return nil
	}
	if err != nil {
		return err
	}
	if !scoped || mode != "reference" || kind != "Announce" {
		if scoped && mode == "original" {
			if _, err = t.ExecContext(ctx, "UPDATE messages SET body=x'' WHERE id=? AND kind IN ('Create','Update','Announce')", id); err != nil {
				return err
			}
		}
		c.cursor = row
		return nil
	}
	// Candidate tuples were frozen at acceptance; historical evidence grants
	// audience, and the worker independently checks current exact membership.
	rows, err := t.QueryContext(ctx, `SELECT d.recipient,r.follow_id,r.inbox FROM deliveries d INDEXED BY deliveries_message_recipient
 CROSS JOIN actor_cancellation_members r ON r.task_id=? AND r.actor=d.recipient
 WHERE d.message_id=? AND d.recipient>? GROUP BY d.recipient ORDER BY d.recipient LIMIT ?`, c.id, id, c.memberCursor, limit)
	if err != nil {
		return err
	}
	var ms []Member
	for rows.Next() {
		var m Member
		if err = rows.Scan(&m.Actor, &m.FollowID, &m.Inbox); err != nil {
			rows.Close()
			return err
		}
		ms = append(ms, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	undo := s.base + "/activities/" + Hash("undo", id)
	for _, m := range ms {
		{
			b, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": undo, "type": "Undo", "actor": s.base + "/actor", "object": json.RawMessage(body), "to": []string{"https://www.w3.org/ns/activitystreams#Public"}})
			if e != nil {
				return e
			}
			if _, err = t.ExecContext(ctx, "INSERT OR IGNORE INTO messages(id,kind,body,object_ref,created) VALUES(?,'Undo',?,?,?)", undo, b, object, now()); err != nil {
				return err
			}
			if err = insertFrozenActorDelivery(ctx, t, undo, m); err != nil {
				return err
			}
		}
		c.memberCursor = m.Actor
	}
	if len(ms) < limit {
		c.cursor = row
		c.memberCursor = ""
	}
	return nil
}

func insertFrozenActorDelivery(ctx context.Context, t *sql.Tx, id string, m Member) error {
	_, err := t.ExecContext(ctx, `INSERT OR IGNORE INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT ?,?,?,?,?,?,? WHERE EXISTS(SELECT 1 FROM members WHERE actor=? AND follow_id=? AND inbox=? AND state='approved')`, Hash(id, m.Actor, m.FollowID), id, m.Actor, m.FollowID, m.Inbox, now(), now(), m.Actor, m.FollowID, m.Inbox)
	return err
}

func (s *Store) advanceActorRows(ctx context.Context, t *sql.Tx, c *actorCancellation, limit int) error {
	if c.phase == "members" {
		if _, err := t.ExecContext(ctx, `UPDATE actor_notification_results SET result='not_targeted',finalized=unixepoch(),observed=unixepoch()
 WHERE notification=? AND audience=0 AND result='unexpanded' AND recipient IN (SELECT actor FROM actor_cancellation_members WHERE task_id=? ORDER BY actor LIMIT ?)`, c.notification, c.id, limit); err != nil {
			return err
		}
		result, err := t.ExecContext(ctx, "DELETE FROM actor_cancellation_members WHERE task_id=? AND actor IN (SELECT actor FROM actor_cancellation_members WHERE task_id=? ORDER BY actor LIMIT ?)", c.id, c.id, limit)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n < int64(limit) {
			c.phase = "done"
		}
		return nil
	}
	table, next := "", ""
	var maximum int64
	switch c.phase {
	case "deliveries":
		table, next, maximum = "deliveries", "sources", c.maxDelivery
	case "sources":
		table, next, maximum = "activity_sources", "objects", c.maxSource
	case "objects":
		table, next, maximum = "objects", "tentative", c.maxObject
	case "tentative":
		table, next, maximum = "tentative_objects", "done", c.maxTentative
	case "lifecycle":
		table, next, maximum = "lifecycle_recipients", "activity", c.maxLifecycle
	case "activity":
		table, next, maximum = "activity_recipients", "done", c.maxActivity
	default:
		return fmt.Errorf("invalid actor cancellation phase")
	}
	rows, err := t.QueryContext(ctx, "SELECT rowid FROM "+table+" WHERE rowid>? AND rowid<=? ORDER BY rowid LIMIT ?", c.cursor, maximum, limit)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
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
	for _, row := range ids {
		switch c.phase {
		case "deliveries":
			_, err = t.ExecContext(ctx, `UPDATE deliveries SET state='cancelled',updated=unixepoch(),last_error='actor deleted' WHERE rowid=? AND state IN ('pending','queued') AND EXISTS(SELECT 1 FROM messages m WHERE m.id=deliveries.message_id AND m.rowid<=? AND ((`+actorCancellationMessageScope+`) OR recipient=? AND recipient_follow=? AND ?<>''))`, row, c.maxMessage, c.actor, c.actor, c.actor, c.follow, c.follow, c.actor, c.follow, c.follow)
		case "sources":
			_, err = t.ExecContext(ctx, `UPDATE activity_sources SET state='cancelled' WHERE rowid=? AND kind IN ('Create','Update','Announce') AND (actor=? OR (source_actor=? AND source_follow=? AND ?<>'') OR EXISTS(SELECT 1 FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE o.id=activity_sources.object_ref AND v.author=? AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id)))`, row, c.actor, c.actor, c.follow, c.follow, c.actor)
		case "objects":
			_, err = t.ExecContext(ctx, `UPDATE objects SET state='withdrawn',updated=unixepoch() WHERE rowid=? AND author=? AND EXISTS(SELECT 1 FROM verified_objects v WHERE v.object_ref=objects.id AND v.author=objects.author) AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=objects.id)`, row, c.actor)
		case "tentative":
			_, err = t.ExecContext(ctx, "DELETE FROM tentative_objects WHERE rowid=? AND author=?", row, c.actor)
		case "lifecycle", "activity":
			err = expandActorAudienceRow(ctx, t, c, row)
		}
		if err != nil {
			return err
		}
		c.cursor = row
	}
	if len(ids) < limit {
		if next == "done" {
			next = "members"
		}
		c.phase = next
		c.cursor = 0
	}
	return nil
}

func expandActorAudienceRow(ctx context.Context, t *sql.Tx, c *actorCancellation, row int64) error {
	var recipient string
	var err error
	if c.phase == "lifecycle" {
		err = t.QueryRowContext(ctx, `SELECT r.recipient FROM lifecycle_recipients r JOIN objects o ON o.id=r.object_ref JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE r.rowid=? AND v.author=? AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id)`, row, c.actor).Scan(&recipient)
	} else {
		err = t.QueryRowContext(ctx, `SELECT r.recipient FROM activity_recipients r JOIN activity_sources a ON a.id=r.activity_id WHERE r.rowid=? AND a.actor=? AND a.kind IN ('Create','Update','Announce') AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=a.object_ref)`, row, c.actor).Scan(&recipient)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, "INSERT OR IGNORE INTO actor_deletion_recipients VALUES(?,?)", c.actor, recipient); err != nil {
		return err
	}
	var m Member
	err = t.QueryRowContext(ctx, "SELECT actor,follow_id,inbox FROM actor_cancellation_members WHERE task_id=? AND actor=?", c.id, recipient).Scan(&m.Actor, &m.FollowID, &m.Inbox)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Never extend retention or downgrade an expired original into a reference.
	// Classify each frozen recipient/follow/inbox tuple only once, including
	// recipients shared by lifecycle and activity histories.
	result, err := t.ExecContext(ctx, `UPDATE actor_cancellation_members SET notification_checked=1 WHERE task_id=? AND actor=? AND notification_checked=0`, c.id, recipient)
	if err != nil {
		return err
	}
	checked, err := result.RowsAffected()
	if err != nil || checked == 0 {
		return err
	}
	var eligible bool
	if err = t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM members WHERE actor=? AND follow_id=? AND inbox=? AND state='approved')`, m.Actor, m.FollowID, m.Inbox).Scan(&eligible); err != nil {
		return err
	}
	if !eligible {
		return recordActorNotificationResult(ctx, t, c.notification, c.actor, m, "ineligible")
	}
	var live bool
	if err = t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM messages WHERE id=? AND mode='original' AND original_expires>unixepoch() AND length(body)>0)", c.notification).Scan(&live); err != nil {
		return err
	}
	if !live {
		if err = recordActorNotificationResult(ctx, t, c.notification, c.actor, m, "expired"); err != nil {
			return err
		}
		_, err = t.ExecContext(ctx, `UPDATE actor_cancellations SET expired_recipients=expired_recipients+1 WHERE id=? AND NOT EXISTS(SELECT 1 FROM deliveries WHERE message_id=? AND recipient=? AND recipient_follow=? AND inbox=?)`, c.id, c.notification, m.Actor, m.FollowID, m.Inbox)
		return err
	}
	return insertFrozenActorDelivery(ctx, t, c.notification, m)
}

// ActorCancellationProgress is exposed only through authenticated administration.
// Completion describes local expansion/cleanup, never remote deletion effects.
type ActorCancellationProgress struct {
	Actor, FollowID                                    string
	Notification, Completed                            bool
	Retrying                                           bool
	Created                                            time.Time
	Cancelled                                          int64
	ExpiredRecipients, ExpandedRecipients              int64
	Pending, Queued, Sent, Dead, NotificationCancelled int64
}

func (s *Store) ActorCancellations(ctx context.Context) ([]ActorCancellationProgress, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT actor,follow_id,notification_message<>'',completed<>0,created,cancelled,failures>0,expired_recipients,expanded_recipients,notification_pending,notification_queued,notification_sent,notification_dead,notification_cancelled FROM actor_cancellations ORDER BY created DESC,id LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActorCancellationProgress
	for rows.Next() {
		var p ActorCancellationProgress
		var at int64
		if err = rows.Scan(&p.Actor, &p.FollowID, &p.Notification, &p.Completed, &at, &p.Cancelled, &p.Retrying, &p.ExpiredRecipients, &p.ExpandedRecipients, &p.Pending, &p.Queued, &p.Sent, &p.Dead, &p.NotificationCancelled); err != nil {
			return nil, err
		}
		p.Created = time.Unix(at, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}
