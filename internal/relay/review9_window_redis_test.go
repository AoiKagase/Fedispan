package relay

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/mkqadapter"
	"github.com/redis/go-redis/v9"
)

func TestReview9WindowRedisLossReusesHeldReservations(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, _ := lifecycleApp(t)
	review9AppNotes(t, a, 20)
	a.Store.EnableEnqueueWindows()
	prefix := fmt.Sprintf("fedispan-r9-window-loss-%d", time.Now().UnixNano())
	q, err := mkqadapter.Open(ctx, addr, "", prefix, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	client := redis.NewClient(&redis.Options{Addr: addr})
	defer client.Close()
	if err := Pump(ctx, a.Store, q, 100); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 100)
	if err != nil || len(jobs) != 4 {
		t.Fatal("Redis admission exceeded destination window", len(jobs), err)
	}
	a.busy["destination.example"] = 2
	for _, j := range jobs {
		if out := a.Deliver(ctx, j); out.Err != nil || out.Delay <= 0 {
			t.Fatal("connection wait", out)
		}
	}
	if err := pumpAt(ctx, a.Store, q, 100, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	before, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 100)
	if err != nil || len(before) != 4 {
		t.Fatal("waiting requests admitted extra Redis jobs", len(before), err)
	}
	// Test-only loss of this unique namespace. Production never inspects or
	// repairs mkq internal keys. Other tests' namespaces remain untouched.
	keys, err := client.Keys(ctx, prefix+":*").Result()
	if err != nil || len(keys) == 0 {
		t.Fatal("fault namespace absent", err)
	}
	if err := client.Del(ctx, keys...).Err(); err != nil {
		t.Fatal(err)
	}
	if err := reconcileBefore(ctx, a.Store, q, 100, time.Now().Add(time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := pumpAt(ctx, a.Store, q, 100, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	after, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 100)
	if err != nil || len(after) != 4 {
		t.Fatal("Redis loss could not reuse held window", len(after), err)
	}
	previous := make(map[jobqueue.Job]bool)
	for _, j := range jobs {
		previous[j] = true
	}
	for _, j := range after {
		if !previous[j] {
			t.Fatal("lost job replaced by another reservation")
		}
		state, err := q.Inspect(ctx, j)
		if err != nil || state == jobqueue.Missing {
			t.Fatal("reinserted job missing", state, err)
		}
	}
}
