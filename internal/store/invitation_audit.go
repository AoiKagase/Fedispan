package store

import (
	"context"
	"database/sql"
	"fmt"
)

type InvitationTarget struct {
	Host          string `json:"host"`
	State         string `json:"state"`
	actor, follow string
}

type InvitationReport struct {
	Schema   int                `json:"schema"`
	Base     string             `json:"base_url"`
	Excluded []InvitationTarget `json:"excluded"`
	Pending  int                `json:"pending_cancellations"`
	Result   string             `json:"result"`
}

func (r InvitationReport) Gate() error {
	if r.Pending > 0 {
		return fmt.Errorf("unfinished invitation cancellations: count=%d; stop service, run check-invitations and exclude-uninvited --resume", r.Pending)
	}
	if len(r.Excluded) > 0 {
		return fmt.Errorf("uninvited memberships: count=%d; stop service, run check-invitations and review configuration before exclude-uninvited <host> ...", len(r.Excluded))
	}
	return nil
}

// Read both sets from one snapshot, including pending work after a config rollback.
func invitationReport(ctx context.Context, t *sql.Tx, allowed map[string]bool) (InvitationReport, error) {
	r := InvitationReport{Excluded: []InvitationTarget{}, Result: "ready"}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE c.completed=0 AND e.reason='allowed_hosts_removed'").Scan(&r.Pending); err != nil {
		return r, err
	}
	rows, err := t.QueryContext(ctx, "SELECT host,state,actor,follow_id FROM members WHERE state IN ('approved','pending') OR EXISTS(SELECT 1 FROM reverse_follows x WHERE x.follow_id=members.follow_id AND x.phase='closing') ORDER BY host")
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var m InvitationTarget
		if err := rows.Scan(&m.Host, &m.State, &m.actor, &m.follow); err != nil {
			return r, err
		}
		if !allowed[m.Host] {
			r.Excluded = append(r.Excluded, m)
		}
	}
	if len(r.Excluded) > 0 {
		r.Result = "review_exclusions"
	}
	if r.Pending > 0 {
		r.Result = "resume_required"
	}
	return r, rows.Err()
}

func AuditInvitations(ctx context.Context, path, base, fingerprint string, allowed map[string]bool) (InvitationReport, error) {
	var empty InvitationReport
	unavailable := fmt.Errorf("invitation check unavailable")
	db, err := openAuditDB(path)
	if err != nil {
		return empty, unavailable
	}
	defer db.Close()
	t, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, unavailable
	}
	defer t.Rollback()
	if err := verifyAuditIdentity(ctx, t, base, fingerprint); err != nil {
		return empty, err
	}
	report, err := invitationReport(ctx, t, allowed)
	if err != nil {
		return empty, unavailable
	}
	report.Schema, report.Base = SchemaVersion, base
	return report, nil
}

func verifyAuditIdentity(ctx context.Context, t *sql.Tx, base, fingerprint string) error {
	var version int
	if err := t.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		return fmt.Errorf("unsupported invitation schema; expected v%d", SchemaVersion)
	}
	var saved, key string
	if err := t.QueryRowContext(ctx, "SELECT (SELECT value FROM metadata WHERE key='base_url'),(SELECT value FROM metadata WHERE key='actor_key_sha256')").Scan(&saved, &key); err != nil || saved != base || key != fingerprint || key == "" {
		return fmt.Errorf("invitation database identity mismatch")
	}
	return nil
}
