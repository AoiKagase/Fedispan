package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReview4PendingQueryUsesPriorityIndexes(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+pendingBatchSQL, now(), now(), "[]", 64, now(), now(), 64, 48, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, index := range []string{"messages_enqueue_kind", "deliveries_message", "deliveries_state_updated"} {
		if !strings.Contains(plan, index) {
			t.Fatal("priority query lost supporting index", index, plan)
		}
	}
}

func TestReview4EnqueueBackoffSurvivesRestart(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Ingest(ctx, incoming("create", "Create")); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err = s.DeferEnqueue(ctx, jobs[0], errors.New("response lost")); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Batch(ctx, "pending", now(), 1)
	if err != nil || len(pending) != 0 {
		t.Fatal("failed head immediately retried", pending, err)
	}
	path, base := s.path, s.base
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	pending, err = restored.Batch(ctx, "pending", now(), 1)
	if err != nil || len(pending) != 0 {
		t.Fatal("backoff lost on restart", pending, err)
	}
	pending, err = restored.Batch(ctx, "pending", time.Now().Add(time.Hour).Unix(), 1)
	if err != nil || len(pending) != 1 {
		t.Fatal("job lost after backoff", pending, err)
	}
}
