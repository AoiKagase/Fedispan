package store

import (
	"context"
	"encoding/json"
)

// CountEligibleOutstanding derives a current waiting gauge from the ledger. It
// stores neither proxy configuration nor a second queue. Call only while the
// shared proxy breaker is holding delivery work.
func (s *Store) CountEligibleOutstanding(ctx context.Context, allowed []string) (int, error) {
	if s.manualApproval {
		rows, err := s.db.QueryContext(ctx, "SELECT host FROM members WHERE mode='one_way'")
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		for rows.Next() {
			var host string
			if err := rows.Scan(&host); err != nil {
				return 0, err
			}
			allowed = append(allowed, host)
		}
		if err := rows.Err(); err != nil {
			return 0, err
		}
	}
	encoded, err := json.Marshal(allowed)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.db.QueryRowContext(ctx, eligibleOutstandingSQL, string(encoded), string(encoded)).Scan(&n)
	return n, err
}

const eligibleOutstandingSQL = `WITH candidates(actor,author) AS (
 SELECT ` + partyColumnsSQL + ` FROM deliveries
 JOIN messages m ON m.id=deliveries.message_id
 LEFT JOIN activity_sources a ON a.id=m.source_activity
 LEFT JOIN objects o ON o.id=m.object_ref
 JOIN members recipient_member ON recipient_member.actor=deliveries.recipient
 LEFT JOIN members source_member ON source_member.actor=m.source_actor
 WHERE deliveries.state IN ('pending','queued') AND deliveries.created>=unixepoch()-604800
 AND recipient_member.host IN (SELECT value FROM json_each(?))
 AND (m.source_actor='' OR source_member.host IN (SELECT value FROM json_each(?)))
 AND ` + deliveryPolicySQL + `
 ), blocked(origin) AS (
 SELECT 'https://'||b.host FROM members b JOIN communication_blocks c ON c.actor=b.actor
 UNION SELECT 'https://'||b.host||':443' FROM members b JOIN communication_blocks c ON c.actor=b.actor
 ) SELECT count(*) FROM candidates WHERE NOT EXISTS (
 SELECT 1 FROM blocked WHERE actor=origin OR author=origin
 OR substr(actor,1,length(origin)+1) IN (origin||'/',origin||'?')
 OR substr(author,1,length(origin)+1) IN (origin||'/',origin||'?')
 )`
