package mkqadapter

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"os"
	"testing"
	"time"
)

// Opt-in against a disposable Redis. Each run uses its own prefix; remove
// test keys afterwards (never point this at production Redis).
func TestRedisEnqueueBatch(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_ADDR for real Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, e := Open(ctx, addr, "", fmt.Sprintf("fedispan-test-%d", time.Now().UnixNano()), 2)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	jobs := []jobqueue.Job{{DeliveryID: "one", Generation: 0}, {DeliveryID: "two", Generation: 0}}
	for i := 0; i < 2; i++ {
		for _, r := range a.EnqueueBatch(ctx, jobs) {
			if r.Err != nil {
				t.Fatal(r.Err)
			}
		}
	}
	for _, j := range jobs {
		st, e := a.Inspect(ctx, j)
		if e != nil || st != jobqueue.Pending {
			t.Fatalf("%v %v", st, e)
		}
	}
	calls := make(chan string, 8)
	w, e := a.Start(2, func(_ context.Context, j jobqueue.Job) jobqueue.Outcome { calls <- j.ID(); return jobqueue.Outcome{} })
	if e != nil {
		t.Fatal(e)
	}
	defer w.Stop(ctx)
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case id := <-calls:
			if seen[id] {
				t.Fatal("duplicate execution", id)
			}
			seen[id] = true
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if e = w.Drain(ctx); e != nil {
		t.Fatal(e)
	}
	select {
	case id := <-calls:
		t.Fatal("unexpected third delivery", id)
	default:
	}
}
