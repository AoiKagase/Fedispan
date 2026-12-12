package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

type OwnershipAudit struct {
	Schema      int   `json:"schema"`
	Verified    int64 `json:"verified"`
	Unverified  int64 `json:"unverified"`
	Mismatched  int64 `json:"mismatched"`
	Quarantined int64 `json:"quarantined"`
}

// AuditOwnershipFile never opens the migration path, writes the database or
// reports object URIs, body bytes, signatures or key material.
func AuditOwnershipFile(ctx context.Context, path, base string) (OwnershipAudit, error) {
	var report OwnershipAudit
	db, err := openAuditDB(path)
	if err != nil {
		return report, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	t, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return report, err
	}
	defer t.Rollback()
	var saved string
	if err = t.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='base_url'").Scan(&saved); err != nil {
		return report, err
	}
	if saved != base {
		return report, fmt.Errorf("database identity mismatch")
	}
	if err = t.QueryRowContext(ctx, "PRAGMA user_version").Scan(&report.Schema); err != nil {
		return report, err
	}
	if report.Schema != SchemaVersion {
		return report, fmt.Errorf("unsupported ownership audit schema")
	}
	queries := map[*int64]string{}
	queries[&report.Verified] = "SELECT count(*) FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author"
	queries[&report.Unverified] = "SELECT count(*) FROM objects o WHERE NOT EXISTS(SELECT 1 FROM verified_objects v WHERE v.object_ref=o.id AND v.author=o.author)"
	queries[&report.Mismatched] = "SELECT count(*) FROM objects o JOIN verified_objects v ON v.object_ref=o.id WHERE v.author<>o.author"

	queries[&report.Quarantined] = "SELECT count(*) FROM object_quarantine"

	for target, query := range queries {
		if err = t.QueryRowContext(ctx, query).Scan(target); err != nil {
			return report, err
		}
	}
	return report, t.Commit()
}

func openAuditDB(path string) (*sql.DB, error) {
	return openReadOnlyDB(path, false)
}
func openReadOnlyDB(path string, immutable bool) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	normalized := filepath.ToSlash(absolute)
	if !strings.HasPrefix(normalized, "/") {
		normalized = "/" + normalized
	}
	uri := &url.URL{Scheme: "file", Path: normalized}
	q := uri.Query()
	q.Set("mode", "ro")
	if immutable {
		q.Set("immutable", "1")
	}
	uri.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	return db, nil
}
