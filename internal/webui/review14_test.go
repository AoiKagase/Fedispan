package webui

import (
	"example.com/fedispan/internal/store"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestReview14Sampling(t *testing.T) {
	ctx := t.Context()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "sample.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v := &server{s: s}
	for _, host := range []string{"source.example", "destination.example"} {
		base := "https://" + host
		if err := s.Subscribe(ctx, store.Member{Actor: base + "/actor", Host: host, Inbox: base + "/inbox", FollowID: base + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 3)
	if err != nil || len(jobs) != 2 {
		t.Fatal(err, len(jobs))
	}
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 100 {
		id := fmt.Sprintf("https://source.example/p-%d", i)
		actor := "https://source.example/user"
		if err := s.Ingest(ctx, store.IncomingActivity{CanonicalVerified: true, ID: id, Actor: actor, Author: actor, Host: "source.example", Kind: "Create", Object: id + "-note", Mode: "reference", Public: true, Version: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 101)
	if err != nil || len(jobs) != 100 {
		t.Fatal(err, len(jobs))
	}
	var durations [2][]time.Duration
	for i, j := range jobs {
		done := make(chan error, 1)
		if i%2 == 1 {
			// Force a cold sample without a wall-clock sleep.
			v.ledgerAt = v.ledgerAt.Add(-2 * ledgerCacheTTL)
			go func() {
				previous := v.ledger.observed
				data, err := v.ledgerSnapshot(ctx)
				if err == nil && !data.observed.After(previous) {
					err = fmt.Errorf("stale sample")
				}
				done <- err
			}()
		}
		start := time.Now()
		ok, err := s.BeginAttempt(ctx, j)
		if err == nil && ok {
			err = s.Finish(ctx, j, "sent", "")
		}
		durations[i%2] = append(durations[i%2], time.Since(start))
		if i%2 == 1 {
			if e := <-done; e != nil {
				t.Fatal(e)
			}
		}
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	for i, d := range durations {
		slices.Sort(d)
		t.Log("cold sample", i == 1, "ledger p95", d[47])
	}
}
