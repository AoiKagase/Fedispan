package store

import (
	"context"
	"database/sql"
	"fmt"
)

func (s *Store) BindIdentityKey(ctx context.Context, fingerprint string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES('actor_key_sha256',?) ON CONFLICT(key) DO NOTHING", fingerprint); err != nil {
			return err
		}
		var saved string
		if err := tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='actor_key_sha256'").Scan(&saved); err != nil {
			return err
		}
		if saved != fingerprint {
			return fmt.Errorf("actor key differs from initialized identity")
		}
		return nil
	})
}
