package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type PublicMember struct {
	Host         string `json:"host"`
	Name         string `json:"name"`
	Software     string `json:"software"`
	Version      string `json:"version"`
	Registration string `json:"registration"`
	Icon         string `json:"icon"`
}

// An explicit empty policy denies all hosts. Omission is for store-only callers.
func publicHostPolicy(allowed []map[string]bool) any {
	if len(allowed) == 0 {
		return nil
	}
	hosts := []string{}
	for h, ok := range allowed[0] {
		if ok {
			hosts = append(hosts, h)
		}
	}
	b, _ := json.Marshal(hosts)
	return string(b)
}

func (s *Store) PublicMembers(ctx context.Context, allowed ...map[string]bool) ([]PublicMember, error) {
	policy := publicHostPolicy(allowed)
	rows, err := s.db.QueryContext(ctx, `SELECT m.host,coalesce(n.name,''),coalesce(n.software,''),coalesce(n.version,''),coalesce(n.registration,'unknown'),coalesce(n.icon_hash,'') FROM members m JOIN public_listing p ON p.actor=m.actor AND p.follow_id=m.follow_id LEFT JOIN server_metadata n ON n.actor=m.actor AND n.follow_id=m.follow_id WHERE m.state='approved' AND m.mode<>'mutual_account' AND p.consented=1 AND ((? AND m.mode='one_way') OR ? IS NULL OR m.host IN (SELECT value FROM json_each(?))) ORDER BY m.host`, s.manualApproval, policy, policy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := []PublicMember{}
	for rows.Next() {
		var m PublicMember
		if err := rows.Scan(&m.Host, &m.Name, &m.Software, &m.Version, &m.Registration, &m.Icon); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

// An administrator must obtain consent before setting this flag. Follow alone
// never implies consent. A new Follow generation requires renewed consent.
func (s *Store) SetPublicListing(ctx context.Context, actor string, consented bool) error {
	r, err := s.db.ExecContext(ctx, `INSERT INTO public_listing(actor,follow_id,consented) SELECT actor,follow_id,? FROM members WHERE actor=? AND state='approved' AND mode<>'mutual_account' ON CONFLICT(actor) DO UPDATE SET follow_id=excluded.follow_id,consented=excluded.consented`, consented, actor)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n != 1 {
		return ErrForbidden
	}
	return err
}

type DeliveryHour struct {
	Hour           int64   `json:"hour"`
	Sent           int     `json:"sent"`
	Failed         int     `json:"failed"`
	AverageSeconds float64 `json:"average_seconds"`
	Accepted       int     `json:"accepted"`
	Pending        *int    `json:"pending"`
	Queued         *int    `json:"queued"`
}

func (s *Store) DeliveryHistory(ctx context.Context, at time.Time) ([]DeliveryHour, error) {
	start := at.UTC().Truncate(time.Hour).Add(-23 * time.Hour).Unix()
	result := make([]DeliveryHour, 24)
	for i := range result {
		result[i].Hour = start + int64(i)*3600
	}
	rows, err := s.db.QueryContext(ctx, `SELECT (finished/3600)*3600,sum(state='sent'),sum(state='dead'),coalesce(avg(CASE WHEN state='sent' THEN seconds END),0) FROM delivery_events WHERE finished>=? AND finished<=? GROUP BY 1`, start, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h DeliveryHour
		if err := rows.Scan(&h.Hour, &h.Sent, &h.Failed, &h.AverageSeconds); err != nil {
			return nil, err
		}
		i := (h.Hour - start) / 3600
		if i >= 0 && i < 24 {
			result[i] = h
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, "SELECT (created/3600)*3600,count(*) FROM receipts WHERE created>=? AND created<=? GROUP BY 1", start, at.Unix())
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var hour int64
		var count int
		if err := rows.Scan(&hour, &count); err != nil {
			rows.Close()
			return nil, err
		}
		i := (hour - start) / 3600
		if i >= 0 && i < 24 {
			result[i].Accepted = count
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT q.observed,q.pending,q.queued FROM queue_samples q WHERE q.observed IN (SELECT max(observed) FROM queue_samples WHERE observed>=? AND observed<=? GROUP BY observed/3600)`, start, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var observed int64
		var pending, queued int
		if err := rows.Scan(&observed, &pending, &queued); err != nil {
			return nil, err
		}
		i := (observed - start) / 3600
		if i >= 0 && i < 24 {
			result[i].Pending = &pending
			result[i].Queued = &queued
		}
	}
	return result, rows.Err()
}

func (s *Store) SampleQueue(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO queue_samples(observed,pending,queued) SELECT ?,coalesce(sum(state='pending'),0),coalesce(sum(state='queued'),0) FROM deliveries WHERE true ON CONFLICT(observed) DO UPDATE SET pending=excluded.pending,queued=excluded.queued`, at.Unix()/60*60)
	return err
}
func (s *Store) OldestOutstanding(ctx context.Context) (int64, error) {
	var age int64
	err := s.db.QueryRowContext(ctx, "SELECT coalesce(max(?-created),0) FROM deliveries WHERE state IN ('pending','queued') AND NOT EXISTS(SELECT 1 FROM reverse_follows x WHERE x.undo_delivery_id=deliveries.id AND x.phase<>'closing')", now()).Scan(&age)
	return max(age, 0), err
}
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Cleanup is deliberately bounded and preserves object tombstones. Messages
// and receipt IDs for active objects remain available for cancellation.
func (s *Store) Cleanup(ctx context.Context, at time.Time, terminalDays, receiptDays, limit int) error {
	if terminalDays < 7 || receiptDays < terminalDays || limit < 1 || limit > 1000 {
		return fmt.Errorf("invalid retention limits")
	}
	if err := s.expireMutual(ctx, at.Unix()); err != nil {
		return err
	}
	if err := s.CleanupOriginals(ctx, at); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM enqueue_reservations WHERE (delivery_id,generation) IN (
 SELECT r.delivery_id,r.generation FROM enqueue_reservations r LEFT JOIN deliveries d ON d.id=r.delivery_id
 WHERE r.state='released' AND r.touched<? AND (d.id IS NULL OR d.generation<>r.generation OR d.state IN ('sent','dead','cancelled')) LIMIT ?)`, at.Add(-time.Duration(terminalDays)*24*time.Hour).Unix(), limit); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM enqueue_retries WHERE delivery_id IN (
 SELECT r.delivery_id FROM enqueue_retries r LEFT JOIN deliveries d ON d.id=r.delivery_id
 WHERE d.id IS NULL OR d.generation<>r.generation OR d.state IN ('sent','dead','cancelled') LIMIT ?)`, limit); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM tentative_objects WHERE (object_ref,author) IN (SELECT object_ref,author FROM tentative_objects WHERE created<? ORDER BY created LIMIT ?)", at.Add(-7*24*time.Hour).Unix(), limit); err != nil {
		return err
	}
	for _, query := range []struct {
		sql    string
		before int64
	}{
		{"DELETE FROM delivery_events WHERE (delivery_id,generation) IN (SELECT delivery_id,generation FROM delivery_events WHERE finished<? ORDER BY finished LIMIT ?)", at.Add(-time.Duration(terminalDays) * 24 * time.Hour).Unix()},
		{"DELETE FROM queue_samples WHERE observed IN (SELECT observed FROM queue_samples WHERE observed<? ORDER BY observed LIMIT ?)", at.Add(-48 * time.Hour).Unix()},
	} {
		if _, err := s.db.ExecContext(ctx, query.sql, query.before, limit); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM icons WHERE hash IN (SELECT hash FROM icons i WHERE NOT EXISTS(SELECT 1 FROM server_metadata n WHERE n.icon_hash=i.hash) LIMIT ?)", limit); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM deliveries WHERE id IN (SELECT d.id FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE NOT EXISTS(SELECT 1 FROM reverse_follows x WHERE x.follow_id=d.recipient_follow AND x.phase<>'closed' AND d.id IN (x.follow_delivery_id,x.undo_delivery_id)) AND NOT (m.kind='Accept' AND EXISTS(SELECT 1 FROM members r WHERE r.actor=d.recipient AND r.state='approved' AND r.accept_delivery_id=d.id)) AND NOT EXISTS(SELECT 1 FROM membership_cancellations c WHERE c.completed=0) AND NOT EXISTS(SELECT 1 FROM actor_cancellations c WHERE c.completed=0) AND d.state IN ('sent','dead','cancelled') AND d.updated<? AND (m.object_ref='' OR EXISTS(SELECT 1 FROM objects o WHERE o.id=m.object_ref AND o.state='withdrawn') OR (m.kind='Delete' AND EXISTS(SELECT 1 FROM actor_deletions x JOIN activity_sources a ON a.actor=x.actor WHERE x.actor=m.object_ref AND a.id=m.source_activity AND a.kind='Delete' AND a.object_ref=x.actor))) ORDER BY d.updated LIMIT ?)`, at.Add(-time.Duration(terminalDays)*24*time.Hour).Unix(), limit)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM messages WHERE id IN (SELECT id FROM messages m WHERE NOT EXISTS(SELECT 1 FROM membership_cancellations c WHERE c.completed=0) AND NOT EXISTS(SELECT 1 FROM actor_cancellations c WHERE c.completed=0) AND created<? AND NOT EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=m.id) AND (object_ref='' OR EXISTS(SELECT 1 FROM objects o WHERE o.id=m.object_ref AND o.state='withdrawn') OR (m.kind='Delete' AND EXISTS(SELECT 1 FROM actor_deletions x JOIN activity_sources a ON a.actor=x.actor WHERE x.actor=m.object_ref AND a.id=m.source_activity AND a.kind='Delete' AND a.object_ref=x.actor))) LIMIT ?)`, at.Add(-time.Duration(terminalDays)*24*time.Hour).Unix(), limit)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM receipts WHERE id IN (SELECT id FROM receipts WHERE created<? AND NOT EXISTS(SELECT 1 FROM reverse_responses rr WHERE rr.id=receipts.id) ORDER BY created LIMIT ?)", at.Add(-time.Duration(receiptDays)*24*time.Hour).Unix(), limit)
	if err != nil {
		return err
	}
	// Passive checkpoints avoid waiting for readers or forcing a hot-path
	// truncation. Busy readers may leave old WAL pages; this is not secure erase.
	var busy, frames, checkpointed int
	return s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &checkpointed)
}
