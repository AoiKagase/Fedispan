package relay

import (
	"context"
	"database/sql"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
	"fmt"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

type fakeQueue struct {
	fail   bool
	calls  map[string]int
	status jobqueue.Status
}

func (f *fakeQueue) EnqueueBatch(ctx context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	return jobqueue.Sequential(ctx, jobs, func(_ context.Context, j jobqueue.Job) error {
		f.calls[j.ID()]++
		if f.fail && len(f.calls) == 2 {
			return errors.New("simulated network outage after send")
		}
		return nil
	})
}
func (f *fakeQueue) Inspect(context.Context, jobqueue.Job) (jobqueue.Status, error) {
	return f.status, nil
}
func TestPartialBatchRecovery(t *testing.T) {
	ctx := context.Background()
	s, e := store.Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://relay.example")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, h := range []string{"a.example", "b.example", "c.example"} {
		if e = s.Subscribe(ctx, store.Member{Actor: "https://" + h + "/actor", Host: h, Inbox: "https://" + h + "/inbox", FollowID: "https://" + h + "/follow/1", Target: "https://relay.example/actor"}, true); e != nil {
			t.Fatal(e)
		}
	}
	q := &fakeQueue{fail: true, calls: map[string]int{}}
	if Pump(ctx, s, q, 10) == nil {
		t.Fatal("expected ambiguous failure")
	}
	m, e := s.Stats(ctx)
	if e != nil || m["queued"] != 1 || m["pending"] != 2 {
		t.Fatalf("%v %v", m, e)
	}
	q.fail = false
	if e = pumpAt(ctx, s, q, 10, time.Now().Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	m, e = s.Stats(ctx)
	if e != nil || m["queued"] != 3 {
		t.Fatal(m, e)
	}
	jobs, e := s.Batch(ctx, "queued", time.Now().Unix(), 10)
	if e != nil || len(jobs) != 3 {
		t.Fatal(jobs, e)
	}
	retryCount := 0
	for _, n := range q.calls {
		if n == 2 {
			retryCount++
		}
	}
	if retryCount != 1 {
		t.Fatal("ambiguous retry must preserve job ID", q.calls)
	}
}

func TestActorCancellationMaintenanceSurvivesRedisOutage(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "maintenance.sqlite"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err = s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, jobErr := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if jobErr != nil || len(jobs) == 0 {
		t.Fatal("accept fixture", jobErr)
	}
	for _, job := range jobs {
		if err := s.Finish(ctx, job, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 70; i++ {
		c := store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/create/%d", i), Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/note/%d", i), Mode: "reference", Public: true, Version: time.Now()}
		if err = s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	d := store.IncomingActivity{ID: "https://source.example/delete-actor", Actor: "https://source.example/alice", Author: "https://source.example/alice", Object: "https://source.example/alice", Host: "source.example", Kind: "Delete", Mode: "reference"}
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	q := unavailableActorQueue{}
	for n := 0; n < 40; n++ {
		if err := localMaintenanceCycle(ctx, s); err != nil {
			t.Fatal(err)
		}
		_ = outboxCycle(ctx, s, q, q, 16, false)
		stats, err := s.AggregateLifecycle(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats["actor_cancellation_pending"] == 0 {
			states, err := s.Stats(ctx)
			if err != nil || states["cancelled"] < 70 {
				t.Fatal("intent skipped physical cleanup", states, err)
			}
			return
		}
	}
	t.Fatal("Redis outage prevented local cancellation maintenance")
}

type unavailableActorQueue struct{}

func (unavailableActorQueue) EnqueueBatch(ctx context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	return jobqueue.Sequential(ctx, jobs, func(context.Context, jobqueue.Job) error { return errors.New("fixture Redis outage") })
}
func (unavailableActorQueue) Inspect(context.Context, jobqueue.Job) (jobqueue.Status, error) {
	return jobqueue.Missing, errors.New("fixture Redis outage")
}

func TestActorCancellationFailureDoesNotStopOutbox(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "maintenance-error.sqlite")
	s, err := store.Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err = s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, jobErr := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if jobErr != nil || len(jobs) == 0 {
		t.Fatal("accept fixture", jobErr)
	}
	for _, job := range jobs {
		if err := s.Finish(ctx, job, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 65; i++ {
		if err = s.Ingest(ctx, store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/create/%d", i), Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/n/%d", i), Mode: "reference", Public: true, Version: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	d := store.IncomingActivity{ID: "https://source.example/delete", Actor: "https://source.example/alice", Author: "https://source.example/alice", Object: "https://source.example/alice", Host: "source.example", Kind: "Delete", Mode: "reference"}
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(ctx, "https://source.example/other-create", "https://source.example/bob", "source.example", "https://source.example/other-note"); err != nil {
		t.Fatal(err)
	}
	fixture, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	if _, err = fixture.Exec("CREATE TRIGGER reject_undo_fixture BEFORE INSERT ON messages WHEN NEW.kind='Undo' BEGIN SELECT RAISE(ABORT,'fixture expansion failure'); END"); err != nil {
		t.Fatal(err)
	}
	q := &fakeQueue{calls: map[string]int{}}
	if err := localMaintenanceCycle(ctx, s); err == nil {
		t.Fatal("fixture maintenance error lost")
	}
	if err = outboxCycle(ctx, s, q, q, 16, false); err != nil {
		t.Fatal("maintenance error stopped normal outbox", err)
	}
	if len(q.calls) == 0 {
		t.Fatal("normal enqueue was starved")
	}
}
