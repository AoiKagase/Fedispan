package relay

import (
	"context"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"testing"
	"time"
)

func TestReview5PumpPersistsAfterCancellation(t *testing.T) {
	s := outboxContractStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var jobs []jobqueue.Job
	p := resultProducer(func(js []jobqueue.Job) []jobqueue.Result {
		jobs = js
		cancel()
		return []jobqueue.Result{{Job: js[0]}, {Job: js[1], Err: context.DeadlineExceeded}, {Job: js[2]}}
	})
	if err := Pump(ctx, s, p, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("queue error lost", err)
	}
	for k, j := range jobs {
		d, err := s.Delivery(context.Background(), j)
		want := "queued"
		if k == 1 {
			want = "pending"
		}
		if err != nil || d.State != want {
			t.Fatalf("result %d not persisted: %s %v", k, d.State, err)
		}
	}
	if uncertain, err := s.EnqueueUncertain(context.Background(), jobs[1]); err != nil || !uncertain {
		t.Fatal("unknown result lost", uncertain, err)
	}
}

func TestReview5InspectorFailureDoesNotBlockReconcile(t *testing.T) {
	s := outboxContractStore(t)
	ctx := context.Background()
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err = s.Transition(ctx, j, "pending", "queued", ""); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("inspection unavailable")
	i := review4Inspector(func(j jobqueue.Job) (jobqueue.Status, error) {
		if j == jobs[0] {
			return jobqueue.Pending, failure
		}
		return jobqueue.Missing, nil
	})
	if err = reconcileBefore(ctx, s, i, 10, time.Now().Add(time.Hour).Unix()); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats["pending"] != 2 || stats["queued"] != 1 {
		t.Fatal("failed head blocked later jobs", stats, err)
	}
}

func TestReview5OutboxCycleDrainsBoundedBatches(t *testing.T) {
	s := outboxContractStore(t)
	ctx := context.Background()
	calls := 0
	p := resultProducer(func(js []jobqueue.Job) []jobqueue.Result {
		calls++
		out := make([]jobqueue.Result, len(js))
		for k, j := range js {
			out[k].Job = j
		}
		return out
	})
	if err := outboxCycle(ctx, s, p, nil, 1, false); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats["queued"] != 3 || calls != 3 {
		t.Fatal("backlog did not drain within one cycle", stats, calls, err)
	}
}
