package webui

import (
	"context"
	"errors"
	"time"
)

const ledgerCacheTTL = 5 * time.Second
const ledgerQueryBudget = 500 * time.Millisecond

var errLedgerSampling = errors.New("ledger sampling in progress")

type ledgerSample struct {
	stats     map[string]int
	lifecycle map[string]int64
	oldest    int64
	waiting   int
	observed  time.Time
	attempted time.Time
}

// Overview and metrics share one bounded sample. Failures are cached too:
// repeated scrapes cannot keep retrying a costly query against a busy ledger.
// Samples are diagnostic only; workers always revalidate the SQLite policy.
func (v *server) ledgerSnapshot(ctx context.Context) (ledgerSample, error) {
	if err := ctx.Err(); err != nil {
		return ledgerSample{}, err
	}
	// Do not accumulate unbounded scrape waiters behind a slow SQLite query.
	if !v.ledgerMu.TryLock() {
		if last := v.ledgerLast.Load(); last != nil {
			return *last, errLedgerSampling
		}
		return ledgerSample{}, errLedgerSampling
	}
	defer v.ledgerMu.Unlock()
	if !v.ledgerAt.IsZero() && time.Since(v.ledgerAt) < ledgerCacheTTL {
		result := v.ledger
		result.attempted = v.ledgerAt
		return result, v.ledgerErr
	}
	// One disconnected scrape must not poison the shared sample for all callers.
	query, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerQueryBudget)
	defer cancel()
	var s ledgerSample
	s.stats, v.ledgerErr = v.s.Stats(query)
	if v.ledgerErr == nil {
		s.oldest, v.ledgerErr = v.s.OldestOutstanding(query)
	}
	if v.ledgerErr == nil {
		s.lifecycle, v.ledgerErr = v.s.AggregateLifecycle(query)
	}
	if v.ledgerErr == nil && v.outbound != nil {
		s.waiting, v.ledgerErr = v.proxyWaiting(query, v.outbound.Snapshot())
	}
	v.ledgerAt = time.Now()
	if v.ledgerErr == nil {
		s.observed = v.ledgerAt
		v.ledger = s
	}
	result := v.ledger
	result.attempted = v.ledgerAt
	// The maps are immutable after publication. Busy scrapes never touch the
	// fields owned by ledgerMu, and never wait for the SQLite sampler.
	v.ledgerLast.Store(&result)
	return result, v.ledgerErr
}
