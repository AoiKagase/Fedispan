package webui

import (
	"context"
	"path/filepath"
	"testing"

	"example.com/fedispan/internal/store"
)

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
