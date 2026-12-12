package store

import "encoding/json"

const controlKindsSQL = "('Delete','Undo','Accept','Reject','ReverseFollow','ReverseUndo')"

// Exclude sleeping reservations before ranking and LIMIT. The snapshot covers
// every worker generation. BeginAttempt rechecks under the SQLite writer lock.
const reverseCandidateSQL = `(m.kind NOT IN ('ReverseFollow','ReverseUndo')
 OR m.kind='ReverseFollow' AND d.created>unixepoch()-604800 AND EXISTS(SELECT 1 FROM reverse_follows f
 WHERE f.follow_delivery_id=d.id AND f.follow_id=d.recipient_follow
 AND (f.phase='ready' OR f.phase='awaiting' AND f.deadline>unixepoch()))
 OR m.kind='ReverseUndo' AND EXISTS(SELECT 1 FROM reverse_follows f
 WHERE f.undo_delivery_id=d.id AND f.follow_id=d.recipient_follow AND f.phase='closing'
 AND f.follow_delivery_id NOT IN (SELECT value FROM json_each(?))))`

func (s *Store) attemptIDs() string {
	s.attemptMu.Lock()
	ids := make([]string, 0, len(s.activeAttempts))
	for j := range s.activeAttempts {
		ids = append(ids, j.DeliveryID)
	}
	s.attemptMu.Unlock()
	data, _ := json.Marshal(ids) // []string always encodes.
	return string(data)
}

// Seek to the next destination without reading departed membership history or
// walking a full destination's delivery rows. Both order and seek use the
// existing partial index, including historical Follow tuples and Rejects.
const windowDestinationSQL = `SELECT r.actor,r.host FROM deliveries d INDEXED BY deliveries_pending_recipient
 CROSS JOIN members r ON r.actor=d.recipient
 WHERE d.state IN ('pending','queued') AND d.recipient>?
 ORDER BY d.recipient,d.recipient_follow,d.rowid LIMIT 1`

// Bound each priority group before combining. The ordinary scan can stop at its
// limit instead of sorting every pending row by a joined message-kind CASE.
const pendingBatchSQL = `WITH controls AS (
 SELECT d.id,d.generation,d.updated FROM messages m INDEXED BY messages_enqueue_kind
 CROSS JOIN deliveries d INDEXED BY deliveries_message ON d.message_id=m.id LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE m.kind IN ` + controlKindsSQL + ` AND d.state='pending' AND d.updated<=? AND coalesce(r.next_at,0)<=?
 AND ` + reverseCandidateSQL + `
 ORDER BY d.updated,d.id LIMIT ?
),ordinary AS (
 SELECT d.id,d.generation,d.updated FROM deliveries d INDEXED BY deliveries_state_updated
 JOIN messages m ON m.id=d.message_id LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE d.state='pending' AND m.kind NOT IN ` + controlKindsSQL + ` AND d.updated<=? AND coalesce(r.next_at,0)<=?
 ORDER BY d.updated,d.id LIMIT ?
),selected AS (SELECT id,generation,updated,0 AS priority,row_number() OVER (ORDER BY updated,id) AS position FROM controls UNION ALL SELECT id,generation,updated,1 AS priority,0 AS position FROM ordinary)
SELECT id,generation FROM selected ORDER BY CASE WHEN priority=0 AND position<=? THEN 0 WHEN priority=1 THEN 1 ELSE 2 END,updated,id LIMIT ?`
