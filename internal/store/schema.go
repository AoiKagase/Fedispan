package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"
)

const SchemaVersion = 23

//go:embed schema.sql
var schema string

func initialize(ctx context.Context, db *sql.DB, base string) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err = t.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES('base_url',?)", base); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", SchemaVersion)); err != nil {
		return err
	}
	return t.Commit()
}

// Each statement in schema.sql starts with CREATE on its own line.
// Validate the catalog only. No post or delivery history is scanned.
type catalogReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func checkCatalog(ctx context.Context, db *sql.DB) error {
	return validateCatalog(ctx, db, false)
}
func validateCatalog(ctx context.Context, db catalogReader, exact bool) error {
	rows, err := db.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*'")
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := make(map[string]bool)
	for rows.Next() {
		var ddl string
		if err = rows.Scan(&ddl); err != nil {
			return err
		}
		seen[strings.ReplaceAll(ddl, "\r\n", "\n")] = true
	}
	if err = rows.Err(); err != nil {
		return err
	}
	expected := 0
	for _, part := range strings.Split(strings.ReplaceAll(schema, "\r\n", "\n"), "\n\n") {
		ddl := strings.TrimSuffix(strings.TrimSpace(part), ";")
		if ddl == "" {
			continue
		}
		expected++
		if !seen[ddl] {
			return fmt.Errorf("incomplete or incompatible v23 schema")
		}
	}
	if exact && len(seen) != expected {
		return fmt.Errorf("unexpected schema objects")
	}
	return nil
}

func checkCurrentSchema(ctx context.Context, db *sql.DB, base string) error {
	var saved string
	if err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='base_url'").Scan(&saved); err != nil {
		return fmt.Errorf("database identity metadata unavailable")
	}
	if saved != base {
		return fmt.Errorf("base_url differs from initialized identity")
	}
	return checkCatalog(ctx, db)
}
