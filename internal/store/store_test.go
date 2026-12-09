package store

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func TestOutboxLifecycle(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fedispan.sqlite3")
	s, e := Open(ctx, path, "https://relay.example")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, h := range []string{"a.example", "b.example", "c.example"} {
		m := Member{Actor: "https://" + h + "/actor", Host: h, Inbox: "https://" + h + "/inbox", FollowID: "https://" + h + "/follow/1", Target: "https://relay.example/actor"}
		if e = s.Subscribe(ctx, m, true); e != nil {
			t.Fatal(e)
		}
		if e = s.Subscribe(ctx, m, true); e != nil {
			t.Fatal("duplicate follow", e)
		}
	}
	jobs, e := s.Batch(ctx, "pending", time.Now().Unix(), 100)
	if e != nil || len(jobs) != 3 {
		t.Fatalf("follow jobs %d %v", len(jobs), e)
	}
	for _, j := range jobs {
		if e = s.Finish(ctx, j, "sent", ""); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 2; i++ {
		if e = s.Publish(ctx, "https://a.example/act/1", "https://a.example/u", "a.example", "https://a.example/n/1"); e != nil {
			t.Fatal(e)
		}
	}
	jobs, e = s.Batch(ctx, "pending", time.Now().Unix(), 100)
	if e != nil || len(jobs) != 2 {
		t.Fatalf("publish jobs %d %v", len(jobs), e)
	}
	j := jobs[0]
	d, e := s.Delivery(ctx, j)
	if e != nil {
		t.Fatal(e)
	}
	if d.Recipient == "https://a.example/actor" {
		t.Fatal("echo")
	}
	if e = s.Finish(ctx, j, "sent", ""); e != nil {
		t.Fatal(e)
	}
	if e = s.Transition(ctx, j, "pending", "queued", ""); e != nil {
		t.Fatal(e)
	}
	d, e = s.Delivery(ctx, j)
	if e != nil || d.State != "sent" {
		t.Fatal("late ack overwrote completion", d, e)
	}
	j = jobs[1]
	if e = s.Finish(ctx, j, "dead", "test"); e != nil {
		t.Fatal(e)
	}
	if e = s.Retry(ctx, j.DeliveryID); e != nil {
		t.Fatal(e)
	}
	newJob := jobqueue.Job{DeliveryID: j.DeliveryID, Generation: 1}
	if _, e = s.Delivery(ctx, newJob); e != nil {
		t.Fatal(e)
	}
	if e = s.Finish(ctx, j, "sent", ""); e != nil {
		t.Fatal(e)
	}
	d, e = s.Delivery(ctx, newJob)
	if e != nil || d.State != "pending" {
		t.Fatal("old generation overwrote retry", d, e)
	}
	if e = s.Suspend(ctx, d.Recipient); e != nil {
		t.Fatal(e)
	}
	ok, e := s.Eligible(ctx, d)
	if e != nil || ok {
		t.Fatal("suspended delivery eligible", e)
	}
}
