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

func TestReviewWorkerDefersUpdateUntilCreateTerminates(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	c := store.IncomingActivity{ID: "https://source.example/create", Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: "https://source.example/n", Mode: "original", Public: true, Body: []byte(`{"type":"Create"}`), Signature: "rsa2017", Version: time.Now()}
	if err := a.Store.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	u := c
	u.ID = "https://source.example/update"
	u.Kind = "Update"
	u.Body = []byte(`{"type":"Update"}`)
	u.Version = c.Version.Add(time.Second)
	if err := a.Store.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	posts := 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
		posts++
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Update" {
			found = true
			out := a.Deliver(ctx, j)
			if out.Delay <= 0 || out.Err != nil || posts != 0 {
				t.Fatalf("Update overtook Create: outcome=%+v posts=%d", out, posts)
			}
		}
	}
	if !found {
		t.Fatal("no Update delivery")
	}
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Create" {
			if err = a.Store.Finish(ctx, j, "dead", "terminal"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Update" {
			out := a.Deliver(ctx, j)
			if out.Err != nil || out.Delay != 0 || posts != 1 {
				t.Fatalf("terminal predecessor stalled Update: %+v posts=%d", out, posts)
			}
		}
	}
}
