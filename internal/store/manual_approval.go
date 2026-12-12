package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrApplicationLimit = errors.New("membership application limit reached")

// EnableManualApproval is set once at startup, before any workers start.
func (s *Store) EnableManualApproval() { s.manualApproval = true }

func (s *Store) ManualApproval() bool { return s.manualApproval }

// HostPermitted replaces only the static invitation check. A recorded former
// member may still need a Reject or cancellation. Delivery eligibility and
// administrative actions must independently check state and generation.
func (s *Store) HostPermitted(ctx context.Context, invited map[string]bool, host string) (bool, error) {
	if host == "" {
		return false, nil
	}
	if invited[host] || !s.manualApproval {
		return invited[host], nil
	}
	var known bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM members WHERE host=? AND mode='one_way')", host).Scan(&known)
	return known, err
}

// ManualSender allows normal traffic only after approval. A pending or
// former subscriber can withdraw its request or cancel past activities.
func (s *Store) ManualSender(ctx context.Context, host, signer, kind string) (bool, error) {
	if !s.manualApproval {
		return false, nil
	}
	var state, actor string
	err := s.db.QueryRowContext(ctx, "SELECT state,actor FROM members WHERE host=? AND mode='one_way'", host).Scan(&state, &actor)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if state == "approved" {
		return true, nil
	}
	switch kind {
	case "Undo", "Block", "Delete":
		return signer == actor || state == "left", nil
	}
	return false, nil
}
