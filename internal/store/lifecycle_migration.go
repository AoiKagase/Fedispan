package store

import (
	"context"
	"database/sql"
)

func migrateLifecycleOwnership(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	_, err = t.ExecContext(ctx, `ALTER TABLE objects ADD COLUMN create_seen INTEGER NOT NULL DEFAULT 0 CHECK(create_seen IN (0,1));
 ALTER TABLE activity_sources ADD COLUMN source_actor TEXT NOT NULL DEFAULT '';
 ALTER TABLE activity_sources ADD COLUMN source_follow TEXT NOT NULL DEFAULT '';
 UPDATE activity_sources SET source_actor=coalesce((SELECT source_actor FROM messages m WHERE m.source_activity=activity_sources.id LIMIT 1),''),source_follow=coalesce((SELECT source_follow FROM messages m WHERE m.source_activity=activity_sources.id LIMIT 1),'');
 UPDATE objects SET create_seen=1 WHERE EXISTS(SELECT 1 FROM activity_sources a JOIN messages m ON m.source_activity=a.id WHERE a.object_ref=objects.id AND a.kind='Create' AND a.actor=objects.author) OR EXISTS(SELECT 1 FROM messages m WHERE m.object_id=objects.id AND m.source_activity='');
 UPDATE objects SET source_actor='',source_follow='' WHERE create_seen=0 AND EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=objects.id AND a.kind='Announce');
 CREATE TABLE communication_blocks(actor TEXT PRIMARY KEY REFERENCES members(actor));
 INSERT INTO communication_blocks SELECT actor FROM members WHERE state='suspended';
 ALTER TABLE messages ADD COLUMN sequence INTEGER NOT NULL DEFAULT 0;
 UPDATE messages SET sequence=rowid;
 CREATE TRIGGER message_sequence AFTER INSERT ON messages BEGIN UPDATE messages SET sequence=(SELECT coalesce(max(sequence),0)+1 FROM messages) WHERE id=NEW.id; END;
 CREATE INDEX messages_object_sequence ON messages(object_ref,sequence);
 CREATE INDEX messages_sequence ON messages(sequence);
 CREATE INDEX activity_sources_member ON activity_sources(source_actor,source_follow);
 PRAGMA user_version=9;`)
	if err != nil {
		return err
	}
	return t.Commit()
}
