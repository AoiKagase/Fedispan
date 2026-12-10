package store

import (
	"context"
	"database/sql"
)

func addQuestionColumn(ctx context.Context, t *sql.Tx, table, column, definition string) error {
	rows, err := t.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var id, required, primary int
		var name, kind string
		var def sql.NullString
		if err = rows.Scan(&id, &name, &kind, &required, &def, &primary); err != nil {
			rows.Close()
			return err
		}
		found = found || name == column
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = t.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+definition)
	return err
}

func migrateQuestions(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	for _, c := range []struct{ table, name, definition string }{
		{"objects", "object_type", "object_type TEXT NOT NULL DEFAULT 'Note' CHECK(object_type IN ('Note','Question'))"},
		{"messages", "question_revision", "question_revision INTEGER NOT NULL DEFAULT 0"},
		{"tentative_objects", "object_type", "object_type TEXT NOT NULL DEFAULT 'Note' CHECK(object_type IN ('Note','Question'))"},
		{"tentative_objects", "question_evidence", "question_evidence TEXT NOT NULL DEFAULT ''"},
	} {
		if err = addQuestionColumn(ctx, t, c.table, c.name, c.definition); err != nil {
			return err
		}
	}
	_, err = t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS question_states(object_ref TEXT PRIMARY KEY,author TEXT NOT NULL,source_version INTEGER NOT NULL,shape TEXT NOT NULL,tallies TEXT NOT NULL,voters INTEGER NOT NULL,closed INTEGER NOT NULL,deadline TEXT NOT NULL,revision INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS question_attempts(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,revision INTEGER NOT NULL,author_activity INTEGER NOT NULL,attempted INTEGER NOT NULL,http_success INTEGER NOT NULL,PRIMARY KEY(delivery_id,generation));
 CREATE INDEX IF NOT EXISTS question_attempts_barrier ON question_attempts(object_ref,author,recipient,revision);
 CREATE INDEX IF NOT EXISTS question_attempts_current ON question_attempts(object_ref,author,recipient,recipient_follow,revision);
 CREATE TABLE IF NOT EXISTS activity_digests(activity_id TEXT PRIMARY KEY,digest TEXT NOT NULL);
 PRAGMA user_version=14;`)
	if err != nil {
		return err
	}
	return t.Commit()
}
