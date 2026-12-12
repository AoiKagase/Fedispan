package mkqadapter

import (
	"context"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestReview13RetrySpread(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW13_RETRY") != "1" {
		t.Skip("real one-minute retry timers")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	a, err := Open(ctx, disposableRedis(t, ctx), "", "review13", 8)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	jobs := make([]jobqueue.Job, 64)
	for i := range jobs {
		jobs[i].DeliveryID = fmt.Sprintf("spread-%d", i)
	}
	results := a.EnqueueBatch(ctx, jobs)
	if len(results) != len(jobs) {
		t.Fatal("incomplete batch")
	}
	for _, r := range results {
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	}
	var mu sync.Mutex
	first := map[string]time.Time{}
	retried := make(chan time.Duration, len(jobs))
	w, err := a.Start(8, func(ctx context.Context, j jobqueue.Job) jobqueue.Outcome {
		mu.Lock()
		defer mu.Unlock()
		if start, ok := first[j.ID()]; ok {
			select {
			case retried <- time.Since(start):
			case <-ctx.Done():
			}
			return jobqueue.Outcome{}
		}
		first[j.ID()] = time.Now()
		return jobqueue.Outcome{Err: errors.New("temporary failure")}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		_ = w.Stop(stop)
	}()
	buckets := map[int]int{}
	peak := 0
	for range jobs {
		select {
		case elapsed := <-retried:
			second := int(elapsed / time.Second)
			buckets[second]++
			peak = max(peak, buckets[second])
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("spread buckets=%d peak=%d total=%d", len(buckets), peak, len(jobs))
	if len(buckets) < 2 {
		t.Fatal("all retries concentrated in one second")
	}
}
