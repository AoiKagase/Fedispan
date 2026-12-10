package store

// Bound each priority group before combining. The ordinary scan can stop at its
// limit instead of sorting every pending row by a joined message-kind CASE.
const pendingBatchSQL = `WITH controls AS (
 SELECT d.id,d.generation,d.updated FROM messages m INDEXED BY messages_enqueue_kind
 CROSS JOIN deliveries d INDEXED BY deliveries_message ON d.message_id=m.id LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE m.kind IN ('Delete','Undo','Accept','Reject') AND d.state='pending' AND d.updated<=? AND coalesce(r.next_at,0)<=?
 ORDER BY d.updated,d.id LIMIT ?
),ordinary AS (
 SELECT d.id,d.generation,d.updated FROM deliveries d INDEXED BY deliveries_state_updated
 JOIN messages m ON m.id=d.message_id LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE d.state='pending' AND m.kind NOT IN ('Delete','Undo','Accept','Reject') AND d.updated<=? AND coalesce(r.next_at,0)<=?
 ORDER BY d.updated,d.id LIMIT ?
),selected AS (SELECT id,generation,updated,0 AS priority,row_number() OVER (ORDER BY updated,id) AS position FROM controls UNION ALL SELECT id,generation,updated,1 AS priority,0 AS position FROM ordinary)
SELECT id,generation FROM selected ORDER BY CASE WHEN priority=0 AND position<=? THEN 0 WHEN priority=1 THEN 1 ELSE 2 END,updated,id LIMIT ?`
