package relay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/mkqadapter"
	"example.com/fedispan/internal/store"
	"modernc.org/sqlite"
)

func TestInboxGoneProcessCrash(t *testing.T) {
	if path := os.Getenv("FEDISPAN_GONE_CRASH_DB"); path != "" {
		if os.Getenv("FEDISPAN_GONE_CRASH_PHASE") == "during" {
			// Only the subprocess fixture registers this function. The trigger
			// exits inside the real Store transaction, after its state changes
			// and immediately before the membership event can be committed.
			sqlite.MustRegisterScalarFunction("fedispan_test_gone_crash", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) { os.Exit(73); return nil, nil })
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`CREATE TRIGGER gone_crash BEFORE INSERT ON membership_events BEGIN SELECT fedispan_test_gone_crash(); END`)
			if err != nil {
				t.Fatal(err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
		}
		ctx := context.Background()
		s, err := store.Open(ctx, path, "https://relay.example")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
		if err != nil || len(jobs) != 1 {
			t.Fatal(jobs, err)
		}
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		a := New(s, "https://relay.example", key, map[string]bool{"peer.example": true}, false)
		a.HTTP.Transport = crashTransport(func(r *http.Request) (*http.Response, error) {
			body := io.NopCloser(strings.NewReader(""))
			if os.Getenv("FEDISPAN_GONE_CRASH_PHASE") == "before" {
				body = crashAfterSuccess{body}
			}
			return &http.Response{StatusCode: 410, Header: http.Header{}, Body: body}, nil
		})
		out := a.Deliver(ctx, jobs[0])
		if !out.Permanent {
			t.Fatal("Gone did not finish", out)
		}
		os.Exit(73) // SQLite committed, but the queue handler has not returned.
	}
	for _, phase := range []string{"before", "during", "after"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			path := filepath.Join(t.TempDir(), "ledger.db")
			s, err := store.Open(ctx, path, "https://relay.example")
			if err != nil {
				t.Fatal(err)
			}
			m := store.Member{Actor: "https://peer.example/actor", Host: "peer.example", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/follow", Target: "https://relay.example/actor"}
			if err = s.Subscribe(ctx, m, true); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInboxGoneProcessCrash$")
			cmd.Env = append(os.Environ(), "FEDISPAN_GONE_CRASH_DB="+path, "FEDISPAN_GONE_CRASH_PHASE="+phase)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("crash boundary: %v %s", err, output)
			}
			recovered, err := store.Open(ctx, path, "https://relay.example")
			if err != nil {
				t.Fatal(err)
			}
			defer recovered.Close()
			d, err := recovered.Delivery(ctx, jobs[0])
			if err != nil {
				t.Fatal(err)
			}
			wantState, wantMember, wantCount := "pending", "approved", 0
			if phase == "after" {
				wantState, wantMember, wantCount = "dead", "left", 1
			}
			if d.State != wantState {
				t.Fatal(d.State, wantState)
			}
			members, err := recovered.Members(ctx)
			if err != nil || len(members) != 1 || members[0].State != wantMember {
				t.Fatal(members, err)
			}
			events, err := recovered.MembershipEvents(ctx)
			if err != nil || len(events) != wantCount {
				t.Fatal(events, err)
			}
			if phase == "after" {
				key, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatal(err)
				}
				a := New(recovered, "https://relay.example", key, map[string]bool{"peer.example": true}, false)
				a.HTTP.Transport = crashTransport(func(*http.Request) (*http.Response, error) {
					t.Error("replayed terminal job performed HTTP")
					return nil, errors.New("unexpected HTTP")
				})
				if out := a.Deliver(ctx, jobs[0]); out.Err != nil {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestInboxGoneRedisResidualJobs(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FEDISPAN_TEST_REDIS_ADDR for disposable Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, _ := lifecycleApp(t)
	for i := 0; i < 2; i++ {
		if err := a.Store.Publish(ctx, fmt.Sprintf("https://source.example/crash/%d", i), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/crash/n/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	adapter, err := mkqadapter.Open(ctx, addr, "", fmt.Sprintf("fedispan-gone-%d", time.Now().UnixNano()), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	if err := Pump(ctx, a.Store, adapter, 10); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	var posts atomic.Int64
	a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) {
		posts.Add(1)
		return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if out := a.Deliver(ctx, jobs[0]); !out.Permanent {
		t.Fatal(out)
	}
	// Both jobs remain in Redis: this represents SQLite commit before queue ACK.
	w, err := adapter.Start(2, a.Deliver)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 3*time.Second)
		defer end()
		_ = w.Stop(stop)
	}()
	for _, job := range jobs {
		for {
			state, err := adapter.Inspect(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if state == jobqueue.Completed {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 {
		t.Fatal("residual jobs sent HTTP", posts.Load())
	}
	if err := Reconcile(ctx, a.Store, adapter, 10); err != nil {
		t.Fatal(err)
	}
	events, err := a.Store.MembershipEvents(ctx)
	if err != nil || len(events) != 1 {
		t.Fatal(events, err)
	}
}
