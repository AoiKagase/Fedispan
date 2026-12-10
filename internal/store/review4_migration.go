package store

import (
	"context"
	"database/sql"
)

// Membership identity must outlive general receipt retention. Ambiguous legacy
// identifiers are reserved with an empty actor rather than assigned a new owner.
func migrateReview4(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS follow_history(id TEXT PRIMARY KEY,actor TEXT NOT NULL,target TEXT NOT NULL DEFAULT '');
 INSERT OR IGNORE INTO follow_history(id,actor)
 SELECT id,CASE WHEN count(DISTINCT actor)=1 THEN min(actor) ELSE '' END FROM (
 SELECT follow_id AS id,actor FROM members
 UNION SELECT id,actor FROM receipts WHERE kind='Follow'
 UNION SELECT source_follow,source_actor FROM messages
 UNION SELECT recipient_follow,recipient FROM deliveries
 UNION SELECT source_follow,source_actor FROM objects
 UNION SELECT source_follow,source_actor FROM activity_sources
 UNION SELECT recipient_follow,recipient FROM lifecycle_recipients
 UNION SELECT recipient_follow,recipient FROM delivery_versions
 UNION SELECT source_follow,source_actor FROM delivery_events
 UNION SELECT recipient_follow,recipient FROM delivery_events
 UNION SELECT follow_id,actor FROM membership_events
 ) WHERE id<>'' GROUP BY id;
 UPDATE follow_history SET target=coalesce((SELECT target FROM members WHERE follow_id=follow_history.id AND actor=follow_history.actor),'');
 CREATE TABLE IF NOT EXISTS tentative_objects(object_ref TEXT NOT NULL,author TEXT NOT NULL,version INTEGER NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(object_ref,author));
 INSERT OR IGNORE INTO tentative_objects SELECT id,author,version,updated FROM objects o
 WHERE create_seen=0 AND state='public'
 AND EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=o.id AND a.kind='Update' AND a.actor=o.author)
 AND NOT EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=o.id AND a.kind IN ('Create','Announce'))
 AND NOT EXISTS(SELECT 1 FROM messages m WHERE m.object_ref=o.id);
 DELETE FROM objects WHERE id IN (SELECT object_ref FROM tentative_objects) AND create_seen=0 AND state='public'
 AND EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=objects.id AND a.kind='Update' AND a.actor=objects.author)
 AND NOT EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=objects.id AND a.kind IN ('Create','Announce'))
 AND NOT EXISTS(SELECT 1 FROM messages m WHERE m.object_ref=objects.id);
 CREATE TABLE IF NOT EXISTS verified_objects(object_ref TEXT PRIMARY KEY,author TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS verified_aliases(alias TEXT PRIMARY KEY,object_ref TEXT NOT NULL UNIQUE,author TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS legacy_alias_claims(object_ref TEXT PRIMARY KEY,alias TEXT NOT NULL,author TEXT NOT NULL);
 INSERT OR IGNORE INTO legacy_alias_claims SELECT id,atom_uri,author FROM objects WHERE atom_uri<>'';
 DROP INDEX IF EXISTS objects_author_atom;
 CREATE TABLE IF NOT EXISTS enqueue_retries(delivery_id TEXT PRIMARY KEY,generation INTEGER NOT NULL,attempts INTEGER NOT NULL,next_at INTEGER NOT NULL,error_class TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS enqueue_retries_due ON enqueue_retries(next_at,delivery_id);
 CREATE INDEX IF NOT EXISTS messages_enqueue_kind ON messages(kind,id);
 CREATE TABLE IF NOT EXISTS reference_versions(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,version INTEGER NOT NULL,PRIMARY KEY(delivery_id,generation));
 CREATE INDEX IF NOT EXISTS reference_versions_recipient ON reference_versions(object_ref,author,recipient,version);
 INSERT OR IGNORE INTO reference_versions
 SELECT d.id,d.generation,m.object_ref,m.activity_author,d.recipient,m.activity_version
 FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN activity_sources a ON a.id=m.source_activity
 WHERE a.kind='Announce' AND m.activity_version>0 AND m.activity_author<>'' AND d.state<>'cancelled';
 CREATE TABLE IF NOT EXISTS activity_fingerprints(activity_id TEXT PRIMARY KEY,digest TEXT NOT NULL);
 PRAGMA user_version=12;`)
	if err != nil {
		return err
	}
	return t.Commit()
}

const maxTentativeObjects = 10000

func tentativeUpdate(ctx context.Context, t *sql.Tx, c IncomingActivity) error {
	if _, err := t.ExecContext(ctx, "DELETE FROM tentative_objects WHERE created<?", now()-7*86400); err != nil {
		return err
	}
	var count, exists int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects").Scan(&count); err != nil {
		return err
	}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM tentative_objects WHERE object_ref=? AND author=?", c.Object, c.Author).Scan(&exists); err != nil {
		return err
	}
	if count >= maxTentativeObjects && exists == 0 {
		return ErrCapacity
	}
	// No receipt/source/body is retained for an unverified pre-Create Update.
	// Repeated activity IDs cannot amplify persistent metadata for this pair.
	_, err := t.ExecContext(ctx, `INSERT INTO tentative_objects VALUES(?,?,?,?) ON CONFLICT(object_ref,author) DO UPDATE SET version=max(version,excluded.version)`, c.Object, c.Author, c.Version.UnixNano(), now())
	return err
}
