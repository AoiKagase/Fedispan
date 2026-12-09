package store

import (
	"context"

	"example.com/fedispan/internal/jobqueue"
)

// WaitingForPredecessor is reconstructed entirely from SQLite after a restart.
// Only author edits depend on author Create/Update, not on unrelated boosts.
// Terminal, expired, cancelled and superseded predecessors do not hold a queue
// slot indefinitely. The existing object/destination lock covers in-flight HTTP.
func (s *Store) WaitingForPredecessor(ctx context.Context, j jobqueue.Job) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, orderingWaitSQL+" AND current.id=? AND current.generation=?", j.DeliveryID, j.Generation).Scan(&n)
	return n > 0, err
}

const orderingWaitSQL = `SELECT count(*) FROM deliveries current
 JOIN messages m ON m.id=current.message_id JOIN activity_sources a ON a.id=m.source_activity
 WHERE current.state IN ('pending','queued') AND a.kind='Update' AND a.state='active'
 AND EXISTS(SELECT 1 FROM deliveries prior JOIN messages p ON p.id=prior.message_id LEFT JOIN activity_sources pa ON pa.id=p.source_activity JOIN members ps ON ps.actor=p.source_actor AND ps.follow_id=p.source_follow AND ps.state='approved'
 WHERE prior.recipient=current.recipient AND p.object_ref=m.object_ref AND p.sequence<m.sequence
 AND ((pa.kind IN ('Create','Update') AND pa.actor=a.actor AND pa.state='active') OR (p.source_activity='' AND p.object_id=p.object_ref AND p.kind='Announce' AND EXISTS(SELECT 1 FROM objects o WHERE o.id=p.object_id AND o.author<>'' AND o.author=a.actor)))
 AND prior.state IN ('pending','queued') AND prior.created>unixepoch()-604800
 AND (p.mode<>'original' OR (p.original_expires>unixepoch() AND length(p.body)>0)))`
