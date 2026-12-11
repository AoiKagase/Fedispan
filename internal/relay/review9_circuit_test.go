package relay

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func TestReview9CircuitProbeReleasedAfterAttemptFailure(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "attempt.db")
	s, err := store.Open(ctx, path, a.Base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	a.Store = s
	for _, host := range []string{"source.example", "destination.example"} {
		if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: a.Base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	c := store.IncomingActivity{ID: "https://source.example/create", Actor: "https://source.example/author", Host: "source.example", Kind: "Create", Object: "https://source.example/note", Mode: "original", Body: []byte(`{"type":"Create"}`), Signature: "fixture", Public: true, Version: time.Now(), CanonicalVerified: true}
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("fixture delivery", len(jobs), err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TRIGGER reject_attempt BEFORE INSERT ON delivery_versions BEGIN SELECT RAISE(ABORT,'fixture attempt failure'); END`); err != nil {
		t.Fatal(err)
	}
	posts := 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(*http.Request) (*http.Response, error) {
		posts++
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	a.circuits["destination.example"] = &circuit{failures: 5, until: time.Now().Add(-time.Second)}
	if out := a.Deliver(ctx, jobs[0]); out.Err == nil || posts != 0 {
		t.Fatal("fixture did not fail before HTTP", out, posts)
	}
	if delay, _ := a.circuitPermit("destination.example", time.Now()); delay > 0 {
		t.Fatal("failed BeginAttempt leaked destination probe")
	}
}

func TestReview9CircuitLeaseRejectsStaleReleaseAndResult(t *testing.T) {
	a := New(nil, "https://relay.example", nil, nil, false)
	at := time.Now()
	const host = "destination.example"
	a.circuits[host] = &circuit{failures: 5, until: at.Add(-time.Second)}
	_, old := a.circuitPermit(host, at)
	a.releaseCircuitProbe(host, old)
	_, current := a.circuitPermit(host, at)
	if old == 0 || current == 0 || old == current {
		t.Fatal("probe lease was reused")
	}
	a.releaseCircuitProbe(host, old)
	for _, failed := range []bool{false, true} {
		a.circuitResult(host, failed, old, at, at)
		if delay, _ := a.circuitPermit(host, at); delay <= 0 {
			t.Fatal("stale request released current probe", failed)
		}
	}
	a.releaseCircuitProbe(host, current)
	if delay, lease := a.circuitPermit(host, at); delay != 0 || lease == 0 {
		t.Fatal("matching release did not permit another probe", delay, lease)
	}
}
