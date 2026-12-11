package relay

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func TestReview9ExpiryDoesNotLoseInflightSuccess(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	c := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/expiry-create", Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: "https://source.example/expiry-note", Mode: "original", Body: []byte(`{"type":"Create"}`), Signature: "fixture", Public: true, Version: time.Now()}
	if err := a.Store.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	a.Store.EnableEnqueueWindows()
	q := &fakeQueue{calls: map[string]int{}}
	if err := Pump(ctx, a.Store, q, 10); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("fixture queued delivery", len(jobs), err)
	}
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	a.HTTP = &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
		close(started)
		<-release
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	go func() { defer close(finished); a.Deliver(ctx, jobs[0]) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP did not begin")
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-finished
	}()
	// Advance the maintenance clock past both the lifetime and grace while
	// HTTP is still in flight; no seven-day wall-clock sleep is required.
	at := time.Now().Add(store.DeliveryLifetime + 2*time.Minute)
	for n := 0; n < 3; n++ {
		if _, err := a.Store.CleanupExpiredDeliveriesBatch(ctx, at, 100); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	<-finished
	stats, err := a.Store.AggregateLifecycle(ctx)
	if err != nil || stats["version_http_success"] != 1 {
		t.Fatal("maintenance discarded late HTTP success evidence", stats["version_http_success"], err)
	}
	d, err := a.Store.Delivery(ctx, jobs[0])
	if err != nil || d.State != "sent" {
		t.Fatal("in-flight success did not finish", d.State, err)
	}
}
