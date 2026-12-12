// Package mkqadapter is the only package which imports mkq.
package mkqadapter

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/telemetry"
	"fmt"
	"github.com/elythia-network/mkq"
	"github.com/elythia-network/mkq/observability/slogadapter"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"time"
)

type Adapter struct {
	client *mkq.Client
	queue  *mkq.Queue[jobqueue.Job]
}

func Open(ctx context.Context, addr, password, prefix string, concurrency int) (*Adapter, error) {
	c, err := mkq.NewClient(ctx, mkq.Config{Redis: redis.UniversalOptions{Addrs: []string{addr}, Password: password, PoolSize: concurrency + 16}, KeyPrefix: prefix, Logger: slogadapter.New(slog.Default())})
	if err != nil {
		return nil, err
	}
	return &Adapter{c, mkq.Define[jobqueue.Job](c, "deliver")}, nil
}
func (a *Adapter) Close() error { return a.client.Close() }

// Ready checks Redis through the public read-only queue API. It neither
// enqueues a probe nor reads mkq's private keys directly.
func (a *Adapter) Ready(ctx context.Context) error {
	_, err := a.Inspect(ctx, jobqueue.Job{DeliveryID: "readiness", Generation: 0})
	return err
}
func (a *Adapter) options(j jobqueue.Job) []mkq.AddOption {
	return []mkq.AddOption{mkq.WithJobID(j.ID()), mkq.WithAttempts(12), mkq.WithBackoff(mkq.ExponentialBackoffWithJitter(time.Minute, 0.2)), mkq.WithKeepCompletedAge(24 * time.Hour), mkq.WithKeepFailedAge(7 * 24 * time.Hour)}
}

// EnqueueBatch uses mkq's official pipelined API and preserves ordered,
// per-input outcomes. SQLite remains the authority for every delivery.
func (a *Adapter) EnqueueBatch(ctx context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	start := time.Now()
	failed := 0
	defer func() {
		elapsed := time.Since(start)
		telemetry.EnqueueDuration.Observe(elapsed)
		telemetry.EnqueueBatches.Observe(len(jobs), failed, elapsed)
	}()
	results := a.enqueueBulk(ctx, jobs, a.queue.AddBulk)
	for _, r := range results {
		if r.Err != nil {
			failed++
			telemetry.EnqueueErrors.Add(1)
		}
	}
	return results
}
func (a *Adapter) Inspect(ctx context.Context, j jobqueue.Job) (jobqueue.Status, error) {
	stored, s, err := a.queue.Get(ctx, j.ID())
	if errors.Is(err, mkq.ErrJobNotFound) {
		return jobqueue.Missing, nil
	}
	if err != nil {
		if storedDecodeError(err) || errors.Is(err, jobqueue.ErrStoredIdentity) {
			return jobqueue.Pending, jobqueue.ErrStoredIdentity
		}
		return jobqueue.Pending, err
	}
	if !validJob(stored) || stored.Data != j {
		return jobqueue.Pending, jobqueue.ErrStoredIdentity
	}
	if s == nil {
		return jobqueue.Pending, errors.New("mkq returned no job state")
	}
	if !s.FinishedOn.IsZero() {
		if s.FailedReason != "" {
			return jobqueue.Failed, nil
		}
		return jobqueue.Completed, nil
	}
	return jobqueue.Pending, nil
}

type retryAfter struct {
	cause error
	delay time.Duration
}

// Concrete JSON types prove saved payload corruption. Untyped, transport,
// timeout and cancellation errors retain their transient semantics.
func storedDecodeError(err error) bool {
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	return errors.Is(err, mkq.ErrJobDecode) || errors.As(err, &syntax) || errors.As(err, &mismatch)
}

func (e *retryAfter) Error() string { return e.cause.Error() }
func (e *retryAfter) Unwrap() error { return e.cause }
func (a *Adapter) Start(concurrency int, h jobqueue.Handler) (*mkq.Worker, error) {
	return mkq.Process(a.queue, func(ctx context.Context, j *mkq.Job[jobqueue.Job]) (any, error) {
		return runJob(ctx, j, h)
	}, mkq.WithConcurrency(concurrency), mkq.WithMaxStalledCount(3), mkq.WithRetryDelayOverride(func(bc mkq.BackoffContext) (time.Duration, bool) {
		var ra *retryAfter
		if errors.As(bc.Err, &ra) {
			return min(ra.delay, 8*time.Hour), true
		}
		return 0, false
	}))
}

func validJob(j *mkq.Job[jobqueue.Job]) bool {
	return j != nil && j.Data.DeliveryID != "" && j.Data.Generation >= 0 && j.ID == j.Data.ID()
}

func runJob(ctx context.Context, j *mkq.Job[jobqueue.Job], h jobqueue.Handler) (any, error) {
	if !validJob(j) {
		return nil, fmt.Errorf("%w: %w", jobqueue.ErrStoredIdentity, mkq.ErrUnrecoverable)
	}
	o := h(ctx, j.Data)
	if o.Permanent {
		return nil, fmt.Errorf("terminal: %v: %w", o.Err, mkq.ErrUnrecoverable)
	}
	if o.Delay > 0 {
		return nil, mkq.Delay(o.Delay)
	}
	if o.Err != nil && o.RetryAfter > 0 {
		return nil, &retryAfter{o.Err, o.RetryAfter}
	}
	return nil, o.Err
}
