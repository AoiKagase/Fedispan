package mkqadapter

import (
	"context"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"github.com/elythia-network/mkq"
	"os"
	"testing"
	"time"
)

func TestRedisStoredIdentityIsQuarantined(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_ADDR for disposable Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, err := Open(ctx, addr, "", fmt.Sprintf("fedispan-identity-test-%d", time.Now().UnixNano()), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	expected := jobqueue.Job{DeliveryID: "expected", Generation: 2}
	wrong := jobqueue.Job{DeliveryID: "other", Generation: 1}
	if _, err = a.queue.Add(ctx, wrong, mkq.WithJobID(expected.ID())); err != nil {
		t.Fatal(err)
	}
	results := a.EnqueueBatch(ctx, []jobqueue.Job{expected})
	if len(results) != 1 || results[0].Err != nil {
		t.Fatal("expected upstream acknowledgement", results)
	}
	if _, err = a.Inspect(ctx, expected); !errors.Is(err, jobqueue.ErrStoredIdentity) {
		t.Fatal("Inspector trusted returned input instead of stored payload", err)
	}
	calls := make(chan jobqueue.Job, 2)
	worker, err := a.Start(1, func(_ context.Context, j jobqueue.Job) jobqueue.Outcome { calls <- j; return jobqueue.Outcome{} })
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Stop(context.Background())
	sibling := jobqueue.Job{DeliveryID: "sibling", Generation: 0}
	if r := a.EnqueueBatch(ctx, []jobqueue.Job{sibling}); r[0].Err != nil {
		t.Fatal(r)
	}
	select {
	case got := <-calls:
		if got != sibling {
			t.Fatal("corrupt payload reached handler")
		}
	case <-ctx.Done():
		t.Fatal("valid sibling stalled")
	}
	if _, err = a.Inspect(ctx, expected); !errors.Is(err, jobqueue.ErrStoredIdentity) {
		t.Fatal("terminal corrupt job trusted", err)
	}
}
