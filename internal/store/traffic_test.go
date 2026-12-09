package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestParticipantTrafficAndErrorsUseConnectionDirections(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		m := Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://fedispan.example/actor"}
		if err := s.Subscribe(ctx, m, true); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPublicListing(ctx, m.Actor, true); err != nil {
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
	if err := s.Finish(ctx, jobs[0], "dead", "HTTP 410"); err != nil {
		t.Fatal(err)
	}
	traffic, err := s.SourceHistory(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range traffic {
		switch p.Host {
		case "source.example":
			if p.Errors != 0 || p.ReceivedTotal != 2 || p.Total != 1 {
				t.Errorf("origin must not inherit destination error: %+v", p)
			}
		case "destination.example":
			if p.Errors != 1 || p.ReceivedTotal != 1 || p.Total != 1 {
				t.Errorf("destination traffic/error incorrect: %+v", p)
			}
		}
	}
}
