package relay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func review9AppNotes(t *testing.T, a *App, count int) {
	t.Helper()
	for n := 0; n < count; n++ {
		c := store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/window-create-%d", n), Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/window-note-%d", n), Mode: "reference", Public: true, Version: time.Now()}
		if err := a.Store.Ingest(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReview9ConnectionAndCircuitWaitKeepSlots(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	review9AppNotes(t, a, 8)
	a.Store.EnableEnqueueWindows()
	q := &fakeQueue{calls: map[string]int{}}
	if err := Pump(ctx, a.Store, q, 100); err != nil {
		t.Fatal(err)
	}
	if len(q.calls) != 4 {
		t.Fatal("initial destination window", len(q.calls))
	}
	jobs, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	a.busy["destination.example"] = 2
	for _, j := range jobs {
		if out := a.Deliver(ctx, j); out.Delay <= 0 || out.Err != nil {
			t.Fatal("connection wait", out)
		}
	}
	if err := pumpAt(ctx, a.Store, q, 100, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(q.calls) != 4 {
		t.Fatal("connection wait freed admission slots", len(q.calls))
	}
	a.busy["destination.example"] = 0
	a.circuits["destination.example"] = &circuit{failures: 5, until: time.Now().Add(time.Hour)}
	for _, j := range jobs {
		if out := a.Deliver(ctx, j); out.Delay <= 0 || out.Err != nil {
			t.Fatal("circuit wait", out)
		}
	}
	if err := pumpAt(ctx, a.Store, q, 100, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(q.calls) != 4 {
		t.Fatal("circuit wait freed admission slots", len(q.calls))
	}
}

func TestReview9StoppedDestinationsDoNotConsumeHealthyWindow(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	for n := 0; n < 16; n++ {
		host := fmt.Sprintf("stopped-%d.example", n)
		a.Allowed[host] = true
		if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: a.Base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
		a.circuits[host] = &circuit{failures: 5, until: time.Now().Add(time.Hour)}
	}
	initial, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range initial {
		if err := a.Store.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	review9AppNotes(t, a, 8)
	a.Store.EnableEnqueueWindows()
	posts := 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "destination.example" {
			t.Error("stopped destination reached HTTP")
		}
		posts++
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	q := &fakeQueue{calls: map[string]int{}}
	for n := 0; n < 2; n++ {
		if err := pumpAt(ctx, a.Store, q, 1000, time.Now().Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
		jobs, err := a.Store.Batch(ctx, "queued", time.Now().Unix(), 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if out := a.Deliver(ctx, j); out.Err != nil {
				t.Fatal(out.Err)
			}
		}
	}
	if posts != 8 {
		t.Fatal("sixteen stopped hosts starved healthy host", posts)
	}
}
