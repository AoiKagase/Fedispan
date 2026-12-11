package relay

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func review9ScaleLedger(t *testing.T, size int) (*store.Store, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "scale.db")
	s, err := store.Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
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
	c := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/scale-create", Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: "https://source.example/scale-note", Mode: "reference", Public: true, Version: time.Now()}
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("scale anchor", len(jobs), err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TEMP TABLE scale_ids AS WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?) SELECT i FROM n`, size-1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO messages(id,kind,body,created,mode,object_ref,source_actor,source_follow,source_activity,activity_author,activity_version,original_expires)
 SELECT 'scale-message-'||n.i,m.kind,m.body,m.created,m.mode,m.object_ref,m.source_actor,m.source_follow,m.source_activity,m.activity_author,m.activity_version,m.original_expires
 FROM scale_ids n CROSS JOIN deliveries d CROSS JOIN messages m ON m.id=d.message_id WHERE d.id=?`, jobs[0].DeliveryID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'scale-delivery-'||n.i,'scale-message-'||n.i,d.recipient,d.recipient_follow,d.inbox,d.created,d.updated FROM scale_ids n CROSS JOIN deliveries d WHERE d.id=?`, jobs[0].DeliveryID); err != nil {
		t.Fatal(err)
	}
	if err := s.RecountCapacity(ctx); err != nil {
		t.Fatal(err)
	}
	return s, db
}

func TestReview9MaintenanceSourceScale(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, size := range []int{10000, 100000} {
		for _, shape := range []string{"original", "reference"} {
			t.Run(fmt.Sprintf("%d/%s", size, shape), func(t *testing.T) {
				s, db := review9ScaleLedger(t, size)
				if shape == "original" {
					if _, err := db.Exec("UPDATE messages SET mode='original',original_expires=unixepoch()+86400 WHERE source_actor='https://source.example/actor'"); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
				defer cancel()
				maintenanceDone, sinkDone := make(chan struct{}), make(chan struct{})
				sinkErrors := make(chan error, 1)
				// This sink isolates runner/expansion cost. It is explicitly not
				// HTTP or Redis evidence; those have separate E2E measurements.
				go func() {
					defer close(sinkDone)
					tick := time.NewTicker(100 * time.Millisecond)
					defer tick.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-tick.C:
						}
						rows, err := db.QueryContext(ctx, `SELECT d.id FROM messages m INDEXED BY messages_enqueue_kind
 CROSS JOIN deliveries d INDEXED BY deliveries_pending_message ON d.message_id=m.id
 WHERE m.kind='Undo' AND d.state IN ('pending','queued') LIMIT 1000`)
						if err != nil {
							if ctx.Err() == nil {
								sinkErrors <- err
							}
							return
						}
						var ids []string
						for rows.Next() {
							var id string
							if err = rows.Scan(&id); err != nil {
								break
							}
							ids = append(ids, id)
						}
						if err == nil {
							err = rows.Err()
						}
						rows.Close()
						if err == nil && len(ids) > 0 {
							encoded, _ := json.Marshal(ids)
							_, err = db.ExecContext(ctx, `UPDATE deliveries SET state='sent',updated=unixepoch() WHERE id IN (SELECT value FROM json_each(?)) AND state IN ('pending','queued')`, string(encoded))
						}
						if err != nil {
							if ctx.Err() == nil {
								sinkErrors <- err
							}
							return
						}
					}
				}()
				start := time.Now()
				if err := s.Undo(ctx, "https://source.example/scale-unfollow", "https://source.example/actor", "https://source.example/follow", "https://relay.example/actor"); err != nil {
					cancel()
					<-sinkDone
					t.Fatal(err)
				}
				admission := time.Since(start)
				start = time.Now()
				go func() { defer close(maintenanceDone); RunMaintenance(ctx, s, 30, 90) }()
				defer func() { cancel(); <-maintenanceDone; <-sinkDone }()
				nextLog := time.Now().Add(10 * time.Second)
				for {
					select {
					case err := <-sinkErrors:
						t.Fatal("synthetic Undo sink", err)
					default:
					}
					events, err := s.MembershipEvents(ctx)
					if err != nil || len(events) != 1 {
						t.Fatal("source audit", len(events), err)
					}
					if events[0].Completed {
						break
					}
					if time.Now().After(nextLog) {
						t.Logf("source_progress rows=%d shape=%s cancelled=%d elapsed_s=%.1f", size, shape, events[0].Cancelled, time.Since(start).Seconds())
						nextLog = time.Now().Add(10 * time.Second)
					}
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(200 * time.Millisecond):
					}
				}
				var undos, retained int
				if err := db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo'").Scan(&undos); err != nil {
					t.Fatal(err)
				}
				if err := db.QueryRow("SELECT count(*) FROM messages WHERE mode='original' AND source_actor='https://source.example/actor' AND length(body)>0").Scan(&retained); err != nil {
					t.Fatal(err)
				}
				want := 0
				if shape == "reference" {
					want = size
				}
				if undos != want || retained != 0 {
					t.Fatal("source cleanup lost work", undos, want, retained)
				}
				t.Logf("review9_source rows=%d shape=%s admission_ms=%.3f completion_ms=%.3f undos=%d retained_originals=%d sink=sqlite_fixture production_slo=false", size, shape, float64(admission.Microseconds())/1000, float64(time.Since(start).Microseconds())/1000, undos, retained)
			})
		}
	}
}

func TestReview9MaintenanceRecipientScale(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, size := range []int{10000, 100000, 1000000} {
		for _, mode := range []string{"api", "runner"} {
			t.Run(fmt.Sprintf("%d/%s", size, mode), func(t *testing.T) {
				s, db := review9ScaleLedger(t, size)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				start := time.Now()
				if err := s.Undo(ctx, "https://destination.example/scale-unfollow", "https://destination.example/actor", "https://destination.example/follow", "https://relay.example/actor"); err != nil {
					t.Fatal(err)
				}
				admission := time.Since(start)
				start = time.Now()
				var stopped chan struct{}
				if mode == "runner" {
					stopped = make(chan struct{})
					go func() { defer close(stopped); RunMaintenance(ctx, s, 30, 90) }()
					defer func() { cancel(); <-stopped }()
				}
				steps := 0
				nextLog := time.Now().Add(10 * time.Second)
				for {
					events, err := s.MembershipEvents(ctx)
					if err != nil || len(events) != 1 {
						t.Fatal("scale audit", len(events), err)
					}
					if events[0].Completed {
						break
					}
					if time.Now().After(nextLog) {
						t.Logf("runner_progress rows=%d mode=%s cancelled=%d elapsed_s=%.1f", size, mode, events[0].Cancelled, time.Since(start).Seconds())
						nextLog = time.Now().Add(10 * time.Second)
					}
					if mode == "api" {
						if err := s.AdvanceMembershipCancellations(ctx); err != nil {
							t.Fatal(err)
						}
						steps++
					} else {
						select {
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						case <-time.After(200 * time.Millisecond):
						}
					}
				}
				var remaining int
				if err := db.QueryRow(`SELECT count(*) FROM deliveries WHERE recipient='https://destination.example/actor' AND recipient_follow='https://destination.example/follow' AND state IN ('pending','queued')`).Scan(&remaining); err != nil || remaining != 0 {
					t.Fatal("scale unfinished work", remaining, err)
				}
				t.Logf("review9_membership rows=%d mode=%s admission_ms=%.3f completion_ms=%.3f api_steps=%d remaining=%d production_slo=false", size, mode, float64(admission.Microseconds())/1000, float64(time.Since(start).Microseconds())/1000, steps, remaining)
			})
		}
	}
}
