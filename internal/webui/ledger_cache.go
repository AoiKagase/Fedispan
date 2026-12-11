package webui

import (
	"context"
	"time"
)

const ledgerCacheTTL = 5 * time.Second
const ledgerQueryBudget = 500 * time.Millisecond

type ledgerSample struct {
	stats     map[string]int
	lifecycle map[string]int64
	oldest    int64
	waiting   int
	observed  time.Time
}

// Overview and metrics share one bounded sample. Failures are cached too:
// repeated scrapes cannot keep retrying a costly query against a busy ledger.
// Samples are diagnostic only; workers always revalidate the SQLite policy.
func (v *server) ledgerSnapshot(ctx context.Context) (ledgerSample, error) {
	v.ledgerMu.Lock()
	defer v.ledgerMu.Unlock()
	if err := ctx.Err(); err != nil {
		return ledgerSample{}, err
	}
	if !v.ledgerAt.IsZero() && time.Since(v.ledgerAt) < ledgerCacheTTL {
		return v.ledger, v.ledgerErr
	}
	query, cancel := context.WithTimeout(ctx, ledgerQueryBudget)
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
	}
	v.ledger = s
	return s, v.ledgerErr
}
