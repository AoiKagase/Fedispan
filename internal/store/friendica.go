package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const friendicaFingerprint = "friendica_actor_key_sha256"

// Ingest rechecks membership and historical control rights in its transaction.
func (s *Store) FriendicaSource(ctx context.Context, host, peer, kind string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM members WHERE host=? AND actor=? AND target=? AND mode='one_way' AND (state='approved' OR (? AND state='left')))`, host, peer, s.base+"/friendica/actor", kind == "Update" || kind == "Delete" || kind == "Undo").Scan(&ok)
	return ok, err
}

func friendicaKey(ctx context.Context, db *sql.DB) (string, error) {
	var value string
	err := db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", friendicaFingerprint).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil && len(value) != 64 {
		return "", errors.New("invalid Friendica key registration")
	}
	return value, err
}

func (s *Store) FriendicaKey(ctx context.Context) (string, error) { return friendicaKey(ctx, s.db) }

func SnapshotFriendicaKey(ctx context.Context, path string) (string, error) {
	db, err := openInvitationAuditDB(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	return friendicaKey(ctx, db)
}

func (s *Store) RegisterFriendicaKey(ctx context.Context, fingerprint string) error {
	if len(fingerprint) != 64 {
		return errors.New("invalid Friendica fingerprint")
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO metadata(key,value)
 SELECT ?,? WHERE EXISTS(SELECT 1 FROM metadata WHERE key='actor_key_sha256' AND value<>?)`, friendicaFingerprint, fingerprint, fingerprint)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return errors.New("independent Friendica identity required")
	}
	return nil
}

// FriendicaMember returns the registered representative even after withdrawal.
// The caller must check membership state separately before accepting posts.
func (s *Store) FriendicaMember(ctx context.Context, host string) (string, error) {
	var actor string
	err := s.db.QueryRowContext(ctx, "SELECT actor FROM members WHERE host=? AND target=? AND mode='one_way'", host, s.base+"/friendica/actor").Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return actor, err
}

// Check both active memberships and outstanding traffic from retired generations.
// A configuration edit must never redirect old jobs to another signing identity.
func (s *Store) ValidateFriendica(ctx context.Context, peers map[string]string, enabled bool) error {
	target := s.base + "/friendica/actor"
	rows, err := s.db.QueryContext(ctx, `SELECT host,actor,target,state FROM members
 UNION ALL SELECT DISTINCT m.host,h.actor,h.target,'outstanding' FROM deliveries d
 JOIN follow_history h ON h.id=d.recipient_follow AND h.actor=d.recipient
 JOIN members m ON m.actor=d.recipient
 WHERE d.state IN ('pending','queued') AND h.target=?`, target)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var host, actor, t, state string
		if err = rows.Scan(&host, &actor, &t, &state); err != nil {
			return err
		}
		want, ok := peers[host]
		if enabled && s.manualApproval && !ok && t == target {
			continue
		}
		if !ok && (state == "left" || state == "suspended") {
			continue
		}
		if ok != (t == target) || ok && want != actor {
			return fmt.Errorf("Friendica settings conflict with membership or outstanding delivery")
		}
	}
	return rows.Err()
}

func (s *Store) FriendicaAnnouncement(ctx context.Context, id string, allowed map[string]bool) ([]byte, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM deliveries d JOIN follow_history h ON h.id=d.recipient_follow AND h.actor=d.recipient
 WHERE d.message_id=? AND h.target=? AND d.state IN ('pending','queued','sent'))`, id, s.base+"/friendica/actor").Scan(&exists)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, sql.ErrNoRows
	}
	return s.Announcement(ctx, id, allowed)
}
