package mkqadapter

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

// Opt-in baseline for the current sequential Add adapter, never a Bulk claim.
// The caller owns a disposable Redis; no shared keys are flushed or removed.
func BenchmarkEnqueueBatch(b *testing.B) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		b.Skip("set FEDISPAN_TEST_REDIS_ADDR to disposable Redis")
	}
	for _, size := range []int{1, 64, 256, 1000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			a, err := Open(ctx, addr, "", fmt.Sprintf("fedispan-bench-%d", time.Now().UnixNano()), 1)
			if err != nil {
				b.Fatal(err)
			}
			defer a.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for iteration := 0; iteration < b.N; iteration++ {
				jobs := make([]jobqueue.Job, size)
				for i := range jobs {
					jobs[i] = jobqueue.Job{DeliveryID: fmt.Sprintf("%064x", iteration*size+i+1)}
				}
				results := a.EnqueueBatch(ctx, jobs)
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
		})
	}
}
