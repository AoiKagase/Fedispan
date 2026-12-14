package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
)

type InvitationTarget struct {
	Host                            string `json:"host"`
	State                           string `json:"state"`
	actor, follow                   string
	phase, reverse, undo, undoState string
	generation                      sql.NullInt64
}

// Keep contract identifiers out of ordinary invitation reports.
func (m InvitationTarget) MarshalJSON() ([]byte, error) {
	type target InvitationTarget
	if m.phase != "closing" {
		return json.Marshal(target(m))
	}
	var generation *int64
	if m.generation.Valid {
		generation = &m.generation.Int64
	}
	return json.Marshal(struct {
		target
		Phase       string `json:"phase"`
		Follow      string `json:"follow_id"`
		Reverse     string `json:"reverse_id"`
		Undo        string `json:"undo_delivery_id"`
		StateOfUndo string `json:"undo_state"`
		Generation  *int64 `json:"undo_generation"`
	}{target(m), m.phase, m.follow, m.reverse, m.undo, m.undoState, generation})
}
func (r InvitationReport) hasClosing() bool {
	for _, m := range r.Excluded {
		if m.phase == "closing" {
			return true
		}
	}
	return false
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
	if r.hasClosing() {
		return fmt.Errorf("uninvited reverse Undo unresolved; run check-invitations and restore the original peer settings if safe")
	}
	if len(r.Excluded) > 0 {
		return fmt.Errorf("uninvited memberships: count=%d; stop service, run check-invitations and review configuration before exclude-uninvited <host> ...", len(r.Excluded))
	}
	return nil
}

// Read both sets from one snapshot, including pending work after a config rollback.
func invitationReport(ctx context.Context, t *sql.Tx, allowed map[string]bool) (InvitationReport, error) {
	return invitationReportWithPolicy(ctx, t, allowed, false)
}
func invitationReportWithPolicy(ctx context.Context, t *sql.Tx, allowed map[string]bool, manual bool) (InvitationReport, error) {
	r := InvitationReport{Excluded: []InvitationTarget{}, Result: "ready"}
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE c.completed=0 AND e.reason='allowed_hosts_removed'").Scan(&r.Pending); err != nil {
		return r, err
	}
	rows, err := t.QueryContext(ctx, `SELECT m.mode,m.host,m.state,m.actor,m.follow_id,coalesce(x.phase,''),coalesce(x.id,''),coalesce(x.undo_delivery_id,''),coalesce(d.state,'unknown'),d.generation
 FROM members m LEFT JOIN reverse_follows x ON x.follow_id=m.follow_id
 LEFT JOIN deliveries d ON d.id=x.undo_delivery_id AND x.phase='closing'
 WHERE m.state IN ('approved','pending') OR x.phase='closing' ORDER BY m.host`)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var m InvitationTarget
		var mode string
		if err := rows.Scan(&mode, &m.Host, &m.State, &m.actor, &m.follow, &m.phase, &m.reverse, &m.undo, &m.undoState, &m.generation); err != nil {
			return r, err
		}
		if !allowed[m.Host] && !(manual && mode == "one_way" && m.phase != "closing") {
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

// AuditInvitations requires the offline data lock. Avoid creating an empty
// WAL on a clean shutdown. Never ignore existing WAL or recovery data.
func AuditInvitations(ctx context.Context, path, base, fingerprint string, allowed map[string]bool) (InvitationReport, error) {
	return AuditInvitationsWithPolicy(ctx, path, base, fingerprint, allowed, false)
}
func openInvitationAuditDB(path string) (*sql.DB, error) {
	immutable := true
	for _, suffix := range []string{"-wal", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			immutable = false
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("invitation check unavailable")
		}
	}
	return openReadOnlyDB(path, immutable)
}
func AuditInvitationsWithPolicy(ctx context.Context, path, base, fingerprint string, allowed map[string]bool, manual bool) (InvitationReport, error) {
	var empty InvitationReport
	unavailable := fmt.Errorf("invitation check unavailable")
	db, err := openInvitationAuditDB(path)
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
	report, err := invitationReportWithPolicy(ctx, t, allowed, manual)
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
