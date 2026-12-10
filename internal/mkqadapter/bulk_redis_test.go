package mkqadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

// Use only Queue.Get to verify the actual public API's stored payload/options.
// The opt-in Redis belongs to the caller; no private keys are read or changed.
func TestRedisBulkPayloadOptionsAndDuplicates(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_ADDR to disposable Redis")
	}
	for _, size := range []int{1, 64, 256, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			a, err := Open(ctx, addr, "", fmt.Sprintf("fedispan-bulk-test-%d", time.Now().UnixNano()), 2)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			jobs := make([]jobqueue.Job, size)
			for i := range jobs {
				jobs[i] = jobqueue.Job{DeliveryID: fmt.Sprintf("delivery-%d", i), Generation: 3}
			}
			for range 2 {
				results := a.EnqueueBatch(ctx, jobs)
				if len(results) != size {
					t.Fatal("result length", len(results))
				}
				for i, r := range results {
					if r.Job != jobs[i] || r.Err != nil {
						t.Fatal(i, r)
					}
				}
			}
			for _, expected := range jobs {
				j, state, err := a.queue.Get(ctx, expected.ID())
				if err != nil {
					t.Fatal(err)
				}
				if j == nil || state == nil || j.ID != expected.ID() || j.Data != expected {
					t.Fatal("stored identity/payload mismatch")
				}
				var opts struct {
					Attempts int `json:"attempts"`
					Backoff  struct {
						Type   string  `json:"type"`
						Delay  int64   `json:"delay"`
						Jitter float64 `json:"jitter"`
					} `json:"backoff"`
					Completed struct {
						Age int64 `json:"age"`
					} `json:"removeOnComplete"`
					Failed struct {
						Age int64 `json:"age"`
					} `json:"removeOnFail"`
				}
				if err := json.Unmarshal(state.Opts, &opts); err != nil {
					t.Fatal(err)
				}
				if opts.Attempts != 12 || opts.Backoff.Type != "exponential" || opts.Backoff.Delay != 60000 || opts.Backoff.Jitter != 0.2 || opts.Completed.Age != 86400 || opts.Failed.Age != 604800 {
					t.Fatalf("delivery options changed: %+v", opts)
				}
				payload, err := json.Marshal(j.Data)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(payload, &fields); err != nil || len(fields) != 2 {
					t.Fatal("payload must contain only delivery ID and generation", err)
				}
			}
		})
	}
}
