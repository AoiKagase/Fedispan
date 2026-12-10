package relay

import (
	"context"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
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
