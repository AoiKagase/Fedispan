package store

import (
	"context"
	"database/sql"
)

func migrateReview5(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS object_quarantine(object_ref TEXT PRIMARY KEY,reason TEXT NOT NULL);
 INSERT OR IGNORE INTO object_quarantine SELECT o.id,'legacy_unverified' FROM objects o
 WHERE NOT EXISTS(SELECT 1 FROM verified_objects v WHERE v.object_ref=o.id AND v.author=o.author);
 CREATE TABLE IF NOT EXISTS actor_deletions(actor TEXT PRIMARY KEY,activity_id TEXT NOT NULL,created INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS actor_deletion_recipients(actor TEXT NOT NULL,recipient TEXT NOT NULL,PRIMARY KEY(actor,recipient));
 CREATE INDEX IF NOT EXISTS activity_sources_actor_kind ON activity_sources(actor,kind,object_ref);
 CREATE INDEX IF NOT EXISTS objects_author_state ON objects(author,state,id);
 CREATE INDEX IF NOT EXISTS verified_objects_author ON verified_objects(author,object_ref);
 CREATE INDEX IF NOT EXISTS lifecycle_tombstones_actor ON lifecycle_tombstones(actor,target);
 CREATE INDEX IF NOT EXISTS tentative_objects_author ON tentative_objects(author,created);
 ALTER TABLE membership_events RENAME TO membership_events_v12;
 CREATE TABLE membership_events(id INTEGER PRIMARY KEY,actor TEXT NOT NULL,follow_id TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(reason IN ('inbox_gone','remote_unfollow','admin_suspend','remote_block','actor_deleted')),
 created INTEGER NOT NULL,cancelled INTEGER NOT NULL);
 INSERT INTO membership_events SELECT * FROM membership_events_v12;
 DROP TABLE membership_events_v12;
 CREATE INDEX membership_events_actor ON membership_events(actor,id);
 CREATE UNIQUE INDEX membership_events_gone ON membership_events(actor,follow_id) WHERE reason='inbox_gone';
 PRAGMA user_version=13;`)
	if err != nil {
		return err
	}
	return t.Commit()
}
