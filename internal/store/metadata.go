package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"time"

	"example.com/fedispan/internal/federation"
)

func (s *Store) MetadataCandidates(ctx context.Context, at time.Time, limit int) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.actor,m.host,m.inbox,m.follow_id,m.target,m.state
		FROM members m LEFT JOIN server_metadata n ON n.actor=m.actor AND n.follow_id=m.follow_id
		WHERE m.state='approved' AND m.mode<>'mutual_account'
		AND (n.updated IS NULL OR n.updated<=? OR (n.icon_hash='' AND n.updated<=?))
		ORDER BY coalesce(n.updated,0),m.actor LIMIT ?`, at.Add(-24*time.Hour).Unix(), at.Add(-time.Hour).Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []Member
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}
func (s *Store) SaveMetadata(ctx context.Context, m Member, data federation.ServerMetadata) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var eligible int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=? AND follow_id=? AND state='approved' AND mode<>'mutual_account'", m.Actor, m.FollowID).Scan(&eligible); err != nil {
			return err
		}
		if eligible != 1 {
			return ErrConflict
		}
		hash := ""
		if len(data.Icon) > 0 {
			sum := sha256.Sum256(data.Icon)
			hash = hex.EncodeToString(sum[:])
			if _, err := t.ExecContext(ctx, "INSERT INTO icons(hash,body) VALUES(?,?) ON CONFLICT(hash) DO NOTHING", hash, data.Icon); err != nil {
				return err
			}
		}
		_, err := t.ExecContext(ctx, `INSERT INTO server_metadata(actor,follow_id,name,software,version,registration,icon_hash,updated) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(actor) DO UPDATE SET follow_id=excluded.follow_id,name=excluded.name,software=excluded.software,version=excluded.version,registration=excluded.registration,icon_hash=excluded.icon_hash,updated=excluded.updated`, m.Actor, m.FollowID, data.Name, data.Software, data.Version, data.Registration, hash, now())
		return err
	})
}
func (s *Store) PublicIcon(ctx context.Context, hash string, allowed ...map[string]bool) ([]byte, error) {
	var body []byte
	policy := publicHostPolicy(allowed)
	err := s.db.QueryRowContext(ctx, `SELECT i.body FROM icons i WHERE i.hash=? AND EXISTS(SELECT 1 FROM server_metadata n JOIN members m ON m.actor=n.actor AND m.follow_id=n.follow_id JOIN public_listing p ON p.actor=m.actor AND p.follow_id=m.follow_id WHERE n.icon_hash=i.hash AND m.state='approved' AND m.mode<>'mutual_account' AND p.consented=1 AND ((? AND m.mode='one_way') OR ? IS NULL OR m.host IN (SELECT value FROM json_each(?))))`, hash, s.manualApproval, policy, policy).Scan(&body)
	return body, err
}
