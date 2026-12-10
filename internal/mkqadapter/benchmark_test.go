package mkqadapter

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

// Opt-in measurement of the official AddBulk adapter.
// The caller owns a disposable Redis; no shared keys are flushed or removed.
func BenchmarkEnqueueBatch(b *testing.B)      { benchmarkEnqueue(b, false) }
func BenchmarkSequentialEnqueue(b *testing.B) { benchmarkEnqueue(b, true) }
func benchmarkEnqueue(b *testing.B, sequential bool) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		b.Skip("set FEDISPAN_TEST_REDIS_ADDR to disposable Redis")
	}
	for _, size := range []int{1, 16, 64, 256, 1000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			a, err := Open(ctx, addr, "", fmt.Sprintf("fedispan-bench-%d", time.Now().UnixNano()), 1)
			if err != nil {
				b.Fatal(err)
			}
			defer a.Close()
			// Bound benchmark memory independently of b.N. Percentiles describe
			// the last at most 10,000 enqueue calls, not end-to-end delivery.
			latencies := make([]time.Duration, min(b.N, 10000))
			b.ReportAllocs()
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				jobs := make([]jobqueue.Job, size)
				for i := range jobs {
					jobs[i] = jobqueue.Job{DeliveryID: fmt.Sprintf("%064x", iteration*size+i+1)}
				}
				start := time.Now()
				var results []jobqueue.Result
				if sequential {
					results = jobqueue.Sequential(ctx, jobs, func(ctx context.Context, j jobqueue.Job) error {
						_, err := a.queue.Add(ctx, j, a.options(j)...)
						return err
					})
				} else {
					results = a.EnqueueBatch(ctx, jobs)
				}
				latencies[iteration%len(latencies)] = time.Since(start)
				if len(results) != len(jobs) {
					b.Fatal("result count mismatch")
				}
				for _, r := range results {
					if r.Err != nil {
						b.Fatal(r.Err)
					}
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(b.N*size)/b.Elapsed().Seconds(), "jobs/s")
			slices.Sort(latencies)
			for _, percentile := range []int{50, 95, 99} {
				index := (len(latencies)*percentile+99)/100 - 1
				b.ReportMetric(float64(latencies[index])/float64(time.Millisecond), fmt.Sprintf("enqueue_p%d_ms", percentile))
			}
			b.ReportMetric(float64(len(latencies)), "latency_samples")
		})
	}
}
