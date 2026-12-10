package relay

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
	"fmt"
	"log/slog"
	"time"
)

// Pump makes the transactional outbox available to mkq. Each result is
// acknowledged individually; missing/ambiguous results remain pending.
func Pump(ctx context.Context, s *store.Store, p jobqueue.Producer, limit int) error {
	jobs, e := s.Batch(ctx, "pending", time.Now().Unix(), limit)
	if e != nil || len(jobs) == 0 {
		return e
	}
	// Preserve SQLite's identities even if a producer reuses or mutates its
	// input buffer. Validate the entire response before acknowledging any row.
	results := p.EnqueueBatch(ctx, append([]jobqueue.Job(nil), jobs...))
	if len(results) != len(jobs) {
		return fmt.Errorf("producer result length mismatch")
	}
	for i, r := range results {
		if r.Job != jobs[i] {
			return fmt.Errorf("producer result identity mismatch")
		}
	}
	var first error
	for _, r := range results {
		if r.Err != nil {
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
