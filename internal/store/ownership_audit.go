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
	Schema        int   `json:"schema"`
	Verified      int64 `json:"verified"`
	Unverified    int64 `json:"unverified"`
	Mismatched    int64 `json:"mismatched"`
	Quarantined   int64 `json:"quarantined"`
	LegacyAliases int64 `json:"legacy_alias_claims"`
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
	if report.Schema < 2 || report.Schema > SchemaVersion {
		return report, fmt.Errorf("unsupported ownership audit schema")
	}
	var hasVerified, hasQuarantine, hasAliases int
	for name, target := range map[string]*int{"verified_objects": &hasVerified, "object_quarantine": &hasQuarantine, "legacy_alias_claims": &hasAliases} {
		if err = t.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(target); err != nil {
			return report, err
		}
	}
	queries := map[*int64]string{}
	if hasVerified != 0 {
		queries[&report.Verified] = "SELECT count(*) FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author"
		queries[&report.Unverified] = "SELECT count(*) FROM objects o WHERE NOT EXISTS(SELECT 1 FROM verified_objects v WHERE v.object_ref=o.id AND v.author=o.author)"
		queries[&report.Mismatched] = "SELECT count(*) FROM objects o JOIN verified_objects v ON v.object_ref=o.id WHERE v.author<>o.author"
	} else {
		queries[&report.Unverified] = "SELECT count(*) FROM objects"
	}
	if hasQuarantine != 0 {
		queries[&report.Quarantined] = "SELECT count(*) FROM object_quarantine"
	}
	if hasAliases != 0 {
		queries[&report.LegacyAliases] = "SELECT count(*) FROM legacy_alias_claims"
	}
	for target, query := range queries {
		if err = t.QueryRowContext(ctx, query).Scan(target); err != nil {
			return report, err
		}
	}
	return report, t.Commit()
}

func openAuditDB(path string) (*sql.DB, error) {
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
	uri.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	return db, nil
}
