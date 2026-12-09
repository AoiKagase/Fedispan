// Package mkqadapter is the only package which imports mkq.
package mkqadapter

import (
	"context"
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

// FUTURE AddBulk integration: replace only this method, mapping per-item
// outcomes back to the input indices. Do not use mkq internals or Lua directly.
func (a *Adapter) EnqueueBatch(ctx context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	start := time.Now()
	defer func() { telemetry.EnqueueDuration.Observe(time.Since(start)) }()
	results := jobqueue.Sequential(ctx, jobs, func(ctx context.Context, j jobqueue.Job) error {
		_, err := a.queue.Add(ctx, j, a.options(j)...)
		if errors.Is(err, mkq.ErrDuplicateJob) {
			return nil
		}
		return err
	})
	for _, r := range results {
		if r.Err != nil {
			telemetry.EnqueueErrors.Add(1)
		}
	}
	return results
}
func (a *Adapter) Inspect(ctx context.Context, j jobqueue.Job) (jobqueue.Status, error) {
	_, s, err := a.queue.Get(ctx, j.ID())
	if errors.Is(err, mkq.ErrJobNotFound) {
		return jobqueue.Missing, nil
	}
	if err != nil {
		return jobqueue.Pending, err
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

func (e *retryAfter) Error() string { return e.cause.Error() }
func (e *retryAfter) Unwrap() error { return e.cause }
func (a *Adapter) Start(concurrency int, h jobqueue.Handler) (*mkq.Worker, error) {
	return mkq.Process(a.queue, func(ctx context.Context, j *mkq.Job[jobqueue.Job]) (any, error) {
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
	}, mkq.WithConcurrency(concurrency), mkq.WithMaxStalledCount(3), mkq.WithRetryDelayOverride(func(bc mkq.BackoffContext) (time.Duration, bool) {
		var ra *retryAfter
		if errors.As(bc.Err, &ra) {
			return min(ra.delay, 8*time.Hour), true
		}
		return 0, false
	}))
}
