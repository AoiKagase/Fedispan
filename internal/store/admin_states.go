package store

import "context"

type MemberRestriction struct{ Administrator, Remote bool }

func (s *Store) MemberRestrictions(ctx context.Context) (map[string]MemberRestriction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.actor,EXISTS(SELECT 1 FROM communication_blocks b WHERE b.actor=m.actor),EXISTS(SELECT 1 FROM optouts o WHERE o.actor=m.actor) FROM members m`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]MemberRestriction{}
	for rows.Next() {
		var actor string
		var state MemberRestriction
		if err := rows.Scan(&actor, &state.Administrator, &state.Remote); err != nil {
			return nil, err
		}
		states[actor] = state
	}
	return states, rows.Err()
}
