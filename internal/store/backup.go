package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot uses SQLite rather than copying the main file without its WAL.
// The caller must hold the data directory lock for the entire backup.
func (s *Store) Snapshot(ctx context.Context, destination string) error {
	f, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, "VACUUM INTO ?", destination); err != nil {
		_ = os.Remove(destination)
		return err
	}
	return CheckSnapshot(ctx, destination, s.base)
}

// CheckSnapshot opens read-only and never migrates or initializes a backup.
func CheckSnapshot(ctx context.Context, path, base string) error {
	db, err := openSnapshot(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity, saved string
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return fmt.Errorf("backup integrity check failed")
	}
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version < 0 || version > SchemaVersion {
		return fmt.Errorf("unsupported backup schema")
	}
	if err = db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='base_url'").Scan(&saved); err != nil || saved != base {
		return fmt.Errorf("backup identity mismatch")
	}
	var tables int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('metadata','members','receipts','messages','deliveries')").Scan(&tables); err != nil || tables != 5 {
		return fmt.Errorf("backup schema is incomplete")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("backup foreign key check failed")
	}
	return rows.Err()
}

func openSnapshot(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}
	return sql.Open("sqlite", u.String())
}
func SnapshotSchema(ctx context.Context, path string) (int, error) {
	db, err := openSnapshot(path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var version int
	err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	return version, err
}
func CheckSnapshotKey(ctx context.Context, path, fingerprint string) error {
	db, err := openSnapshot(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var saved string
	if err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='actor_key_sha256'").Scan(&saved); err != nil || saved != fingerprint {
		return fmt.Errorf("backup actor key cannot be verified against database identity")
	}
	return nil
}
