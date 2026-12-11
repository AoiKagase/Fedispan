package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

// Opt-in synthetic ledger measurement; excludes remote effects, HTTP signatures
// and Redis. The setup matches the review6 eligibility benchmark's safe rows.
func TestReview7HotPaths(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW7_PERF") != "1" {
		t.Skip("opt-in scale measurement")
	}
	for _, size := range []int{10000, 100000, 1000000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			err := s.tx(ctx, func(tx *sql.Tx) error {
				queries := []string{
					`CREATE TEMP TABLE fixture_ids AS WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<?) SELECT v FROM n`,
					`INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen) SELECT 'https://source.example/n/'||v,'https://source.example/alice','https://source.example/actor','https://source.example/follow','public',unixepoch(),100,1 FROM fixture_ids`,
					`INSERT INTO verified_objects SELECT id,author FROM objects`,
					`INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) SELECT 'https://source.example/a/'||v,'https://source.example/alice','Create','https://source.example/n/'||v,'https://source.example/alice','','original','fixture','active',100,unixepoch(),'https://source.example/actor','https://source.example/follow' FROM fixture_ids`,
					`INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_version,activity_author) SELECT 'https://relay.example/m/'||v,'Create',x'7b7d','https://source.example/actor','https://source.example/follow','https://source.example/n/'||v,unixepoch(),'original','https://source.example/a/'||v,unixepoch()+86400,100,'https://source.example/alice' FROM fixture_ids`,
					`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'delivery-'||v,'https://relay.example/m/'||v,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM fixture_ids`,
				}
				for i, q := range queries {
					var args []any
					if i == 0 {
						args = []any{size}
					}
					if _, e := tx.ExecContext(ctx, q, args...); e != nil {
						return e
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("scale setup complete: %d", size)
			measure := func(name string, n int, fn func(int) error) {
				durations := make([]float64, 0, n)
				capacityRejected := 0
				before := s.db.Stats()
				for i := 0; i < n; i++ {
					start := time.Now()
					if err := fn(i); err != nil {
						if errors.Is(err, ErrCapacity) {
							capacityRejected++
						} else {
							t.Fatal(name, err)
						}
					}
					durations = append(durations, float64(time.Since(start).Nanoseconds())/1e6)
				}
				sort.Float64s(durations)
				after := s.db.Stats()
				quantile := func(p float64) float64 { return durations[int(math.Ceil(p*float64(n)))-1] }
				result := map[string]any{"scale": size, "operation": name, "samples": n, "p50_ms": quantile(.50), "p95_ms": quantile(.95), "p99_ms": quantile(.99), "db_wait_count": after.WaitCount - before.WaitCount, "db_wait_ms": float64((after.WaitDuration - before.WaitDuration).Nanoseconds()) / 1e6}
				result["capacity_rejected"] = capacityRejected
				for _, suffix := range []string{"", "-wal", "-shm"} {
					if info, e := os.Stat(s.path + suffix); e == nil {
						result["file_bytes"+suffix] = info.Size()
					}
				}
				b, _ := json.Marshal(result)
				t.Log("PERF " + string(b))
			}
			measure("Finish", 31, func(i int) error {
				return s.Finish(ctx, jobqueue.Job{DeliveryID: fmt.Sprintf("delivery-%d", i+1)}, "sent", "")
			})
			// Exact pre-review7 full cleanup, measured separately from current Finish.
			// This is SQL-only comparison, not a reconstructed old E2E latency.
			measure("legacy_full_cleanup_sql", 3, func(int) error {
				return s.tx(ctx, func(tx *sql.Tx) error {
					_, e := tx.ExecContext(ctx, `UPDATE messages SET body=x'' WHERE mode='original' AND (original_expires<=? OR (NOT EXISTS(SELECT 1 FROM actor_cancellations c WHERE c.completed=0 AND c.notification_message=messages.id) AND NOT EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=messages.id AND d.state IN ('pending','queued','dead'))))`, now())
					return e
				})
			})
			j := jobqueue.Job{DeliveryID: "delivery-100"}
			d, err := s.Delivery(ctx, j)
			if err != nil {
				t.Fatal(err)
			}
			measure("Eligible", 7, func(int) error {
				ok, e := s.Eligible(ctx, d)
				if e == nil && !ok {
					return fmt.Errorf("unexpected ineligible fixture")
				}
				return e
			})
			measure("BeginAttempt", 7, func(int) error {
				ok, e := s.BeginAttempt(ctx, j)
				if e == nil && !ok {
					return fmt.Errorf("unexpected attempt rejection")
				}
				return e
			})
			measure("Batch", 7, func(int) error { _, e := s.Batch(ctx, "pending", now(), 100); return e })
			measure("WaitingForPredecessor", 7, func(int) error { _, e := s.WaitingForPredecessor(ctx, j); return e })
			measure("AggregateLifecycle", 3, func(int) error { _, e := s.AggregateLifecycle(ctx); return e })
			for _, host := range []string{"source.example", "destination.example"} {
				if err := s.SetPublicListing(ctx, "https://"+host+"/actor", true); err != nil {
					t.Fatal(err)
				}
			}
			measure("SourceHistory_pending_ledger", 3, func(int) error { _, e := s.SourceHistory(ctx, time.Now()); return e })
			measure("CleanupOriginals", 3, func(int) error { return s.CleanupOriginals(ctx, time.Now()) })
			measure("capacity", 7, func(int) error { return s.tx(ctx, func(tx *sql.Tx) error { return capacity(ctx, tx, 1) }) })
			measure("Ingest", 7, func(i int) error {
				c := incoming(fmt.Sprintf("perf-create-%d", i), "Create")
				c.Object = fmt.Sprintf("https://source.example/perf-note-%d", i)
				c.Mode, c.Signature, c.Body = "original", "fixture", []byte(`{"type":"Create"}`)
				return s.Ingest(ctx, c)
			})
			measure("Publish", 7, func(i int) error {
				return s.Publish(ctx, fmt.Sprintf("https://source.example/perf-publish-%d", i), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/perf-published-note-%d", i))
			})
			for i := 0; i < 7; i++ {
				if err := s.Finish(ctx, jobqueue.Job{DeliveryID: fmt.Sprintf("delivery-%d", i+200)}, "dead", "fixture"); err != nil {
					t.Fatal(err)
				}
			}
			measure("Retry", 7, func(i int) error { return s.Retry(ctx, fmt.Sprintf("delivery-%d", i+200)) })
			rows, e := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+eligibleOutstandingSQL, `["source.example","destination.example"]`, `["source.example","destination.example"]`)
			if e != nil {
				t.Fatal(e)
			}
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if e = rows.Scan(&id, &parent, &unused, &detail); e != nil {
					t.Fatal(e)
				}
				t.Log("PLAN " + detail)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				t.Fatal(e)
			}
			if _, err := s.db.Exec("UPDATE deliveries SET state='sent' WHERE id LIKE 'delivery-%' AND CAST(substr(id,10) AS INTEGER)%2=1"); err != nil {
				t.Fatal(err)
			}
			measure("SourceHistory_mixed_ledger", 3, func(int) error { _, e := s.SourceHistory(ctx, time.Now()); return e })
			measure("HandleInboxGone", 1, func(int) error {
				changed, e := s.HandleInboxGone(ctx, d)
				if e == nil && !changed {
					return fmt.Errorf("current recipient not removed")
				}
				return e
			})
			deleteActor := incoming("perf-actor-delete", "Delete")
			deleteActor.Actor, deleteActor.Author, deleteActor.Object = "https://source.example/alice", "https://source.example/alice", "https://source.example/alice"
			deleteActor.Public = false
			measure("ActorDeleteReceipt", 1, func(int) error { return s.Ingest(ctx, deleteActor) })
			measure("ActorDeleteMaintenance128", 7, func(int) error { return s.AdvanceActorDeletions(ctx, 128) })
		})
	}
}
