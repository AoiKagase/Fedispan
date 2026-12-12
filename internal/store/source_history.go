package store

import (
	"context"
	"time"
)

type PublicSource struct {
	PublicMember
	Received      []int `json:"received"`
	ReceivedTotal int   `json:"received_total"`
	Errors        int   `json:"errors"`
	Hourly        []int `json:"hourly"`
	Total         int   `json:"total"`
}

func (s *Store) SourceHistory(ctx context.Context, at time.Time, allowed ...map[string]bool) ([]PublicSource, error) {
	members, err := s.PublicMembers(ctx, allowed...)
	if err != nil {
		return nil, err
	}
	result := make([]PublicSource, len(members))
	indices := make(map[string]int, len(members))
	for i, m := range members {
		result[i] = PublicSource{PublicMember: m, Hourly: make([]int, 24), Received: make([]int, 24)}
		indices[m.Host] = i
	}
	start := at.UTC().Truncate(time.Hour).Add(-23 * time.Hour).Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT m.host,(d.finished/3600)*3600,sum(d.state='sent'),sum(d.state='dead')
FROM delivery_events d
JOIN members m ON m.actor=d.recipient
JOIN public_listing p ON p.actor=m.actor AND p.follow_id=m.follow_id
WHERE m.state='approved' AND p.consented=1 AND d.finished>=? AND d.finished<=?
GROUP BY m.host,2 ORDER BY m.host,2`, start, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host string
		var hour int64
		var count, failures int
		if err := rows.Scan(&host, &hour, &count, &failures); err != nil {
			return nil, err
		}
		i, ok := indices[host]
		slot := (hour - start) / 3600
		if ok && slot >= 0 && slot < 24 {
			result[i].Hourly[slot] = count
			result[i].Total += count
			result[i].Errors += failures
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT m.host,(r.created/3600)*3600,count(*) FROM receipts r JOIN members m ON (r.actor LIKE 'https://' || m.host || '/%' OR r.actor LIKE 'https://' || m.host || ':443/%') JOIN public_listing p ON p.actor=m.actor AND p.follow_id=m.follow_id WHERE m.state='approved' AND p.consented=1 AND r.created>=? AND r.created<=? GROUP BY m.host,2`, start, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host string
		var hour int64
		var count int
		if err := rows.Scan(&host, &hour, &count); err != nil {
			return nil, err
		}
		i, ok := indices[host]
		slot := (hour - start) / 3600
		if ok && slot >= 0 && slot < 24 {
			result[i].Received[slot] = count
			result[i].ReceivedTotal += count
		}
	}
	return result, rows.Err()
}
