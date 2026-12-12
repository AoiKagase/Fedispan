package webui

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func TestConcurrentScrapesDoNotWaitForLedgerSampler(t *testing.T) {
	v := &server{}
	v.ledgerMu.Lock()
	defer v.ledgerMu.Unlock()
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			v.metrics(w, httptest.NewRequest("GET", "/admin/metrics", nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), "fedispan_ledger_sample_success 0") {
				t.Error("busy sampler stopped lightweight metrics")
			}
		}()
	}
	wg.Wait()
	if time.Since(start) > time.Second {
		t.Fatal("scrapes accumulated behind sampler")
	}
}

func TestBusyLedgerSamplerRetainsSuccessfulObservation(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v := &server{s: s}
	first, err := v.ledgerSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v.ledgerMu.Lock()
	defer v.ledgerMu.Unlock()
	last, err := v.ledgerSnapshot(ctx)
	if err == nil || last.observed.IsZero() || !last.observed.Equal(first.observed) || last.stats == nil {
		t.Fatal("busy sampler discarded last successful observation", err)
	}
}

func TestMetricsSurviveLedgerFailure(t *testing.T) {
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	v := &server{s: s}
	w := httptest.NewRecorder()
	v.metrics(w, httptest.NewRequest("GET", "/admin/metrics", nil))
	if w.Code != 200 {
		t.Fatalf("lightweight metrics unavailable: %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "fedispan_ledger_sample_success 0") {
		t.Fatal("missing explicit collection failure")
	}
	if strings.Contains(w.Body.String(), "fedispan_deliveries{state=") {
		t.Fatal("missing sample reported as zero deliveries")
	}
}

func TestLedgerFailureRetainsLastSuccessfulObservation(t *testing.T) {
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	v := &server{s: s}
	first, err := v.ledgerSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	v.ledgerAt = v.ledgerAt.Add(-2 * ledgerCacheTTL)
	last, err := v.ledgerSnapshot(context.Background())
	if err == nil || !last.observed.Equal(first.observed) {
		t.Fatal("failure discarded observation or concealed error", err)
	}
}

func TestPublicSnapshotRevocationAndFailureBackoff(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/follow", Target: "https://relay.example/actor"}
	if err = s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPublicListing(ctx, m.Actor, true); err != nil {
		t.Fatal(err)
	}
	v := &server{s: s, allowed: map[string]bool{"source.example": true}}
	data, err := v.snapshot(ctx)
	if err != nil || len(data.Participants) != 1 {
		t.Fatal("missing participant", err)
	}
	if err = s.SetPublicListing(ctx, m.Actor, false); err != nil {
		t.Fatal(err)
	}
	data, err = v.snapshot(ctx)
	if err != nil || len(data.Participants) != 0 {
		t.Fatal("withdrawn consent remained cached", err)
	}
	s.Close()
	v.cachedAt = time.Time{}
	if _, err = v.snapshot(ctx); err == nil {
		t.Fatal("closed ledger accepted")
	}
	at := v.cachedAt
	v.s = nil // A failure-cache hit must not query SQLite again.
	if _, err = v.snapshot(ctx); err == nil || !v.cachedAt.Equal(at) {
		t.Fatal("failure backoff lost", err)
	}
}

func TestAdministrationLedgerSampleIsSharedAndBounded(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	v := &server{s: s}
	first, err := v.ledgerSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.observed.IsZero() {
		t.Fatal("sample has no observation time")
	}
	// A completed sample is reused by concurrent scrapes and the overview,
	// rather than issuing SQL again. Closing the database proves reuse.
	s.Close()
	second, err := v.ledgerSnapshot(ctx)
	if err != nil || !second.observed.Equal(first.observed) {
		t.Fatal("sample was queried again", err)
	}
	v.ledgerAt = v.ledgerAt.Add(-2 * ledgerCacheTTL)
	if _, err = v.ledgerSnapshot(ctx); err == nil {
		t.Fatal("expired sample concealed unavailable ledger")
	}
	if _, err = v.ledgerSnapshot(ctx); err == nil {
		t.Fatal("cached failure reported healthy")
	}
}

func TestLedgerCacheHonorsCanceledCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	v := &server{}
	if _, err := v.ledgerSnapshot(ctx); err != context.Canceled {
		t.Fatal("canceled caller entered SQL", err)
	}
}
