package relay

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

// A broken diagnostic table must not gate mandatory retention work.
func TestRetentionSurvivesQueueSampleFailure(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	s, err := store.Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_sample BEFORE INSERT ON queue_samples BEGIN SELECT RAISE(ABORT,'fixture sample failure'); END; INSERT INTO receipts(id,actor,kind,created) VALUES('fixture-old','https://actor.example/actor','Accept',1)`); err != nil {
		t.Fatal(err)
	}
	if err = s.SampleQueue(ctx, time.Now()); err == nil {
		t.Fatal("sample fault not installed")
	}
	if err = retentionCycle(ctx, s, 7, 30); err == nil {
		t.Fatal("sample error concealed")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM receipts WHERE id='fixture-old'").Scan(&count); err != nil || count != 0 {
		t.Fatal("sample failure skipped cleanup", count, err)
	}
}

type blockedMaintenanceQueue struct{ started, released chan struct{} }

func (q *blockedMaintenanceQueue) EnqueueBatch(ctx context.Context, jobs []jobqueue.Job) []jobqueue.Result {
	select {
	case <-q.started:
	default:
		close(q.started)
	}
	<-ctx.Done()
	close(q.released)
	results := make([]jobqueue.Result, len(jobs))
	for i, j := range jobs {
		results[i] = jobqueue.Result{Job: j, Err: ctx.Err()}
	}
	return results
}
func (q *blockedMaintenanceQueue) Inspect(context.Context, jobqueue.Job) (jobqueue.Status, error) {
	return jobqueue.Missing, nil
}

func TestLocalMaintenanceAdvancesDuringBlockedRedisCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err = s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	for n := 0; n < 70; n++ {
		if err = s.Ingest(ctx, store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/create/%d", n), Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/n/%d", n), Mode: "reference", Public: true, Version: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Ingest(ctx, store.IncomingActivity{ID: "https://source.example/delete-actor", Actor: "https://source.example/alice", Author: "https://source.example/alice", Object: "https://source.example/alice", Host: "source.example", Kind: "Delete", Mode: "reference"}); err != nil {
		t.Fatal(err)
	}
	q := &blockedMaintenanceQueue{started: make(chan struct{}), released: make(chan struct{})}
	pumpDone, localDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(pumpDone); RunOutbox(ctx, s, q, q, 16) }()
	go func() { defer close(localDone); RunMaintenance(ctx, s, 7, 30) }()
	defer func() {
		cancel()
		for _, done := range []chan struct{}{pumpDone, localDone} {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("maintenance shutdown did not finish")
			}
		}
	}()
	select {
	case <-q.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Redis boundary not reached")
	}
	deadline := time.After(10 * time.Second)
	for {
		stats, err := s.AggregateLifecycle(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats["actor_cancellation_pending"] == 0 {
			select {
			case <-q.released:
				t.Fatal("Redis completed before cancellation maintenance")
			default:
			}
			return
		}
		select {
		case <-deadline:
			t.Fatal("Redis call blocked local cancellation")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
