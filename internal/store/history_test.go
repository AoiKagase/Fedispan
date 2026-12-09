package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestDeliveryHistorySurvivesRetry(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err := s.Subscribe(ctx, Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Publish(ctx, "https://source.example/create", "https://source.example/author", "source.example", "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	j := jobs[0]
	if err := s.Finish(ctx, j, "dead", "HTTP 410"); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(ctx, j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	h, err := s.DeliveryHistory(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, hour := range h {
		failed += hour.Failed
	}
	if failed != 1 {
		t.Fatal("retry rewrote history", failed)
	}
}
