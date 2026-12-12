package store

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"path/filepath"
	"testing"
	"time"
)

func TestAcceptFailureStopsNormalDelivery(t *testing.T) {
	c := context.Background()
	s, e := Open(c, filepath.Join(t.TempDir(), "test.db"), "https://relay.example")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, h := range []string{"a.example", "b.example"} {
		u := "https://" + h
		m := Member{Actor: u + "/actor", Host: h, Inbox: u + "/inbox", FollowID: u + "/f", Target: "https://relay.example/actor"}
		if e = s.Subscribe(c, m, false); e != nil {
			t.Fatal(e)
		}
		if e = s.Approve(c, m.Actor); e != nil {
			t.Fatal(e)
		}
		jobs, e := s.Batch(c, "pending", time.Now().Unix(), 10)
		if e != nil || len(jobs) != 1 {
			t.Fatal(e, len(jobs))
		}
		state := "sent"
		if h == "b.example" {
			state = "dead"
		}
		if e = s.Finish(c, jobs[0], state, ""); e != nil {
			t.Fatal(e)
		}
		if e = s.Subscribe(c, m, false); e != nil {
			t.Fatal(e)
		}
		if e = s.Approve(c, m.Actor); e != nil {
			t.Fatal(e)
		}
	}
	jobs, e := s.Batch(c, "pending", time.Now().Unix(), 10)
	if e != nil {
		t.Fatal(e)
	}
	if len(jobs) != 0 {
		t.Fatal("replay queued Accept")
	}
	if e = s.Ingest(c, IncomingActivity{ID: "https://a.example/act/1", Actor: "https://a.example/u", Host: "a.example", Object: "https://a.example/n/1", Kind: "Create", Mode: "reference", Public: true, Version: time.Now(), CanonicalVerified: true}); e != nil {
		t.Fatal(e)
	}
	jobs, e = s.Batch(c, "pending", time.Now().Unix(), 10)
	if e != nil || len(jobs) != 0 {
		t.Fatal("normal deliveries after failed Accept", e, len(jobs))
	}
}

func finishFixtureAccepts(t testing.TB, s *Store) {
	t.Helper()
	ctx := context.Background()
	list, err := s.Members(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		id := Hash(s.base+"/activities/"+Hash("accept", m.FollowID), m.Actor, m.FollowID)
		if err := s.Finish(ctx, jobqueue.Job{DeliveryID: id}, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
}
func TestAcceptRetryAndGC(t *testing.T) {
	ctx := context.Background()
	s := lifecycleStore(t)
	m := Member{Actor: "https://new.example/actor", Inbox: "https://new.example/inbox", Host: "new.example", Target: s.base + "/actor", FollowID: "https://new.example/follow"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	j := jobs[0]
	check := func(status string, want int) {
		t.Helper()
		states, err := s.AcceptStates(ctx)
		if err != nil || states[m.Actor] != status {
			t.Fatal(err, states[m.Actor])
		}
		var n int
		if err = s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.recipient=? AND m.kind<>'Accept'", m.Actor).Scan(&n); err != nil || n != want {
			t.Fatal(err, n, want)
		}
	}
	post := func(id string) {
		t.Helper()
		c := incoming(id, "Create")
		c.Object += "/" + id
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	post("early")
	check("pending", 0)
	if err = s.Finish(ctx, j, "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		if err := s.Cleanup(ctx, time.Now().Add(40*24*time.Hour), 7, 30, 100); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	check("dead", 0)
	if err = s.RetryGeneration(ctx, j.DeliveryID, j.Generation); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(ctx, j, "sent", ""); err != nil {
		t.Fatal(err)
	}
	check("pending", 0)
	j.Generation++
	if ok, err := s.BeginAttempt(ctx, j); err != nil || !ok {
		t.Fatal(err, ok)
	}
	s.EndAttempt(j)
	if err = s.Finish(ctx, j, "sent", ""); err != nil {
		t.Fatal(err)
	}
	cleanup()
	check("sent", 0)
	post("fresh")
	check("sent", 1)
	if err = s.Undo(ctx, "https://new.example/undo", m.Actor, m.FollowID, m.Target); err != nil {
		t.Fatal(err)
	}
	m.FollowID += "/next"
	if err = s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(ctx, j, "sent", ""); err != nil {
		t.Fatal(err)
	}
	post("later")
	check("pending", 1)
	cleanup()
	if _, err = s.Delivery(ctx, j); err == nil {
		t.Fatal("old Accept pinned")
	}
}

func TestAcceptRecheckedAtWorkerAndRetry(t *testing.T) {
	ctx := context.Background()
	s := lifecycleStore(t)
	if err := s.Ingest(ctx, incoming("test", "Create")); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	j := jobs[0]
	d, err := s.Delivery(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE members SET accept_delivery_id=(SELECT accept_delivery_id FROM members WHERE host='source.example') WHERE actor=?", d.Recipient); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Eligible(ctx, d); ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.BeginAttempt(ctx, j); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err = s.Finish(ctx, j, "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryGeneration(ctx, j.DeliveryID, j.Generation); err == nil {
		t.Fatal("retry allowed")
	}
	if err = s.Ingest(ctx, incoming("delete", "Delete")); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("undo unavailable", err, len(jobs))
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	s.EndAttempt(jobs[0])
}
