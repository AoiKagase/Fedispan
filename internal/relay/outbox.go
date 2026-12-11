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
	ctx = store.OutboxContext(ctx)
	candidates, e := s.PrepareEnqueue(ctx, at.Unix(), limit)
	if e != nil || len(candidates) == 0 {
		return e
	}
	return pumpPrepared(ctx, s, p, candidates)
}

func pumpPrepared(ctx context.Context, s *store.Store, p jobqueue.Producer, candidates []store.EnqueueCandidate) error {
	ctx = store.OutboxContext(ctx)
	jobs := make([]jobqueue.Job, 0, len(candidates))
	tokens := make(map[jobqueue.Job]int64, len(candidates))
	uncertainJobs := make(map[jobqueue.Job]bool, len(candidates))
	for _, c := range candidates {
		jobs = append(jobs, c.Job)
		tokens[c.Job] = c.Token
		uncertainJobs[c.Job] = c.Uncertain
	}
	var e error
	var first error
	// Each inspection result has a bounded durable finalization. If Redis used
	// the operation deadline, persist that result once, then stop inspecting.
	persist := func(f func(context.Context) error) error {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		return f(c)
	}
	if inspector, ok := p.(jobqueue.Inspector); ok {
		ready := make([]jobqueue.Job, 0, len(jobs))
		for _, j := range jobs {
			if !uncertainJobs[j] {
				ready = append(ready, j)
				continue
			}
			status, err := inspector.Inspect(ctx, j)
			if err != nil && !errors.Is(err, jobqueue.ErrStoredIdentity) {
				if first == nil {
					first = err
				}
				cause := err
				if err = persist(func(c context.Context) error { return s.DeferEnqueue(c, j, cause) }); err != nil {
					return err
				}
				if ctx.Err() != nil {
					return first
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
			if err = persist(func(c context.Context) error { return s.Transition(c, j, "pending", next, reason) }); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		jobs = ready
	}
	if len(jobs) == 0 {
		return first
	}
	var finalCtx context.Context
	deferAll := func(cause error) error {
		for _, j := range jobs {
			if err := s.DeferEnqueue(finalCtx, j, cause); err != nil {
				return err
			}
		}
		return cause
	}
	// Preserve SQLite's identities even if a producer reuses or mutates its
	// input buffer. Validate the entire response before acknowledging any row.
	results := p.EnqueueBatch(ctx, append([]jobqueue.Job(nil), jobs...))
	// A single finalization budget covers the entire batch, not two seconds
	// per item. Shutdown cannot grow with batch size after Redis cancellation.
	var cancel context.CancelFunc
	finalCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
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
			if e = s.DeferEnqueue(finalCtx, r.Job, r.Err); e != nil {
				return e
			}
			if first == nil {
				first = r.Err
			}
			continue
		}
		if e = s.AcknowledgeEnqueue(finalCtx, r.Job, tokens[r.Job]); e != nil && first == nil {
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
	ctx = store.OutboxContext(ctx)
	jobs, e := s.Batch(ctx, "queued", before, limit)
	if e != nil {
		return e
	}
	var first error
	for _, j := range jobs {
		st, e := p.Inspect(ctx, j)
		resultCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		if errors.Is(e, jobqueue.ErrStoredIdentity) {
			e = s.Transition(resultCtx, j, "queued", "dead", "stored queue identity mismatch; inspect and repair before retry")
			cancel()
			if e != nil {
				return e
			}
			continue
		}
		if e != nil {
			if first == nil {
				first = e
			}
			// Rotate an individual failure without inventing Redis status.
			err := s.Transition(resultCtx, j, "queued", "queued", "")
			cancel()
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return first
			}
			continue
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
		e = s.Transition(resultCtx, j, "queued", next, reason)
		cancel()
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return first
}

// Bounded cycles drain backlogs while yielding to reconciliation, maintenance
// and shutdown. A failed remote call ends the cycle immediately.
func outboxCycle(ctx context.Context, s *store.Store, p jobqueue.Producer, i jobqueue.Inspector, batch int, reconcile bool) error {
	start := time.Now()
	if !reconcile {
		candidates, err := s.PrepareEnqueue(store.OutboxContext(ctx), time.Now().Unix(), batch*8)
		if err != nil {
			return err
		}
		for len(candidates) > 0 {
			n := min(batch, len(candidates))
			if err := pumpPrepared(ctx, s, p, candidates[:n]); err != nil {
				return err
			}
			candidates = candidates[n:]
		}
		return nil
	}
	for n := 0; n < 8 && time.Since(start) < 250*time.Millisecond; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, before := "pending", time.Now().Unix()
		if reconcile {
			state, before = "queued", time.Now().Add(-time.Minute).Unix()
		}
		jobs, err := s.Batch(ctx, state, before, batch)
		if err != nil || len(jobs) == 0 {
			return err
		}
		if reconcile {
			err = reconcileBefore(ctx, s, i, batch, before)
		} else {
			err = Pump(ctx, s, p, batch)
		}
		if err != nil {
			return err
		}
		if len(jobs) < batch {
			return nil
		}
	}
	return nil
}
func RunOutbox(ctx context.Context, s *store.Store, p jobqueue.Producer, i jobqueue.Inspector, batch int) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	recon := time.NewTicker(5 * time.Second)
	defer recon.Stop()
	enqueue := func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := outboxCycle(c, s, p, i, batch, false); err != nil && ctx.Err() == nil {
			slog.Warn("outbox enqueue failed")
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			enqueue()
		case <-s.OutboxWake():
			// Coalesce releases and admissions; bookkeeping cannot wake itself.
			timer := time.NewTimer(20 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			select {
			case <-s.OutboxWake():
			default:
			}
			enqueue()
		case <-recon.C:
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			e := outboxCycle(c, s, p, i, batch, true)
			cancel()
			if e != nil && ctx.Err() == nil {
				slog.Warn("outbox reconciliation failed")
			}
		}
	}
}
