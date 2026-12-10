package mkqadapter

import (
	"context"
	"errors"

	"example.com/fedispan/internal/jobqueue"
	"github.com/elythia-network/mkq"
)

// enqueueBulk is the public mkq call boundary. It does not inspect Redis keys,
// retry an ambiguous pipeline, or infer success from a batch-level duplicate.
func (a *Adapter) enqueueBulk(ctx context.Context, jobs []jobqueue.Job, add func(context.Context, []mkq.BulkJob[jobqueue.Job]) ([]*mkq.Job[jobqueue.Job], error)) []jobqueue.Result {
	results := make([]jobqueue.Result, len(jobs))
	for i, j := range jobs {
		results[i].Job = j
	}
	failAll := func(err error) []jobqueue.Result {
		for i := range results {
			results[i].Err = err
		}
		return results
	}
	if len(jobs) == 0 {
		return results
	}
	if err := ctx.Err(); err != nil {
		return failAll(err)
	}
	entries := make([]mkq.BulkJob[jobqueue.Job], len(jobs))
	for i, j := range jobs {
		entries[i] = mkq.BulkJob[jobqueue.Job]{Payload: j, Opts: a.options(j)}
	}
	added, err := add(ctx, entries)
	var bulkErr *mkq.BulkAddError
	if err != nil && !errors.As(err, &bulkErr) {
		// Without per-entry evidence, even non-nil Jobs do not confirm a write.
		return failAll(err)
	}
	if len(added) != len(jobs) || err != nil && (bulkErr == nil || len(bulkErr.Errs) != len(jobs)) {
		return failAll(errors.New("mkq bulk result length mismatch"))
	}
	for i, expected := range jobs {
		var itemErr error
		if bulkErr != nil {
			itemErr = bulkErr.Errs[i]
		}
		if itemErr != nil && !errors.Is(itemErr, mkq.ErrDuplicateJob) {
			results[i].Err = itemErr
			continue
		}
		// Success and duplicate acknowledgement both require the expected
		// deterministic ID and payload. Missing/mismatched entries stay unknown.
		if added[i] == nil || added[i].ID != expected.ID() || added[i].Data != expected {
			results[i].Err = errors.New("mkq bulk result identity missing or mismatched")
		}
	}
	return results
}
