package mkqadapter

// Redis internals below are isolated fault injection, never production repair.
import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
	"github.com/elythia-network/mkq"
	"github.com/redis/go-redis/v9"
	_ "modernc.org/sqlite"
)

func TestReview9RedisUndispatchedExpiry(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	for _, state := range []string{"waiting", "orphan_hash", "paused", "delayed", "active_before_attempt"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			prefix := fmt.Sprintf("fedispan-r9-expiry-%d", time.Now().UnixNano())
			a, err := Open(ctx, addr, "", prefix, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			path := filepath.Join(t.TempDir(), "expiry.db")
			s, err := store.Open(ctx, path, "https://relay.example")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			for _, host := range []string{"source.example", "destination.example"} {
				if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
					t.Fatal(err)
				}
			}
			jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, j := range jobs {
				if err := s.Finish(ctx, j, "sent", ""); err != nil {
					t.Fatal(err)
				}
			}
			c := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/create", Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: "https://source.example/note", Mode: "reference", Public: true, Version: time.Now()}
			if err := s.Ingest(ctx, c); err != nil {
				t.Fatal(err)
			}
			jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal("fixture delivery", len(jobs), err)
			}
			j := jobs[0]
			s.EnableEnqueueWindows()
			token, ok, err := s.ReserveEnqueue(ctx, j)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			if state == "paused" {
				if err := a.queue.Pause(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if state == "delayed" {
				opts := append(a.options(j), mkq.WithDelay(time.Hour))
				if _, err := a.queue.Add(ctx, j, opts...); err != nil {
					t.Fatal(err)
				}
			} else if results := a.EnqueueBatch(ctx, []jobqueue.Job{j}); len(results) != 1 || results[0].Err != nil {
				t.Fatal("enqueue", results)
			}
			if err := s.AcknowledgeEnqueue(ctx, j, token); err != nil {
				t.Fatal(err)
			}
			if state == "orphan_hash" {
				r := redis.NewClient(&redis.Options{Addr: addr})
				defer r.Close()
				if err := r.LRem(ctx, prefix+":deliver:wait", 0, j.ID()).Err(); err != nil {
					t.Fatal(err)
				}
				if status, err := a.Inspect(ctx, j); err != nil || status != jobqueue.Pending {
					t.Fatal("HASH-only job not inspectable", status, err)
				}
				if results := a.EnqueueBatch(ctx, []jobqueue.Job{j}); results[0].Err != nil {
					t.Fatal(results[0].Err)
				}
				if n, err := r.LLen(ctx, prefix+":deliver:wait").Result(); err != nil || n != 0 {
					t.Fatal("orphan re-add changed membership", n, err)
				}
			}
			release := make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			var attempted chan bool
			if state == "active_before_attempt" {
				started := make(chan struct{})
				attempted = make(chan bool, 1)
				worker, err := a.Start(1, func(c context.Context, got jobqueue.Job) jobqueue.Outcome {
					close(started)
					<-release
					allowed, err := s.BeginAttempt(c, got)
					if allowed && err == nil {
						s.EndAttempt(got)
					}
					attempted <- allowed
					return jobqueue.Outcome{}
				})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { once.Do(func() { close(release) }); _ = worker.Stop(context.Background()) }()
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("worker did not dispatch")
				}
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("UPDATE deliveries SET created=? WHERE id=?", time.Now().Add(-store.DeliveryLifetime-2*time.Minute).Unix(), j.DeliveryID); err != nil {
				t.Fatal(err)
			}
			for n := 0; n < 3; n++ {
				if _, err := s.CleanupExpiredDeliveriesBatch(ctx, time.Now(), 10); err != nil {
					t.Fatal(err)
				}
			}
			d, err := s.Delivery(ctx, j)
			if err != nil || d.State != "dead" {
				t.Fatal("undispatched delivery retained capacity", d.State, err)
			}
			var held int
			if err := db.QueryRow("SELECT count(*) FROM enqueue_reservations WHERE state='held'").Scan(&held); err != nil || held != 0 {
				t.Fatal("expired reservation retained", held, err)
			}
			once.Do(func() { close(release) })
			if attempted != nil {
				select {
				case allowed := <-attempted:
					if allowed {
						t.Fatal("late worker began expired HTTP")
					}
				case <-ctx.Done():
					t.Fatal("worker did not finish")
				}
			}
			if err := s.RetryGeneration(ctx, j.DeliveryID, j.Generation); err != nil {
				t.Fatal("explicit retry refused", err)
			}
			j.Generation++
			if allowed, err := s.BeginAttempt(ctx, j); err != nil || !allowed {
				t.Fatal("fresh explicit retry could not begin", allowed, err)
			}
			s.EndAttempt(j)
		})
	}
}
