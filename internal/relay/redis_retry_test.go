package relay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/mkqadapter"
	"example.com/fedispan/internal/store"
)

func TestRedisTerminalRetryGeneration(t *testing.T) {
	testRedisTerminalRetry(t, true)
}
func TestRedisExhaustRetryGeneration(t *testing.T) {
	testRedisTerminalRetry(t, false)
}
func testRedisTerminalRetry(t *testing.T, permanent bool) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_ADDR for real Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Subscribe(ctx, store.Member{Actor: "https://remote.example/actor", Host: "remote.example", Inbox: "https://remote.example/inbox", FollowID: "https://remote.example/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
		t.Fatal(err)
	}
	a, err := mkqadapter.Open(ctx, addr, "", fmt.Sprintf("fedispan-retry-%d", time.Now().UnixNano()), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := Pump(ctx, s, a, 10); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "queued", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("queued delivery missing", err)
	}
	old := jobs[0]
	var attempts atomic.Int32
	w, err := a.Start(1, func(ctx context.Context, j jobqueue.Job) jobqueue.Outcome {
		if j.Generation == 0 {
			attempts.Add(1)
			if !permanent {
				return jobqueue.Outcome{RetryAfter: 100 * time.Millisecond, Err: errors.New("temporary failure")}
			}
			return jobqueue.Outcome{Permanent: true, Err: errors.New("test terminal failure")}
		}
		return jobqueue.Outcome{Err: s.Finish(ctx, j, "sent", "")}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 3*time.Second)
		defer end()
		_ = w.Stop(stop)
	}()
	for {
		st, err := a.Inspect(ctx, old)
		if err != nil {
			t.Fatal(err)
		}
		if st == jobqueue.Failed {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	want := int32(12)
	if permanent {
		want = 1
	}
	if attempts.Load() != want {
		t.Fatalf("attempts=%d want %d", attempts.Load(), want)
	}
	if err := reconcileBefore(ctx, s, a, 10, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	d, err := s.Delivery(ctx, old)
	if err != nil || d.State != "dead" {
		t.Fatalf("terminal reconciliation: %s %v", d.State, err)
	}
	if err := s.RetryGeneration(ctx, old.DeliveryID, old.Generation); err != nil {
		t.Fatal(err)
	}
	if err := Pump(ctx, s, a, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, old, "sent", ""); err != nil {
		t.Fatal(err)
	}
	current := jobqueue.Job{DeliveryID: old.DeliveryID, Generation: old.Generation + 1}
	for {
		d, err = s.Delivery(ctx, current)
		if err != nil {
			t.Fatal(err)
		}
		if d.State == "sent" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryGeneration(ctx, old.DeliveryID, old.Generation); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale retry accepted", err)
	}
}
