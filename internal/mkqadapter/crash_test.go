package mkqadapter

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"github.com/elythia-network/mkq"
	"github.com/redis/go-redis/v9"
)

func disposableRedis(t *testing.T, ctx context.Context) string {
	t.Helper()
	executable := os.Getenv("FEDISPAN_TEST_REDIS_SERVER")
	if executable == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_SERVER for process crash tests")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, executable, "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	c := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer c.Close()
	for c.Ping(ctx).Err() != nil {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	return addr
}

// The child deliberately exits without Close/Stop/Drain. Only public mkq APIs
// are used, including shortened test-only lock and stalled-scan intervals.
func TestProcessCrashRecovery(t *testing.T) {
	if mode := os.Getenv("FEDISPAN_CRASH_HELPER"); mode != "" {
		ctx := context.Background()
		a, err := Open(ctx, os.Getenv("FEDISPAN_CRASH_REDIS"), "", "fedispan-crash", 1)
		if err != nil {
			t.Fatal(err)
		}
		j := jobqueue.Job{DeliveryID: "crash-delivery", Generation: 2}
		if mode == "enqueue" {
			r := a.EnqueueBatch(ctx, []jobqueue.Job{j})
			if len(r) != 1 || r[0].Err != nil {
				t.Fatal("enqueue failed")
			}
			os.Exit(73)
		}
		_, err = mkq.Process(a.queue, func(context.Context, *mkq.Job[jobqueue.Job]) (any, error) { os.Exit(73); return nil, nil }, mkq.WithLockDuration(time.Second), mkq.WithStalledInterval(100*time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		select {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	addr := disposableRedis(t, ctx)
	child := func(mode string) {
		t.Helper()
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessCrashRecovery$")
		c.Env = append(os.Environ(), "FEDISPAN_CRASH_HELPER="+mode, "FEDISPAN_CRASH_REDIS="+addr)
		output, err := c.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 73 {
			t.Fatalf("child %s did not reach crash boundary: %v %s", mode, err, output)
		}
	}
	child("enqueue")
	a, err := Open(ctx, addr, "", "fedispan-crash", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	j := jobqueue.Job{DeliveryID: "crash-delivery", Generation: 2}
	if st, err := a.Inspect(ctx, j); err != nil || st != jobqueue.Pending {
		t.Fatalf("registered job lost: %v %v", st, err)
	}
	child("active")
	done := make(chan jobqueue.Job, 1)
	w, err := mkq.Process(a.queue, func(_ context.Context, j *mkq.Job[jobqueue.Job]) (any, error) { done <- j.Data; return nil, nil }, mkq.WithLockDuration(time.Second), mkq.WithStalledInterval(100*time.Millisecond), mkq.WithMaxStalledCount(3))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 3*time.Second)
		defer end()
		_ = w.Stop(stop)
	}()
	select {
	case got := <-done:
		if got != j {
			t.Fatal("job identity changed")
		}
	case <-ctx.Done():
		t.Fatal("stalled job was not reclaimed", ctx.Err())
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := a.Inspect(ctx, j); err != nil || st != jobqueue.Completed {
		t.Fatalf("recovery not completed: %v %v", st, err)
	}
}
