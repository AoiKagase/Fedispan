package relay

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

// The producer double is the Redis boundary; all acknowledgements below go
// through the real SQLite store. A malformed later result must not leave an
// earlier result acknowledged, even if the producer mutates its input slice.
type resultProducer func([]jobqueue.Job) []jobqueue.Result

type review4Inspector func(jobqueue.Job) (jobqueue.Status, error)

func (f review4Inspector) Inspect(_ context.Context, j jobqueue.Job) (jobqueue.Status, error) {
	return f(j)
}

func (p resultProducer) EnqueueBatch(_ context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	return p(jobs)
}

func TestReview4FailedHeadDoesNotBlockLaterJobs(t *testing.T) {
	ctx := context.Background()
	s := outboxContractStore(t)
	failed := resultProducer(func(jobs []jobqueue.Job) []jobqueue.Result {
		out := make([]jobqueue.Result, len(jobs))
		for i, j := range jobs {
			out[i] = jobqueue.Result{Job: j, Err: errors.New("reply unknown")}
		}
		return out
	})
	if err := Pump(ctx, s, failed, 3); err == nil {
		t.Fatal("failure lost")
	}
	for _, host := range []string{"d.example", "e.example"} {
		u := "https://" + host
		if err := s.Subscribe(ctx, store.Member{Actor: u + "/actor", Host: host, Inbox: u + "/inbox", FollowID: u + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	good := resultProducer(func(jobs []jobqueue.Job) []jobqueue.Result {
		out := make([]jobqueue.Result, len(jobs))
		for i, j := range jobs {
			out[i].Job = j
		}
		return out
	})
	if err := Pump(ctx, s, good, 3); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats["queued"] != 2 || stats["pending"] != 3 {
		t.Fatal("failed head starved later jobs", stats, err)
	}
}

func TestReview4QuarantineDoesNotBlockReconcile(t *testing.T) {
	ctx := context.Background()
	s := outboxContractStore(t)
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err = s.Transition(ctx, j, "pending", "queued", ""); err != nil {
			t.Fatal(err)
		}
	}
	inspector := review4Inspector(func(j jobqueue.Job) (jobqueue.Status, error) {
		if j == jobs[0] {
			return jobqueue.Pending, jobqueue.ErrStoredIdentity
		}
		return jobqueue.Missing, nil
	})
	if err = reconcileBefore(ctx, s, inspector, 10, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats["dead"] != 1 || stats["pending"] != 2 {
		t.Fatal("corrupt head blocked reconciliation", stats, err)
	}
}

func TestPumpRejectsMalformedBatchBeforeAcknowledging(t *testing.T) {
	for _, shape := range []string{"short", "long", "reordered", "duplicate", "wrong-generation", "mutated-input"} {
		t.Run(shape, func(t *testing.T) {
			ctx := context.Background()
			s := outboxContractStore(t)
			before, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(before) != 3 {
				t.Fatal(before, err)
			}
			p := resultProducer(func(jobs []jobqueue.Job) []jobqueue.Result {
				results := make([]jobqueue.Result, len(jobs))
				for i, j := range jobs {
					results[i].Job = j
				}
				switch shape {
				case "short":
					return results[:2]
				case "long":
					return append(results, results[0])
				case "reordered":
					results[1], results[2] = results[2], results[1]
				case "duplicate":
					results[2].Job = results[1].Job
				case "wrong-generation":
					results[2].Job.Generation++
				case "mutated-input":
					jobs[2].Generation++
					results[2].Job = jobs[2]
				}
				return results
			})
			if err := Pump(ctx, s, p, 10); err == nil {
				t.Fatal("malformed results accepted")
			}
			for _, j := range before {
				d, err := s.Delivery(ctx, j)
				if err != nil || d.State != "pending" {
					t.Fatalf("untrusted batch acknowledged: %s %v", d.State, err)
				}
			}
		})
	}
}

func TestPumpAcknowledgesNoncontiguousSuccessesAndPreservesTerminal(t *testing.T) {
	for _, state := range []string{"pending", "sent", "dead", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			s := outboxContractStore(t)
			unknown := errors.New("ambiguous transport failure")
			var jobs []jobqueue.Job
			p := resultProducer(func(input []jobqueue.Job) []jobqueue.Result {
				jobs = append([]jobqueue.Job(nil), input...)
				// A fast worker may finish before the producer receives its reply.
				if state != "pending" {
					if err := s.Finish(ctx, jobs[2], state, ""); err != nil {
						t.Fatal(err)
					}
				}
				return []jobqueue.Result{{Job: jobs[0]}, {Job: jobs[1], Err: unknown}, {Job: jobs[2]}}
			})
			if err := Pump(ctx, s, p, 10); !errors.Is(err, unknown) {
				t.Fatalf("ambiguous result lost: %v", err)
			}
			last := state
			if last == "pending" {
				last = "queued"
			}
			for i, want := range []string{"queued", "pending", last} {
				d, err := s.Delivery(ctx, jobs[i])
				if err != nil || d.State != want {
					t.Fatalf("item %d: state=%s want=%s err=%v", i, d.State, want, err)
				}
			}
		})
	}
}

func outboxContractStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, host := range []string{"a.example", "b.example", "c.example"} {
		if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	return s
}
