package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

func (s *Store) CheckInvitations(ctx context.Context, allowed map[string]bool) error {
	t, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	defer t.Rollback()
	r, err := invitationReportWithPolicy(ctx, t, allowed, s.manualApproval)
	if err != nil {
		return fmt.Errorf("invitation check unavailable")
	}
	return r.Gate()
}

// ValidateTargets is used before opening a writable database and inside the transaction.
func (r InvitationReport) ValidateTargets(hosts []string) error {
	if r.Pending != 0 || r.hasClosing() {
		return r.Gate()
	}
	if len(hosts) == 0 || len(hosts) != len(r.Excluded) {
		return fmt.Errorf("specify exactly the hosts reported by check-invitations")
	}
	ordered := slices.Clone(hosts)
	slices.Sort(ordered)
	for i, m := range r.Excluded {
		if m.Host != ordered[i] {
			return fmt.Errorf("target mismatch; run check-invitations")
		}
	}
	return nil
}

// ExcludeUninvited commits the entire reviewed set before bounded cleanup.
func (s *Store) ExcludeUninvited(ctx context.Context, allowed map[string]bool, review InvitationReport, hosts []string) error {
	if err := s.stageInvitationExclusions(ctx, allowed, review, hosts); err != nil {
		return err
	}
	return s.ResumeInvitationExclusions(ctx)
}

func (s *Store) stageInvitationExclusions(ctx context.Context, allowed map[string]bool, review InvitationReport, hosts []string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		current, err := invitationReport(ctx, t, allowed)
		if err != nil {
			return err
		}
		if err := current.ValidateTargets(hosts); err != nil {
			return err
		}
		if review.Pending != 0 || !slices.Equal(current.Excluded, review.Excluded) {
			return ErrConflict
		}
		for _, m := range current.Excluded {
			if err := stageMembershipTx(ctx, t, m.actor, m.follow, "left", "allowed_hosts_removed"); err != nil {
				return err
			}
			if err := closeReverse(ctx, t, m.follow, "allowed_hosts_removed", false); err != nil {
				return err
			}

		}
		return nil
	})
}

// Use the existing bounded runner only for invitation exclusions. Lack of
// progress (including capacity/backoff) is an error, never successful cleanup.
func (s *Store) ResumeInvitationExclusions(ctx context.Context) error {
	for {
		var event, cursor, retry int64
		var phase, recipient string
		err := s.db.QueryRowContext(ctx, `SELECT c.event_id,c.phase,c.cursor,c.recipient_cursor,c.retry_after FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE c.completed=0 AND e.reason='allowed_hosts_removed' ORDER BY c.event_id LIMIT 1`).Scan(&event, &phase, &cursor, &recipient, &retry)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if retry > now() {
			return fmt.Errorf("invitation cleanup is waiting for retry")
		}
		if err := s.advanceMembershipCancellation(ctx, event); err != nil {
			return err
		}
		var nextPhase, nextRecipient string
		var nextCursor, completed int64
		if err := s.db.QueryRowContext(ctx, "SELECT phase,cursor,recipient_cursor,completed FROM membership_cancellations WHERE event_id=?", event).Scan(&nextPhase, &nextCursor, &nextRecipient, &completed); err != nil {
			return err
		}
		if completed == 0 && phase == nextPhase && cursor == nextCursor && recipient == nextRecipient {
			return fmt.Errorf("invitation cleanup made no progress; startup remains blocked")
		}
	}
}

// ReverseAbandonment names exactly one offline operation, never an exclusion set.
type ReverseAbandonment struct {
	Host, Follow, Reverse, Delivery string
	Generation                      int
}

func (r InvitationReport) ForceTarget(a ReverseAbandonment) (InvitationTarget, error) {
	if r.Pending != 0 || a.Generation < 0 || a.Follow == "" || a.Reverse == "" || a.Delivery == "" {
		return InvitationTarget{}, ErrConflict
	}
	for _, m := range r.Excluded {
		if m.Host == a.Host && m.State == "left" && m.phase == "closing" && m.follow == a.Follow && m.reverse == a.Reverse && m.undo == a.Delivery && m.generation.Valid && m.generation.Int64 == int64(a.Generation) && (m.undoState == "pending" || m.undoState == "queued" || m.undoState == "dead") {
			return m, nil
		}
	}
	return InvitationTarget{}, ErrConflict
}

// ForceAbandonReverse is called only under the offline data lock. Never create
// another membership cancellation for the already departed generation.
func (s *Store) ForceAbandonReverse(ctx context.Context, allowed map[string]bool, review InvitationReport, a ReverseAbandonment) error {
	expected, err := review.ForceTarget(a)
	if err != nil || allowed[a.Host] {
		return ErrConflict
	}
	return s.tx(ctx, func(t *sql.Tx) error {
		report, err := invitationReport(ctx, t, allowed)
		if err != nil {
			return err
		}
		m, err := report.ForceTarget(a)
		if err != nil || m != expected {
			return ErrConflict
		}
		r, u := reverseIDs(s.base, m.actor, m.follow)
		if r != a.Reverse || Hash(u, m.actor, m.follow) != a.Delivery {
			return ErrConflict
		}
		var valid bool
		err = t.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM members m JOIN peer_contracts c USING(follow_id)
 JOIN deliveries d ON d.recipient_follow=m.follow_id JOIN messages msg ON msg.id=d.message_id
 WHERE m.follow_id=? AND m.host=? AND m.actor=? AND c.actor=m.actor AND c.host=m.host
 AND c.inbox=m.inbox AND c.mode=m.mode AND c.target=m.target
 AND d.recipient=m.actor AND d.inbox=m.inbox AND d.id=? AND msg.id=? AND msg.kind='ReverseUndo')`,
			m.follow, m.Host, m.actor, m.undo, u).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return ErrConflict
		}
		at := now()
		var cancelled int64
		if m.undoState != "dead" {
			result, err := t.ExecContext(ctx, `UPDATE deliveries SET state='cancelled',updated=?,last_error='membership stopped' WHERE id=? AND generation=? AND state=?`, at, m.undo, a.Generation, m.undoState)
			if err != nil {
				return err
			}
			cancelled, err = result.RowsAffected()
			if err != nil {
				return err
			}
			if cancelled != 1 {
				return ErrConflict
			}
		}
		reason := fmt.Sprintf("admin_force_abandon_unverified_generation_%d_cancelled_%d", a.Generation, cancelled)
		result, err := t.ExecContext(ctx, `UPDATE reverse_follows SET phase='closed',closed_reason=?,updated=? WHERE id=? AND follow_id=? AND undo_delivery_id=? AND phase='closing'`, reason, at, r, m.follow, m.undo)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrConflict
		}
		return nil
	})
}
