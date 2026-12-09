package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMissingQueueSamplesRemainUnknown(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Now()
	h, err := s.DeliveryHistory(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	if h[23].Pending != nil || h[23].Queued != nil {
		t.Fatal("missing measurements reported as zero")
	}
	if err := s.SampleQueue(ctx, at); err != nil {
		t.Fatal(err)
	}
	h, err = s.DeliveryHistory(ctx, at)
	if err != nil || h[23].Pending == nil || *h[23].Pending != 0 || h[22].Pending != nil {
		t.Fatal("sampled zero and unknown were conflated", err)
	}
}
