package mkqadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elythia-network/mkq"
	"github.com/redis/go-redis/v9"
)

func redisProbeInfo(t *testing.T, ctx context.Context, r interface {
	Info(context.Context, ...string) *redis.StringCmd
}) map[string]float64 {
	t.Helper()
	text, err := r.Info(ctx, "stats", "clients", "memory", "cpu").Result()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			if n, err := strconv.ParseFloat(value, 64); err == nil {
				out[key] = n
			}
		}
	}
	return out
}

func processProbeResources() map[string]float64 {
	out := map[string]float64{}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 1 {
			n, _ := strconv.ParseFloat(f[1], 64)
			out["rss_bytes"] = n * float64(os.Getpagesize())
		}
	}
	if b, err := os.ReadFile("/proc/self/stat"); err == nil {
		v := string(b)
		f := strings.Fields(v[strings.LastIndex(v, ")")+1:])
		if len(f) > 12 {
			user, _ := strconv.ParseFloat(f[11], 64)
			system, _ := strconv.ParseFloat(f[12], 64)
			if hz, err := exec.Command("getconf", "CLK_TCK").Output(); err == nil {
				rate, _ := strconv.ParseFloat(strings.TrimSpace(string(hz)), 64)
				if rate > 0 {
					out["cpu_seconds"] = (user + system) / rate
				}
			}
		}
	}
	return out
}

func TestReview8SharedWaiterMeasurements(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW8_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, slots := range []int{1, 16, 64, 128} {
		for _, shape := range []string{"one_worker", "many_workers"} {
			for _, shared := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s_%d_shared_%t", shape, slots, shared), func(t *testing.T) {
					ctx, q, r, _ := probeQueue(t)
					before := redisProbeInfo(t, ctx, r)
					sw := mkq.NewSharedWaiter(q)
					workers, concurrency := 1, slots
					if shape == "many_workers" {
						workers, concurrency = slots, 1
					}
					dispatched := make(chan time.Time, 32)
					var running []*mkq.Worker
					for n := 0; n < workers; n++ {
						opts := []mkq.WorkerOption{mkq.WithConcurrency(concurrency)}
						if shared {
							opts = append(opts, mkq.WithSharedWaiter(sw))
						}
						w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) {
							dispatched <- time.Now()
							return nil, nil
						}, opts...)
						if err != nil {
							t.Fatal(err)
						}
						running = append(running, w)
					}
					defer func() {
						for _, w := range running {
							_ = w.Stop(context.Background())
						}
					}()
					time.Sleep(1200 * time.Millisecond)
					idleStart := redisProbeInfo(t, ctx, r)
					time.Sleep(1200 * time.Millisecond)
					idleEnd := redisProbeInfo(t, ctx, r)
					start := time.Now()
					if _, err := q.Add(ctx, probePayload{Value: "dispatch"}, mkq.WithJobID("probe-dispatch")); err != nil {
						t.Fatal(err)
					}
					var latency time.Duration
					select {
					case at := <-dispatched:
						latency = at.Sub(start)
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
					start = time.Now()
					if _, err := q.Add(ctx, probePayload{Value: "delayed"}, mkq.WithJobID("probe-due"), mkq.WithDelay(100*time.Millisecond)); err != nil {
						t.Fatal(err)
					}
					var delay time.Duration
					select {
					case at := <-dispatched:
						delay = at.Sub(start) - 100*time.Millisecond
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
					start = time.Now()
					for n := 0; n < 100; n++ {
						if _, err := q.Counts(ctx, mkq.JobBucketWait, mkq.JobBucketActive, mkq.JobBucketDelayed, mkq.JobBucketFailed, mkq.JobBucketCompleted); err != nil {
							t.Fatal(err)
						}
					}
					countsMS := float64(time.Since(start).Microseconds()) / 1000 / 100
					for _, w := range running {
						if err := w.Drain(ctx); err != nil {
							t.Fatal(err)
						}
					}
					var mem runtime.MemStats
					runtime.ReadMemStats(&mem)
					data := map[string]any{"kind": "shared_waiter", "shape": shape, "slots": slots, "shared": shared, "idle_seconds": 1.2, "redis_clients_delta": idleEnd["connected_clients"] - before["connected_clients"], "idle_redis_commands": idleEnd["total_commands_processed"] - idleStart["total_commands_processed"], "redis_memory_bytes": idleEnd["used_memory"], "redis_cpu_seconds": idleEnd["used_cpu_sys"] + idleEnd["used_cpu_user"] - idleStart["used_cpu_sys"] - idleStart["used_cpu_user"], "go_heap_bytes": mem.Alloc, "dispatch_ms": float64(latency.Microseconds()) / 1000, "delay_lateness_ms": float64(delay.Microseconds()) / 1000, "counts_call_ms": countsMS}
					data["redis_blocked_clients"] = idleEnd["blocked_clients"]
					data["process_resources"] = processProbeResources()
					encoded, _ := json.Marshal(data)
					t.Log("measurement " + string(encoded))
				})
			}
		}
	}
}
