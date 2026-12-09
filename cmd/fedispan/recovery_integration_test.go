package main

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/mkqadapter"
	"example.com/fedispan/internal/relay"
	"example.com/fedispan/internal/store"
	"github.com/redis/go-redis/v9"
)

func TestBackupRestoreAfterSQLiteAndRedisLoss(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix key permissions")
	}
	executable := os.Getenv("FEDISPAN_TEST_REDIS_SERVER")
	if executable == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_SERVER for full recovery integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	addr := fmt.Sprintf("127.0.0.1:%d", port)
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
		c := exec.CommandContext(ctx, executable, "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--dir", t.TempDir())
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		server = c
		client := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
		defer client.Close()
		for client.Ping(ctx).Err() != nil {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	openQueue := func() *mkqadapter.Adapter {
		t.Helper()
		a, err := mkqadapter.Open(ctx, addr, "", "fedispan-full-recovery", 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close() })
		return a
	}
	root := t.TempDir()
	data := filepath.Join(root, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := initKey(filepath.Join(data, "actor.pem")); err != nil {
		t.Fatal(err)
	}
	base := "https://fedispan.example"
	s, err := store.Open(ctx, filepath.Join(data, "fedispan.sqlite3"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"a.example", "b.example"} {
		if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatal(err)
	}
	terminal, remaining := jobs[0], jobs[1]
	if err := s.Finish(ctx, terminal, "sent", ""); err != nil {
		t.Fatal(err)
	}
	start()
	a := openQueue()
	if err := relay.Pump(ctx, s, a, 10); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "backup")
	if err := backupData(ctx, s, data, backup, base); err != nil {
		t.Fatal(err)
	}
	// Preserve the lost source directory for inspection; recovery must rely on
	// the verified backup and a fresh empty Redis, not on its original files.
	s.Close()
	a.Close()
	stop()
	restored := filepath.Join(root, "restored")
	if err := restoreData(ctx, backup, restored, base); err != nil {
		t.Fatal(err)
	}
	r, err := store.Open(ctx, filepath.Join(restored, "fedispan.sqlite3"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	start()
	a = openQueue()
	if status, err := a.Inspect(ctx, remaining); err != nil || status != jobqueue.Missing {
		t.Fatal("replacement Redis was not empty", status, err)
	}
	// Advance only the fixture's reconcile age, avoiding a one-minute sleep.
	db, err := sql.Open("sqlite", filepath.Join(restored, "fedispan.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "UPDATE deliveries SET updated=? WHERE state='queued'", time.Now().Add(-2*time.Minute).Unix())
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := relay.Reconcile(ctx, r, a, 10); err != nil {
		t.Fatal(err)
	}
	if err := relay.Pump(ctx, r, a, 10); err != nil {
		t.Fatal(err)
	}
	w, err := a.Start(1, func(ctx context.Context, j jobqueue.Job) jobqueue.Outcome {
		return jobqueue.Outcome{Err: r.Finish(ctx, j, "sent", "")}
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
		d, err := r.Delivery(ctx, remaining)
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
	if status, err := a.Inspect(ctx, terminal); err != nil || status != jobqueue.Missing {
		t.Fatal("terminal delivery was re-enqueued", status, err)
	}
}
