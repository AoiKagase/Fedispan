package mkqadapter

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"github.com/redis/go-redis/v9"
)

// The opt-in executable is started as a separate disposable server. No shared
// Redis instance is stopped, flushed, or inspected through private mkq keys.
func TestRedisRestartRecovery(t *testing.T) {
	executable := os.Getenv("FEDISPAN_TEST_REDIS_SERVER")
	if executable == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_SERVER to a Redis executable")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var server *exec.Cmd
	stop := func() {
		if server != nil {
			_ = server.Process.Kill()
			_ = server.Wait()
			server = nil
		}
	}
	defer stop()
	start := func() {
		t.Helper()
		command := exec.CommandContext(ctx, executable, "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--dir", t.TempDir())
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		server = command
		client := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
		defer client.Close()
		for {
			if client.Ping(ctx).Err() == nil {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	start()
	open := func() *Adapter {
		t.Helper()
		a, err := Open(ctx, addr, "", "fedispan-recovery", 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close() })
		return a
	}
	job := jobqueue.Job{DeliveryID: "durable-delivery", Generation: 3}
	enqueue := func(a *Adapter) {
		t.Helper()
		results := a.EnqueueBatch(ctx, []jobqueue.Job{job})
		if len(results) != 1 || results[0].Job != job || results[0].Err != nil {
			t.Fatalf("enqueue: %+v", results)
		}
	}
	a := open()
	enqueue(a)
	// Model a process stopping after queue registration but before producer ack.
	_ = a.Close()
	a = open()
	enqueue(a)
	if status, err := a.Inspect(ctx, job); err != nil || status != jobqueue.Pending {
		t.Fatalf("reopen: %v %v", status, err)
	}
	stop()
	outage, done := context.WithTimeout(ctx, 200*time.Millisecond)
	results := a.EnqueueBatch(outage, []jobqueue.Job{job})
	done()
	if len(results) != 1 || results[0].Err == nil {
		t.Fatal("outage reported success")
	}
	_ = a.Close()
	start()
	a = open()
	if status, err := a.Inspect(ctx, job); err != nil || status != jobqueue.Missing {
		t.Fatalf("data loss: %v %v", status, err)
	}
	enqueue(a)
	if status, err := a.Inspect(ctx, job); err != nil || status != jobqueue.Pending {
		t.Fatalf("recovery: %v %v", status, err)
	}
}
