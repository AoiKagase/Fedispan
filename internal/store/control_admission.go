package store

import (
	"context"
	"database/sql"
	"example.com/fedispan/internal/federation"
)

// Unknown control targets allocate durable anti-replay barriers. Bound new
// claims without preventing retractions of already admitted public history.
func (s *Store) admitControlTarget(ctx context.Context, t *sql.Tx, c IncomingActivity) (bool, error) {
	target, kind := c.Object, "Delete"
	var known int
	if c.Kind == "Undo" {
		target, kind = c.Target, "Undo"
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM activity_sources WHERE id=? AND kind='Announce'", target).Scan(&known); err != nil {
			return false, err
		}
	} else {
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM objects WHERE id=?", target).Scan(&known); err != nil {
			return false, err
		}
	}
	var exists, total, actorCount, hostCount int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM lifecycle_tombstones WHERE target=? AND actor=? AND kind=?", target, c.Actor, kind).Scan(&exists); err != nil {
		return false, err
	}
	if known != 0 {
		if exists == 0 {
			return true, nil
		}
		// Permit one independently verified public original after a local-only
		// retraction, but do not allocate a new source/delivery for each new ID.
		if c.Kind == "Update" || c.Mode != "original" || !c.Public {
			return false, nil
		}
		var forwarded int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM activity_sources a WHERE a.actor=? AND a.kind=? AND ((?='Undo' AND a.target=?) OR (?='Delete' AND a.object_ref=?)) AND a.mode='original' AND a.state='active'`, c.Actor, c.Kind, c.Kind, target, c.Kind, target).Scan(&forwarded); err != nil {
			return false, err
		}
		if forwarded != 0 {
			return false, nil
		}
		if c.Kind == "Delete" && c.AtomURI != "" {
			var alias string
			if err := t.QueryRowContext(ctx, "SELECT coalesce((SELECT alias FROM verified_aliases WHERE object_ref=?),'')", c.Object).Scan(&alias); err != nil {
				return false, err
			}
			if alias != c.AtomURI {
				return false, nil
			}
		}
		return true, nil
	}
	if exists != 0 {
		return false, nil
	}
	if err := s.CheckStorageCapacity(ctx); err != nil {
		return false, err
	}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM lifecycle_tombstones").Scan(&total); err != nil {
		return false, err
	}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM lifecycle_tombstones WHERE actor=?", c.Actor).Scan(&actorCount); err != nil {
		return false, err
	}
	origin := "https://" + federation.Host(c.Actor)
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM lifecycle_tombstones WHERE substr(actor,1,length(?))=? AND substr(actor,length(?)+1,1) IN ('','/',':','?')", origin, origin, origin).Scan(&hostCount); err != nil {
		return false, err
	}
	if total >= 100000 || actorCount >= 1000 || hostCount >= 10000 {
		return false, ErrCapacity
	}
	return true, nil
}
