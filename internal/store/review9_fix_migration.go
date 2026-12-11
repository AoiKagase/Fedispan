package store

import (
	"context"
	"database/sql"
)

func migrateReview9Fix(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err = t.ExecContext(ctx, `DROP TRIGGER enqueue_reservation_source;
CREATE TRIGGER enqueue_reservation_source AFTER UPDATE OF state ON activity_sources
WHEN NEW.state NOT IN ('active','superseded') AND NEW.kind IN ('Create','Update','Announce') BEGIN
 UPDATE enqueue_reservations SET state='released',touched=unixepoch(),wait_kind='withdrawn'
 WHERE state='held' AND (delivery_id,generation) IN
 (SELECT d.id,d.generation FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.source_activity=NEW.id); END;
PRAGMA user_version=20;`); err != nil {
		return err
	}
	return t.Commit()
}
