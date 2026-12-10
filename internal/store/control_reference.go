package store

import (
	"context"
	"database/sql"
	"errors"
)

// ControlReference resolves only locally recorded identities belonging to the
// authenticated actor. It never fetches an arbitrary Undo target URL.
func (s *Store) ControlReference(ctx context.Context, id, actor string) (string, string, error) {
	var target string
	err := s.db.QueryRowContext(ctx, "SELECT target FROM follow_history WHERE id=? AND actor=? AND target<>''", id, actor).Scan(&target)
	if err == nil {
		return "Follow", target, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	var count int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM optouts WHERE actor=? AND activity_id=?", actor, id).Scan(&count); err != nil {
		return "", "", err
	}
	if count == 1 {
		return "Block", s.base + "/actor", nil
	}
	return "", "", nil
}
