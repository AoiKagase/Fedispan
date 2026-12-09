package store

import (
	"context"
	"database/sql"
)

// Unknown legacy versions and HTTP outcomes stay unknown (zero).
func migrateDeliveryVersions(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `ALTER TABLE objects ADD COLUMN create_version INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE objects ADD COLUMN update_version INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE objects ADD COLUMN atom_uri TEXT NOT NULL DEFAULT '';
 CREATE UNIQUE INDEX objects_author_atom ON objects(atom_uri) WHERE atom_uri<>'';
 ALTER TABLE messages ADD COLUMN activity_version INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE messages ADD COLUMN activity_author TEXT NOT NULL DEFAULT '';
 UPDATE messages SET activity_version=coalesce((SELECT version FROM activity_sources a WHERE a.id=messages.source_activity),0),activity_author=coalesce((SELECT author FROM activity_sources a WHERE a.id=messages.source_activity),(SELECT author FROM objects o WHERE o.id=messages.object_id),'');
 UPDATE objects SET create_version=coalesce((SELECT max(a.version) FROM activity_sources a WHERE a.object_ref=objects.id AND a.kind='Create' AND a.actor=objects.author AND EXISTS(SELECT 1 FROM messages m WHERE m.source_activity=a.id)),0),update_version=coalesce((SELECT max(a.version) FROM activity_sources a WHERE a.object_ref=objects.id AND a.kind='Update' AND a.actor=objects.author AND EXISTS(SELECT 1 FROM messages m WHERE m.source_activity=a.id)),0);
 CREATE TABLE delivery_versions(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,version INTEGER NOT NULL,attempted INTEGER NOT NULL,http_success INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(delivery_id,generation));
 CREATE INDEX delivery_versions_recipient ON delivery_versions(object_ref,author,recipient,version);
 INSERT INTO delivery_versions(delivery_id,generation,object_ref,author,recipient,recipient_follow,version,attempted,http_success)
 SELECT d.id,d.generation,m.object_ref,m.activity_author,d.recipient,d.recipient_follow,m.activity_version,CASE WHEN d.state='sent' THEN d.updated ELSE 0 END,d.state='sent'
 FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN activity_sources a ON a.id=m.source_activity
 WHERE a.kind IN ('Create','Update') AND m.activity_version>0 AND d.state<>'cancelled';
 PRAGMA user_version=10;`)
	if err != nil {
		return err
	}
	return t.Commit()
}
