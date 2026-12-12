package store

import "context"

// Only the current Follow's committed Accept can enable new outbound posts.
// Callers must use r as the alias for the recipient member.
const acceptStateSQL = `(SELECT ad.state FROM deliveries ad JOIN messages am ON am.id=ad.message_id
 WHERE ad.id=r.accept_delivery_id AND am.kind='Accept' AND ad.recipient=r.actor
 AND ad.recipient_follow=r.follow_id AND ad.inbox=r.inbox)`

const readyRecipientSQL = "r.state='approved' AND " + acceptStateSQL + `='sent' AND (r.mode='one_way' OR EXISTS(SELECT 1 FROM reverse_follows x JOIN peer_contracts c USING(follow_id) WHERE x.follow_id=r.follow_id AND c.actor=r.actor AND c.inbox=r.inbox AND c.mode=r.mode AND x.phase='accepted'))`

// AcceptStates is for authenticated administration, never authorization.
func (s *Store) AcceptStates(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT r.actor,coalesce("+acceptStateSQL+",'unknown') FROM members r WHERE r.state='approved'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var actor, state string
		if err := rows.Scan(&actor, &state); err != nil {
			return nil, err
		}
		result[actor] = state
	}
	return result, rows.Err()
}
