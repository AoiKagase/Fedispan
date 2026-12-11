package relay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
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

func TestReview9OrderingWaitDoesNotRetainConnectionWindow(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	for n := 0; n < 4; n++ {
		c := store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/ordered-create-%d", n), Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/ordered-note-%d", n), Mode: "original", Body: []byte(`{"type":"Create"}`), Signature: "fixture", Public: true, Version: time.Now()}
		if err := a.Store.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
		c.ID = fmt.Sprintf("https://source.example/ordered-update-%d", n)
		c.Kind, c.Body, c.Version = "Update", []byte(`{"type":"Update"}`), c.Version.Add(time.Second)
		if err := a.Store.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	a.Store.EnableEnqueueWindows()
	var updates []jobqueue.Job
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Create" {
			if err := a.Store.Transition(ctx, j, "pending", "queued", ""); err != nil {
				t.Fatal(err)
			}
			if ok, err := a.Store.BeginAttempt(ctx, j); err != nil || !ok {
				t.Fatal(ok, err)
			}
			a.Store.EndAttempt(j) // Failed/unknown HTTP leaves SQLite queued.
		} else if d.Kind == "Update" {
			if _, ok, err := a.Store.ReserveEnqueue(ctx, j); err != nil || !ok {
				t.Fatal("Update reservation", ok, err)
			}
			updates = append(updates, j)
		}
	}
	if len(updates) != 4 {
		t.Fatal("fixture Update count", len(updates))
	}
	a.busy["destination.example"] = 2
	for _, j := range updates {
		if out := a.Deliver(ctx, j); out.Delay <= 0 || out.Err != nil {
			t.Fatal("ordered Update did not wait", out)
		}
	}
	a.busy["destination.example"] = 0
	review9DeliverUnrelatedPostAndDelete(t, a)
}

func review9DeliverUnrelatedPostAndDelete(t *testing.T, a *App) {
	t.Helper()
	ctx := context.Background()
	review9AppNotes(t, a, 1)
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	posts := 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
		posts++
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.ObjectRef == "https://source.example/window-note-0" {
			if _, ok, err := a.Store.ReserveEnqueue(ctx, j); err != nil || !ok {
				t.Fatal("four predecessor waits blocked an unrelated post", ok, err)
			}
			if out := a.Deliver(ctx, j); out.Err != nil || out.Delay != 0 {
				t.Fatal("unrelated post did not deliver", out)
			}
		}
	}
	if posts != 1 {
		t.Fatal("unrelated post count", posts)
	}
	del := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/window-delete", Actor: "https://source.example/author", Host: "source.example", Kind: "Delete", Object: "https://source.example/window-note-0", Mode: "original", Body: []byte(`{"type":"Delete"}`), Signature: "fixture", Public: true}
	if err := a.Store.Ingest(ctx, del); err != nil {
		t.Fatal(err)
	}
	jobs, err = a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Delete" {
			found = true
			if _, ok, err := a.Store.ReserveEnqueue(ctx, j); err != nil || !ok {
				t.Fatal("control window blocked Delete", ok, err)
			}
			if out := a.Deliver(ctx, j); out.Err != nil || out.Delay != 0 {
				t.Fatal("Delete did not deliver", out)
			}
		}
	}
	if !found || posts != 2 {
		t.Fatal("failed Create/Updates blocked Delete", found, posts)
	}
}

func TestReview9SingleFailedCreateAndFourUpdatesKeepOtherWorkLive(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	c := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/failed-create", Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: "https://source.example/failed-note", Mode: "original", Body: []byte(`{"type":"Create"}`), Signature: "fixture", Public: true, Version: time.Now()}
	if err := a.Store.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("failed Create fixture", len(jobs), err)
	}
	if err := a.Store.Transition(ctx, jobs[0], "pending", "queued", ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.Store.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	a.Store.EndAttempt(jobs[0])
	for n := 1; n <= 4; n++ {
		u := c
		u.ID, u.Kind, u.Body, u.Version = fmt.Sprintf("https://source.example/failed-update-%d", n), "Update", []byte(`{"type":"Update"}`), c.Version.Add(time.Duration(n)*time.Second)
		if err := a.Store.Ingest(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err = a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) == 0 || len(jobs) > 4 {
		t.Fatal("Update fixture", len(jobs), err)
	}
	a.Store.EnableEnqueueWindows()
	for _, j := range jobs {
		if _, ok, err := a.Store.ReserveEnqueue(ctx, j); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	a.busy["destination.example"] = 2
	for _, j := range jobs {
		if out := a.Deliver(ctx, j); out.Err != nil {
			t.Fatal(out.Err)
		}
	}
	a.busy["destination.example"] = 0
	review9DeliverUnrelatedPostAndDelete(t, a)
}

func TestReview9LineageWaitReleasesSlot(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	review9AppNotes(t, a, 5)
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 5 {
		t.Fatal(len(jobs), err)
	}
	a.Store.EnableEnqueueWindows()
	for _, j := range jobs[:4] {
		if _, ok, err := a.Store.ReserveEnqueue(ctx, j); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	d, err := a.Store.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	lineage := store.Hash(d.ObjectRef, d.Recipient)
	if !a.acquireLineage(lineage) {
		t.Fatal("fixture lineage already held")
	}
	defer a.releaseLineage(lineage)
	if out := a.Deliver(ctx, jobs[0]); out.Delay <= 0 || out.Err != nil {
		t.Fatal("lineage did not defer", out)
	}
	if _, ok, err := a.Store.ReserveEnqueue(ctx, jobs[4]); err != nil || !ok {
		t.Fatal("lineage wait retained slot", ok, err)
	}
}
