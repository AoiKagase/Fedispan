package mkqadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elythia-network/mkq"
)

func probeMax(a *atomic.Int64, n int64) {
	for {
		old := a.Load()
		if old >= n || a.CompareAndSwap(old, n) {
			return
		}
	}
}

// Synthetic mkq-only pressure, not HTTP/proxy/SQLite E2E or a production SLO.
func TestReview8DelayPressureMeasurements(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW8_PERFORMANCE") != "1" && os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	delay := 250 * time.Millisecond
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") == "1" {
		delay = time.Second
	}
	for _, size := range []int{10000, 100000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx, q, r, _ := probeQueueTimed(t, 4*time.Minute)
			for offset := 0; offset < size; offset += 1000 {
				batch := make([]mkq.BulkJob[probePayload], min(1000, size-offset))
				for i := range batch {
					batch[i] = mkq.BulkJob[probePayload]{Payload: probePayload{Value: "held"}, Opts: []mkq.AddOption{mkq.WithJobID(fmt.Sprintf("held-%d", offset+i)), mkq.WithAttempts(1)}}
				}
				if _, err := q.AddBulk(ctx, batch); err != nil {
					t.Fatal(err)
				}
			}
			before := redisProbeInfo(t, ctx, r)
			start := time.Now()
			release := start.Add(3 * time.Second)
			var calls, delays, complete, maxMade, maxStarted atomic.Int64
			all := make(chan struct{})
			healthy, control := make(chan time.Time, 1), make(chan time.Time, 1)
			w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) {
				calls.Add(1)
				probeMax(&maxMade, int64(j.AttemptsMade))
				probeMax(&maxStarted, int64(j.AttemptsStarted))
				if j.Data.Value == "held" && time.Now().Before(release) {
					delays.Add(1)
					return nil, mkq.Delay(delay)
				}
				if j.Data.Value == "healthy" {
					healthy <- time.Now()
				}
				if j.Data.Value == "control" {
					control <- time.Now()
				}
				if complete.Add(1) == int64(size+2) {
					close(all)
				}
				return nil, nil
			}, mkq.WithConcurrency(16))
			if err != nil {
				t.Fatal(err)
			}
			defer w.Stop(context.Background())
			for _, kind := range []string{"healthy", "control"} {
				if _, err := q.Add(ctx, probePayload{Value: kind}, mkq.WithJobID("probe-"+kind)); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-all:
			case <-ctx.Done():
				t.Fatal("delay pressure did not recover", ctx.Err())
			}
			if err := w.Drain(ctx); err != nil {
				t.Fatal(err)
			}
			after := redisProbeInfo(t, ctx, r)
			counts, err := q.Counts(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if maxMade.Load() != 0 || counts.Failed != 0 || counts.Wait != 0 || counts.Delayed != 0 {
				t.Fatal("Delay consumed failure attempts or left work", maxMade.Load(), counts)
			}
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			data := map[string]any{"kind": "delay_pressure", "rows": size, "concurrency": 16, "hold_seconds": 3, "delay_ms": 250, "elapsed_ms": float64(time.Since(start).Microseconds()) / 1000, "dispatches": calls.Load(), "delay_moves": delays.Load(), "attempts_made_max": maxMade.Load(), "attempts_started_max": maxStarted.Load(), "redis_commands": after["total_commands_processed"] - before["total_commands_processed"], "redis_cpu_seconds": after["used_cpu_sys"] + after["used_cpu_user"] - before["used_cpu_sys"] - before["used_cpu_user"], "redis_memory_bytes": after["used_memory"], "redis_connections": after["connected_clients"], "go_heap_bytes": mem.Alloc, "healthy_dispatch_ms": float64((<-healthy).Sub(start).Microseconds()) / 1000, "control_dispatch_ms": float64((<-control).Sub(start).Microseconds()) / 1000}
			data["delay_ms"] = int64(delay / time.Millisecond)
			data["process_resources"] = processProbeResources()
			encoded, _ := json.Marshal(data)
			t.Log("measurement " + string(encoded))
		})
	}
}
