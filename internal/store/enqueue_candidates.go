package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"example.com/fedispan/internal/jobqueue"
)

type enqueuePosition struct {
	Follow string
	Row    int64
}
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
const windowCandidatesSQL = `SELECT d.id,d.generation,d.recipient_follow,d.rowid,d.updated,m.kind,coalesce(r.next_at,0),coalesce(r.error_class,'')
 FROM deliveries d INDEXED BY deliveries_pending_recipient JOIN messages m ON m.id=d.message_id
 LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation
 WHERE d.state IN ('pending','queued') AND d.state='pending' AND d.recipient=? AND (d.recipient_follow,d.rowid)>(?,?)
 ORDER BY d.recipient,d.recipient_follow,d.rowid LIMIT ?`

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
	if s.enqueuePositions == nil {
		s.enqueuePositions = map[string]enqueuePosition{}
	}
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
		rows, err := t.QueryContext(ctx, `SELECT e.host,e.control,e.delivery_id,e.generation,e.token,d.state,d.updated,coalesce(r.next_at,0)
 FROM enqueue_reservations e JOIN deliveries d ON d.id=e.delivery_id AND d.generation=e.generation
 LEFT JOIN enqueue_retries r ON r.delivery_id=d.id AND r.generation=d.generation WHERE e.state='held'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var w enqueueWindow
			var c EnqueueCandidate
			var state string
			var updated, next int64
			if err := rows.Scan(&w.Host, &w.Control, &c.Job.DeliveryID, &c.Job.Generation, &c.Token, &state, &updated, &next); err != nil {
				rows.Close()
				return err
			}
			used[w]++
			if len(out) < limit && state == "pending" && updated <= before && next <= before {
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
			if used[enqueueWindow{d.host, false}] >= 4 && used[enqueueWindow{d.host, true}] >= 2 {
				continue
			}
			pos := s.enqueuePositions[d.actor]
			// Keep the usual small, available-window path short. When a class
			// is full, a larger bounded search still finds the other class.
			pageLimit := 16
			if used[enqueueWindow{d.host, false}] >= 4 || used[enqueueWindow{d.host, true}] >= 2 {
				pageLimit = 128
			}
			page, err := t.QueryContext(ctx, windowCandidatesSQL, d.actor, pos.Follow, pos.Row, pageLimit)
			if err != nil {
				return err
			}
			type candidate struct {
				job           jobqueue.Job
				pos           enqueuePosition
				kind, class   string
				updated, next int64
			}
			var candidates []candidate
			for page.Next() {
				var c candidate
				if err := page.Scan(&c.job.DeliveryID, &c.job.Generation, &c.pos.Follow, &c.pos.Row, &c.updated, &c.kind, &c.next, &c.class); err != nil {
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
				pos = c.pos
				if c.updated > before || c.next > before || selected[c.job] {
					continue
				}
				control := c.kind == "Delete" || c.kind == "Undo" || c.kind == "Accept" || c.kind == "Reject"
				w := enqueueWindow{d.host, control}
				bound := 4
				if control {
					bound = 2
				}
				if used[w] >= bound {
					continue
				}
				var token int64
				if err := t.QueryRowContext(ctx, `INSERT INTO enqueue_reservations(delivery_id,generation,token,host,control,state,reserved,touched)
 VALUES(?,?,1,?,?,'held',?,?) ON CONFLICT(delivery_id,generation) DO UPDATE SET token=token+1,host=excluded.host,control=excluded.control,state='held',reserved=excluded.reserved,touched=excluded.touched,wait_kind='' RETURNING token`, c.job.DeliveryID, c.job.Generation, d.host, control, now(), now()).Scan(&token); err != nil {
					return err
				}
				used[w]++
				selected[c.job] = true
				out = append(out, EnqueueCandidate{Job: c.job, Token: token, Uncertain: c.class != "" && c.class != "window_full", control: control, turn: turns[w]})
				turns[w]++
				if len(out) == limit {
					break
				}
			}
			if len(candidates) < pageLimit && len(out) < limit {
				delete(s.enqueuePositions, d.actor)
			} else {
				s.enqueuePositions[d.actor] = pos
			}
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
