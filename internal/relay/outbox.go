package relay

import (
	"context"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
	"fmt"
	"log/slog"
	"time"
)

// Pump makes the transactional outbox available to mkq. Each result is
// acknowledged individually; missing/ambiguous results remain pending.
func Pump(ctx context.Context, s *store.Store, p jobqueue.Producer, limit int) error {
	return pumpAt(ctx, s, p, limit, time.Now())
}
func pumpAt(ctx context.Context, s *store.Store, p jobqueue.Producer, limit int, at time.Time) error {
	jobs, e := s.Batch(ctx, "pending", at.Unix(), limit)
	if e != nil || len(jobs) == 0 {
		return e
	}
	var first error
	if inspector, ok := p.(jobqueue.Inspector); ok {
		ready := make([]jobqueue.Job, 0, len(jobs))
		for _, j := range jobs {
			uncertain, err := s.EnqueueUncertain(ctx, j)
			if err != nil {
				return err
			}
			if !uncertain {
				ready = append(ready, j)
				continue
			}
			status, err := inspector.Inspect(ctx, j)
			if err != nil && !errors.Is(err, jobqueue.ErrStoredIdentity) {
				if first == nil {
					first = err
				}
				if err = s.DeferEnqueue(ctx, j, err); err != nil {
					return err
				}
				continue
			}
			if err == nil && status == jobqueue.Missing {
				ready = append(ready, j)
				continue
			}
			next, reason := "queued", ""
			if err != nil || status == jobqueue.Completed || status == jobqueue.Failed {
				next, reason = "dead", "queue reconciliation requires operator review"
			}
			if errors.Is(err, jobqueue.ErrStoredIdentity) {
				reason = "stored queue identity mismatch; inspect and repair before retry"
			}
			if err = s.Transition(ctx, j, "pending", next, reason); err != nil {
				return err
			}
		}
		jobs = ready
	}
	if len(jobs) == 0 {
		return first
	}
	deferAll := func(cause error) error {
		for _, j := range jobs {
			if err := s.DeferEnqueue(ctx, j, cause); err != nil {
				return err
			}
		}
		return cause
	}
	// Preserve SQLite's identities even if a producer reuses or mutates its
	// input buffer. Validate the entire response before acknowledging any row.
	results := p.EnqueueBatch(ctx, append([]jobqueue.Job(nil), jobs...))
	if len(results) != len(jobs) {
		return deferAll(fmt.Errorf("producer result length mismatch"))
	}
	for i, r := range results {
		if r.Job != jobs[i] {
			return deferAll(fmt.Errorf("producer result identity mismatch"))
		}
	}
	for _, r := range results {
		if r.Err != nil {
			if e = s.DeferEnqueue(ctx, r.Job, r.Err); e != nil {
				return e
			}
			if first == nil {
				first = r.Err
			}
			continue
		}
		if e = s.Transition(ctx, r.Job, "pending", "queued", ""); e != nil && first == nil {
			first = e
		}
	}
	return first
}

// Reconcile detects Redis loss and terminal failures. Touching live jobs
// rotates the bounded scan rather than permanently inspecting the oldest 64.
func Reconcile(ctx context.Context, s *store.Store, p jobqueue.Inspector, limit int) error {
	return reconcileBefore(ctx, s, p, limit, time.Now().Add(-time.Minute).Unix())
}
func reconcileBefore(ctx context.Context, s *store.Store, p jobqueue.Inspector, limit int, before int64) error {
	jobs, e := s.Batch(ctx, "queued", before, limit)
	if e != nil {
		return e
	}
	for _, j := range jobs {
		st, e := p.Inspect(ctx, j)
		if errors.Is(e, jobqueue.ErrStoredIdentity) {
			if e = s.Transition(ctx, j, "queued", "dead", "stored queue identity mismatch; inspect and repair before retry"); e != nil {
				return e
			}
			continue
		}
		if e != nil {
			return e
		}
		next, reason := "queued", ""
		switch st {
		case jobqueue.Missing:
			next = "pending"
		case jobqueue.Failed:
			next, reason = "dead", "mkq job exhausted or stalled"
		case jobqueue.Completed:
			next, reason = "dead", "inconsistent completed job without SQLite terminal state"
		}
		if e = s.Transition(ctx, j, "queued", next, reason); e != nil {
			return e
		}
	}
	return nil
}
func RunOutbox(ctx context.Context, s *store.Store, p jobqueue.Producer, i jobqueue.Inspector, batch int) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	recon := time.NewTicker(5 * time.Second)
	defer recon.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			e := Pump(c, s, p, batch)
			cancel()
			if e != nil && ctx.Err() == nil {
				slog.Warn("outbox enqueue failed")
			}
		case <-recon.C:
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			e := Reconcile(c, s, i, batch)
			cancel()
			if e != nil && ctx.Err() == nil {
				slog.Warn("outbox reconciliation failed")
			}
		}
	}
}
