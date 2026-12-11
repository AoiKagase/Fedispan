package store

import (
	"context"
	"database/sql"
)

func migrateReview9(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE enqueue_reservations(
 delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,token INTEGER NOT NULL,
 host TEXT NOT NULL,control INTEGER NOT NULL,state TEXT NOT NULL CHECK(state IN ('held','released')),
 reserved INTEGER NOT NULL,touched INTEGER NOT NULL,wait_kind TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(delivery_id,generation));
CREATE TABLE deferred_undos(
 task_kind TEXT NOT NULL,task_id TEXT NOT NULL,message_id TEXT NOT NULL,
 recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,inbox TEXT NOT NULL,created INTEGER NOT NULL,
 PRIMARY KEY(task_kind,task_id,message_id,recipient));
CREATE INDEX deliveries_pending_recipient ON deliveries(recipient,recipient_follow) WHERE state IN ('pending','queued');
CREATE INDEX deliveries_pending_message ON deliveries(message_id) WHERE state IN ('pending','queued');
INSERT INTO enqueue_reservations(delivery_id,generation,token,host,control,state,reserved,touched,wait_kind)
 SELECT d.id,d.generation,1,r.host,m.kind IN ('Delete','Undo','Accept','Reject'),'held',d.created,unixepoch(),'legacy_unknown'
 FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN members r ON r.actor=d.recipient
 WHERE d.state='queued'
 AND NOT EXISTS(SELECT 1 FROM delivery_versions v WHERE v.delivery_id=d.id AND v.generation=d.generation AND v.attempted>0)
 AND NOT EXISTS(SELECT 1 FROM question_attempts q WHERE q.delivery_id=d.id AND q.generation=d.generation AND q.attempted>0);
CREATE TRIGGER enqueue_reservation_delivery AFTER UPDATE OF state,generation ON deliveries
WHEN NEW.state IN ('sent','dead','cancelled') OR OLD.generation<>NEW.generation BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='terminal'
 WHERE delivery_id=OLD.id AND generation=OLD.generation AND state='held'; END;
CREATE TRIGGER enqueue_reservation_member AFTER UPDATE OF state,follow_id,inbox ON members
WHEN OLD.state<>NEW.state OR OLD.follow_id<>NEW.follow_id OR OLD.inbox<>NEW.inbox BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='membership'
 WHERE state='held' AND EXISTS(SELECT 1 FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE d.id=enqueue_reservations.delivery_id AND d.generation=enqueue_reservations.generation AND
 ((d.recipient=OLD.actor AND d.recipient_follow=OLD.follow_id) OR
 (m.source_actor=OLD.actor AND m.source_follow=OLD.follow_id AND m.kind IN ('Create','Update','Announce')))); END;
CREATE TRIGGER enqueue_reservation_source AFTER UPDATE OF state ON activity_sources
WHEN NEW.state NOT IN ('active','superseded') AND NEW.kind IN ('Create','Update','Announce') BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='withdrawn'
 WHERE state='held' AND delivery_id IN (SELECT d.id FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE m.source_activity=NEW.id AND d.generation=enqueue_reservations.generation); END;
CREATE TRIGGER enqueue_reservation_actor AFTER INSERT ON actor_deletions BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='actor_deleted'
 WHERE state='held' AND EXISTS(SELECT 1 FROM deliveries d JOIN messages m ON m.id=d.message_id
 LEFT JOIN activity_sources a ON a.id=m.source_activity
 WHERE d.id=enqueue_reservations.delivery_id AND d.generation=enqueue_reservations.generation
 AND (d.recipient=NEW.actor OR (m.kind IN ('Create','Update','Announce')
 AND (m.activity_author=NEW.actor OR a.actor=NEW.actor OR a.author=NEW.actor)))); END;
PRAGMA user_version=19;`)
	if err != nil {
		return err
	}
	return t.Commit()
}
