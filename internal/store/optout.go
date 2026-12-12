package store

import (
	"context"
	"database/sql"

	"example.com/fedispan/internal/federation"
)

func (s *Store) optOutTx(ctx context.Context, t *sql.Tx, actor, id string) error {
	var approved int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE host=? AND state='approved' AND (mode<>'mutual_account' OR actor=?)", federation.Host(actor), actor).Scan(&approved); err != nil {
		return err
	}
	if approved != 1 {
		return ErrForbidden
	}
	if _, err := t.ExecContext(ctx, "INSERT INTO optouts(actor,activity_id) VALUES(?,?) ON CONFLICT(actor) DO UPDATE SET activity_id=excluded.activity_id", actor, id); err != nil {
		return err
	}
	rows, err := t.QueryContext(ctx, "SELECT id FROM objects WHERE author=? AND state='public' ORDER BY id", actor)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.withdrawTx(ctx, t, id); err != nil {
			return err
		}
	}
	// A booster owns its announcement, not the referenced author's object.
	// Preserve object-wide author withdrawal above, and cancel the actor's
	// remaining publication sources independently of the object author.
	rows, err = t.QueryContext(ctx, "SELECT id FROM activity_sources WHERE actor=? AND kind IN ('Create','Announce','Update') AND state='active' ORDER BY id", actor)
	if err != nil {
		return err
	}
	ids = nil
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = t.ExecContext(ctx, "UPDATE activity_sources SET state='cancelled' WHERE id=?", id); err != nil {
			return err
		}
		if err = s.cancelSourceTx(ctx, t, id); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) UndoBlock(ctx context.Context, id, actor, block string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		fresh, err := receipt(ctx, t, id, actor, "Undo")
		if err != nil || !fresh {
			return err
		}
		r, err := t.ExecContext(ctx, "DELETE FROM optouts WHERE actor=? AND activity_id=?", actor, block)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err == nil && n != 1 {
			return ErrConflict
		}
		if err == nil {
			_, err = t.ExecContext(ctx, "UPDATE members SET state='left' WHERE actor=? AND state='suspended'", actor)
		}
		return err
	})
}
