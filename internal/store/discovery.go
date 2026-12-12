package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// CheckDiscovery accepts only the catalog and identity produced by init.
// The caller holds the data directory lock until the listener stops.
func CheckDiscovery(ctx context.Context, path, base, fingerprint string) error {
	unavailable := errors.New("discovery requires a fresh initialized database and matching actor key")
	db, err := openAuditDB(path)
	if err != nil {
		return unavailable
	}
	defer db.Close()
	t, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return unavailable
	}
	defer t.Rollback()
	if validateCatalog(ctx, t, true) != nil || verifyAuditIdentity(ctx, t, base, fingerprint) != nil {
		return unavailable
	}
	var n int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM metadata").Scan(&n); err != nil || n != 2 {
		return unavailable
	}
	// Use only table identifiers from the embedded schema.
	for _, part := range strings.Split(strings.ReplaceAll(schema, "\r\n", "\n"), "\n\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(part), "CREATE TABLE ")
		if !ok {
			continue
		}
		name, _, ok := strings.Cut(rest, "(")
		if !ok {
			return unavailable
		}
		if name == "metadata" {
			continue
		}
		var busy bool
		if err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+name+")").Scan(&busy); err != nil || busy {
			return unavailable
		}
	}
	return nil
}
