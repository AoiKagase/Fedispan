package store

import (
	"context"
	"database/sql"
)

// condition is a static internal SQL predicate, never remote input. Cancellation
// remains atomic with enrollment change, without one SQL round-trip per source.
func (s *Store) cancelSourceSetTx(ctx context.Context, t *sql.Tx, condition string, args ...any) error {
	selected := "SELECT id FROM activity_sources WHERE " + condition
	if err := s.referenceUndosTx(ctx, t, "source_activity IN ("+selected+")", args...); err != nil {
		return err
	}
	for _, q := range []string{
		"UPDATE deliveries SET state='cancelled',updated=unixepoch(),last_error='activity withdrawn' WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE source_activity IN (" + selected + "))",
		"UPDATE messages SET body=x'' WHERE mode='original' AND kind IN ('Create','Announce','Update') AND source_activity IN (" + selected + ")",
		"UPDATE activity_sources SET state='cancelled' WHERE " + condition,
	} {
		if _, err := t.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}
