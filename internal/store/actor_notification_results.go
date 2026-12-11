package store

import (
	"context"
	"database/sql"
)

// Results are safety evidence, independent of disposable delivery/message rows.
// No raw Activity, signature or transport error text belongs in this ledger.
func migrateActorNotificationResults(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS actor_notification_results(
 notification TEXT NOT NULL,actor TEXT NOT NULL,recipient TEXT NOT NULL,follow_id TEXT NOT NULL,inbox TEXT NOT NULL,
 delivery_id TEXT NOT NULL DEFAULT '',generation INTEGER NOT NULL DEFAULT 0,
 result TEXT NOT NULL CHECK(result IN ('unexpanded','unknown','not_targeted','pending','queued','sent','dead','cancelled','expired','ineligible')),
 audience INTEGER NOT NULL DEFAULT 1 CHECK(audience IN (0,1)),
 observed INTEGER NOT NULL,finalized INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(notification,recipient,follow_id,inbox));
 CREATE INDEX IF NOT EXISTS actor_notification_delivery ON actor_notification_results(delivery_id) WHERE delivery_id<>'';
 CREATE INDEX IF NOT EXISTS messages_original_expiry ON messages(original_expires,id) WHERE mode='original' AND length(body)>0;
 CREATE INDEX IF NOT EXISTS messages_original_due ON messages(original_expires,id) WHERE mode='original';
 CREATE TABLE IF NOT EXISTS original_cleanup_due(message_id TEXT PRIMARY KEY,expires INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS original_cleanup_expiry ON original_cleanup_due(expires,message_id);
 INSERT OR IGNORE INTO original_cleanup_due SELECT m.id,m.original_expires FROM messages m WHERE m.mode='original' AND EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=m.id AND d.state IN ('pending','queued'));
 CREATE TRIGGER IF NOT EXISTS original_cleanup_insert AFTER INSERT ON deliveries WHEN NEW.state IN ('pending','queued') BEGIN
 INSERT OR IGNORE INTO original_cleanup_due SELECT id,original_expires FROM messages WHERE id=NEW.message_id AND mode='original';
 END;
 CREATE TRIGGER IF NOT EXISTS original_cleanup_state AFTER UPDATE OF state ON deliveries BEGIN
 INSERT OR IGNORE INTO original_cleanup_due SELECT id,original_expires FROM messages WHERE id=NEW.message_id AND mode='original' AND NEW.state IN ('pending','queued');
 DELETE FROM original_cleanup_due WHERE message_id=NEW.message_id AND NOT EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=NEW.message_id AND d.state IN ('pending','queued'));
 END;
 CREATE TRIGGER IF NOT EXISTS original_cleanup_expiry_change AFTER UPDATE OF original_expires ON messages BEGIN
 UPDATE original_cleanup_due SET expires=NEW.original_expires WHERE message_id=NEW.id;
 END;
 INSERT OR IGNORE INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,delivery_id,generation,result,observed,finalized)
 SELECT m.id,x.actor,d.recipient,d.recipient_follow,d.inbox,d.id,d.generation,d.state,d.updated,
 CASE WHEN d.state IN ('sent','dead','cancelled') THEN d.updated ELSE 0 END
 FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN activity_sources a ON a.id=m.source_activity
 JOIN actor_deletions x ON x.actor=a.actor WHERE m.kind='Delete' AND m.mode='original' AND m.object_ref=x.actor AND a.kind='Delete' AND a.object_ref=x.actor;
 INSERT OR IGNORE INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,result,audience,observed,finalized)
 SELECT c.notification_message,c.actor,f.actor,f.follow_id,f.inbox,CASE WHEN f.notification_checked=0 THEN 'unexpanded' ELSE 'unknown' END,CASE WHEN f.notification_checked=0 THEN 0 ELSE 1 END,unixepoch(),0
 FROM actor_cancellation_members f JOIN actor_cancellations c ON c.id=f.task_id WHERE c.notification_message<>'';
 CREATE TRIGGER IF NOT EXISTS actor_notification_result_insert AFTER INSERT ON deliveries BEGIN
 INSERT INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,delivery_id,generation,result,observed,finalized)
 SELECT m.id,x.actor,NEW.recipient,NEW.recipient_follow,NEW.inbox,NEW.id,NEW.generation,NEW.state,NEW.updated,
 CASE WHEN NEW.state IN ('sent','dead','cancelled') THEN NEW.updated ELSE 0 END
 FROM messages m JOIN activity_sources a ON a.id=m.source_activity JOIN actor_deletions x ON x.actor=a.actor
 WHERE m.id=NEW.message_id AND m.kind='Delete' AND m.mode='original' AND m.object_ref=x.actor AND a.kind='Delete' AND a.object_ref=x.actor
 ON CONFLICT(notification,recipient,follow_id,inbox) DO UPDATE SET delivery_id=excluded.delivery_id,generation=excluded.generation,result=excluded.result,audience=1,observed=excluded.observed,finalized=excluded.finalized WHERE actor_notification_results.delivery_id='';
 END;
 CREATE TRIGGER IF NOT EXISTS actor_notification_result_state AFTER UPDATE OF state,generation ON deliveries
 WHEN OLD.state<>NEW.state OR OLD.generation<>NEW.generation BEGIN
 UPDATE actor_notification_results SET generation=NEW.generation,result=NEW.state,observed=NEW.updated,
 finalized=CASE WHEN NEW.state IN ('sent','dead','cancelled') THEN NEW.updated ELSE 0 END
 WHERE delivery_id=NEW.id AND notification=NEW.message_id AND recipient=NEW.recipient AND follow_id=NEW.recipient_follow AND inbox=NEW.inbox AND generation=OLD.generation;
 END;
 PRAGMA user_version=17;`)
	if err != nil {
		return err
	}
	return t.Commit()
}

func recordActorNotificationResult(ctx context.Context, t *sql.Tx, notification, actor string, m Member, result string) error {
	_, err := t.ExecContext(ctx, `INSERT INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,result,observed,finalized) VALUES(?,?,?,?,?,?,unixepoch(),unixepoch())
 ON CONFLICT(notification,recipient,follow_id,inbox) DO UPDATE SET result=excluded.result,audience=1,observed=excluded.observed,finalized=excluded.finalized WHERE actor_notification_results.delivery_id=''`, notification, actor, m.Actor, m.FollowID, m.Inbox, result)
	return err
}
