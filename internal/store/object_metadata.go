package store

import (
	"context"
	"database/sql"
)

func (s *Store) CanonicalAuthor(ctx context.Context, id string) (string, error) {
	var author string
	err := s.db.QueryRowContext(ctx, "SELECT author FROM verified_objects WHERE object_ref=?", id).Scan(&author)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return author, err
}

func verifyObjectMetadata(ctx context.Context, t *sql.Tx, c IncomingActivity) error {
	if !c.CanonicalVerified || !c.Public {
		return nil
	}
	if _, err := t.ExecContext(ctx, "INSERT INTO verified_objects VALUES(?,?) ON CONFLICT(object_ref) DO NOTHING", c.Object, c.Author); err != nil {
		return err
	}
	if c.AtomURI == "" {
		return nil
	}
	if _, err := t.ExecContext(ctx, "INSERT INTO verified_aliases VALUES(?,?,?) ON CONFLICT(alias) DO NOTHING", c.AtomURI, c.Object, c.Author); err != nil {
		return err
	}
	_, err := t.ExecContext(ctx, "UPDATE objects SET atom_uri=? WHERE id=?", c.AtomURI, c.Object)
	return err
}
