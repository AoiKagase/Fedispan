package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

type EnqueueCandidate struct {
	Job       jobqueue.Job
	Token     int64
	Uncertain bool
	control   bool
	turn      int
}
type enqueueWindow struct {
	Host    string
	Control bool
}

// The mixed-state partial index supplies recipient/Follow/rowid order. Bound
// returned pending candidates before backoff/class checks. SQLite may traverse
// preceding queued keys internally; they must not consume the candidate page.
const windowCandidatesSQL = `SELECT d.id,d.generation,coalesce(r.error_class,'')
 FROM deliveries d INDEXED BY deliveries_pending_recipient JOIN messages m ON m.id=d.message_id
 LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE d.state IN ('pending','queued') AND d.state='pending' AND d.recipient=?
 AND m.kind NOT IN ` + controlKindsSQL + ` AND d.updated<=? AND coalesce(r.next_at,0)<=?
 AND NOT EXISTS(SELECT 1 FROM enqueue_reservations e WHERE e.delivery_id=d.id AND e.generation=d.generation AND e.state='held')
 ORDER BY d.recipient,d.recipient_follow,d.rowid LIMIT ?`

// Rank eligible controls per destination before applying the batch LIMIT. Full
// windows and held identities are excluded before ranking, so a single backlog
// cannot hide other destinations. Only existing indexes and ephemeral SQL are used.
const controlCandidatesSQL = `WITH ranked AS (
 SELECT d.id,d.generation,r.host,d.recipient,d.updated,coalesce(retry.error_class,'') AS class,
  row_number() OVER(PARTITION BY r.host ORDER BY d.updated,d.rowid) AS turn,
  2-coalesce(slots.value,0) AS free
 FROM messages m INDEXED BY messages_enqueue_kind
 CROSS JOIN deliveries d INDEXED BY deliveries_message ON d.message_id=m.id
 JOIN members r ON r.actor=d.recipient
 LEFT JOIN json_each(?) slots ON slots.key=r.host
 LEFT JOIN enqueue_retries retry ON retry.delivery_id=d.id AND retry.generation=d.generation
 WHERE m.kind IN ` + controlKindsSQL + ` AND d.state='pending' AND ` + reverseCandidateSQL + `
 AND d.updated<=? AND coalesce(retry.next_at,0)<=? AND coalesce(slots.value,0)<2
 AND NOT EXISTS(SELECT 1 FROM enqueue_reservations e WHERE e.delivery_id=d.id AND e.generation=d.generation AND e.state='held')
 ) SELECT id,generation,host,recipient,class FROM ranked WHERE turn<=free
 ORDER BY turn,CASE WHEN recipient>? THEN 0 ELSE 1 END,recipient LIMIT ?`

// PrepareEnqueue performs the cycle's single held scan and the final reservation
// checks under one SQLite writer transaction. The process-local cursors grant no
// delivery authority. The destination seek includes departed/unapproved members
// with pending/queued work, preserving frozen Follow tuples and Rejects without
// enumerating membership history that has no remaining work.
func (s *Store) PrepareEnqueue(ctx context.Context, before int64, limit int) ([]EnqueueCandidate, error) {
	if !s.windows.Load() {
		jobs, err := s.Batch(ctx, "pending", before, limit)
		if err != nil {
			return nil, err
		}
		out := make([]EnqueueCandidate, 0, len(jobs))
		for _, j := range jobs {
			unknown, err := s.EnqueueUncertain(ctx, j)
			if err != nil {
				return nil, err
			}
			out = append(out, EnqueueCandidate{Job: j, Uncertain: unknown})
		}
		return out, nil
	}
	s.enqueueMu.Lock()
	defer s.enqueueMu.Unlock()
	var out []EnqueueCandidate
	err := s.tx(OutboxContext(ctx), func(t *sql.Tx) error {
		var pending bool
		if err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM deliveries WHERE state='pending')").Scan(&pending); err != nil {
			return err
		}
		if !pending {
			return nil
		}
		used := map[enqueueWindow]int{}
		turns := map[enqueueWindow]int{}
		selected := map[jobqueue.Job]bool{}
		active := s.attemptIDs()
		rows, err := t.QueryContext(ctx, `SELECT e.host,e.control,e.delivery_id,e.generation,e.token,d.state,d.updated,coalesce(r.next_at,0),`+reverseCandidateSQL+`
 FROM enqueue_reservations e JOIN deliveries d ON d.id=e.delivery_id AND d.generation=e.generation
 JOIN messages m ON m.id=d.message_id
 LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation WHERE e.state='held'`, active)
		if err != nil {
			return err
		}
		for rows.Next() {
			var w enqueueWindow
			var c EnqueueCandidate
			var state string
			var updated, next int64
			var ready bool
			if err := rows.Scan(&w.Host, &w.Control, &c.Job.DeliveryID, &c.Job.Generation, &c.Token, &state, &updated, &next, &ready); err != nil {
				rows.Close()
				return err
			}
			used[w]++
			if ready && len(out) < limit && state == "pending" && updated <= before && next <= before {
				c.Uncertain = true
				c.control = w.Control
				c.turn = turns[w]
				turns[w]++
				out = append(out, c)
				selected[c.Job] = true
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		type candidate struct {
			job                jobqueue.Job
			host, actor, class string
			control            bool
		}
		reserve := func(c candidate) error {
			w := enqueueWindow{c.host, c.control}
			bound := 4
			if c.control {
				bound = 2
			}
			if len(out) >= limit || selected[c.job] || used[w] >= bound {
				return nil
			}
			var token int64
			if err := t.QueryRowContext(ctx, "INSERT INTO enqueue_reservations(delivery_id,generation,token,host,control,state,reserved,touched) VALUES(?,?,1,?,?,'held',?,?) ON CONFLICT(delivery_id,generation) DO UPDATE SET token=token+1,host=excluded.host,control=excluded.control,state='held',reserved=excluded.reserved,touched=excluded.touched,wait_kind='' RETURNING token", c.job.DeliveryID, c.job.Generation, c.host, c.control, now(), now()).Scan(&token); err != nil {
				return err
			}
			used[w]++
			selected[c.job] = true
			out = append(out, EnqueueCandidate{Job: c.job, Token: token, Uncertain: c.class != "" && c.class != "window_full", control: c.control, turn: turns[w]})
			turns[w]++
			return nil
		}
		// Preserve held reservations and control priority, but leave the final
		// fresh slot for normal work when both classes can make progress.
		var fallback *candidate
		// Wall-clock monotonic time bounds expensive control-history scans even
		// when request commits wake the producer repeatedly within one second.
		if len(out) < limit && time.Since(s.enqueueControlChecked) >= time.Second {
			s.enqueueControlChecked = time.Now()
			slots := map[string]int{}
			for w, n := range used {
				if w.Control {
					slots[w.Host] = n
				}
			}
			encoded, err := json.Marshal(slots)
			if err != nil {
				return err
			}
			page, err := t.QueryContext(ctx, controlCandidatesSQL, string(encoded), active, before, before, s.enqueueControlAfter, limit-len(out))
			if err != nil {
				return err
			}
			var candidates []candidate
			for page.Next() {
				c := candidate{control: true}
				if err := page.Scan(&c.job.DeliveryID, &c.job.Generation, &c.host, &c.actor, &c.class); err != nil {
					page.Close()
					return err
				}
				candidates = append(candidates, c)
			}
			err = page.Err()
			page.Close()
			if err != nil {
				return err
			}
			if free := limit - len(out); free >= 2 && len(candidates) == free {
				fallback = &candidates[free-1]
				candidates = candidates[:free-1]
			}
			for _, c := range candidates {
				if err := reserve(c); err != nil {
					return err
				}
				s.enqueueControlAfter = c.actor
			}
		}
		type destination struct{ actor, host string }
		visited := map[string]bool{}
		wrapped := false
		for n := 0; n < 128 && len(out) < limit; n++ {
			var d destination
			err := t.QueryRowContext(ctx, windowDestinationSQL, s.enqueueAfter).Scan(&d.actor, &d.host)
			if errors.Is(err, sql.ErrNoRows) {
				if wrapped {
					break
				}
				wrapped = true
				s.enqueueAfter = ""
				n--
				continue
			}
			if err != nil {
				return err
			}
			if visited[d.actor] {
				break
			}
			visited[d.actor] = true
			s.enqueueAfter = d.actor
			free := min(4-used[enqueueWindow{d.host, false}], limit-len(out))
			if free <= 0 {
				continue
			}
			page, err := t.QueryContext(ctx, windowCandidatesSQL, d.actor, before, before, free)
			if err != nil {
				return err
			}
			var candidates []candidate
			for page.Next() {
				c := candidate{host: d.host, actor: d.actor}
				if err := page.Scan(&c.job.DeliveryID, &c.job.Generation, &c.class); err != nil {
					page.Close()
					return err
				}
				candidates = append(candidates, c)
			}
			err = page.Err()
			page.Close()
			if err != nil {
				return err
			}
			for _, c := range candidates {
				if err := reserve(c); err != nil {
					return err
				}
			}
		}
		if fallback != nil && len(out) < limit {
			if err := reserve(*fallback); err != nil {
				return err
			}
			s.enqueueControlAfter = fallback.actor
		}
		return nil
	})
	// Interleave each class by destination turn. This only orders the bounded
	// ready batch; it does not create another queue or manage worker waiting.
	sort.Slice(out, func(i, j int) bool {
		if out[i].control != out[j].control {
			return out[i].control
		}
		if out[i].turn != out[j].turn {
			return out[i].turn < out[j].turn
		}
		return out[i].Job.DeliveryID < out[j].Job.DeliveryID
	})
	return out, err
}
