package mkqadapter

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/relay"
	"example.com/fedispan/internal/store"
)

type mutualTransport func(*http.Request) (*http.Response, error)

func (f mutualTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Exercise the real worker against a replacement empty Redis after SQLite
// recorded a queued Follow. Only the remote HTTPS peer is simulated.
func TestMutualRedisReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	openQueue := func() *Adapter {
		a, e := Open(ctx, disposableRedis(t, ctx), "", "fedispan-mutual", 1)
		check(e)
		return a
	}
	first := openQueue()
	defer first.Close()
	const base = "https://relay.example"
	path := filepath.Join(t.TempDir(), "relay.db")
	s, e := store.Open(ctx, path, base)
	check(e)
	defer s.Close()
	s.EnableEnqueueWindows()
	m := store.Member{Actor: "https://peer.example/actor", Host: "peer.example", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/f", Target: base + "/actor"}
	check(s.SubscribeMutual(ctx, m, "mutual_server"))
	check(s.MutualAction(ctx, "approve", m, "mutual_server", ""))
	jobs, e := s.Batch(ctx, "pending", time.Now().Unix(), 8)
	check(e)
	if len(jobs) != 1 {
		t.Fatal("expected Accept only")
	}
	check(s.Finish(ctx, jobs[0], "sent", ""))
	check(relay.Pump(ctx, s, first, 8))
	jobs, e = s.Batch(ctx, "queued", time.Now().Unix(), 8)
	check(e)
	if len(jobs) != 1 {
		t.Fatal("missing queued reverse Follow")
	}
	j := jobs[0]
	if st, e := first.Inspect(ctx, j); e != nil || st != jobqueue.Pending {
		t.Fatal("first queue", st, e)
	}
	states, e := s.MutualStates(ctx)
	check(e)
	reverse := states[m.Actor].ReverseID
	check(s.Close())
	// Advance past the queue reconciliation grace period without sleeping.
	db, e := sql.Open("sqlite", path)
	check(e)
	_, e = db.Exec("UPDATE deliveries SET updated=updated-90 WHERE id=?", j.DeliveryID)
	check(e)
	check(db.Close())
	second := openQueue()
	defer second.Close()
	restored, e := store.Open(ctx, path, base)
	check(e)
	defer restored.Close()
	restored.EnableEnqueueWindows()
	check(relay.Reconcile(ctx, restored, second, 8))
	check(relay.Pump(ctx, restored, second, 8))
	if st, e := second.Inspect(ctx, j); e != nil || st != jobqueue.Pending {
		t.Fatal("replacement queue", st, e)
	}
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	check(e)
	app := relay.New(restored, base, key, map[string]bool{m.Host: true}, false)
	posts := make(chan bool, 4)
	app.DeliveryHTTP = &http.Client{Transport: mutualTransport(func(r *http.Request) (*http.Response, error) {
		var body struct{ ID, Type, Actor, Object string }
		ok := r.Method == "POST" && r.URL.String() == m.Inbox && r.Header.Get("Signature") != "" && json.NewDecoder(r.Body).Decode(&body) == nil && body.ID == reverse && body.Type == "Follow" && body.Actor == base+"/actor" && body.Object == m.Actor
		select {
		case posts <- ok:
		default:
			t.Error("unexpected POST volume")
		}
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	w, e := second.Start(1, app.Deliver)
	check(e)
	defer func() {
		stop, end := context.WithTimeout(context.Background(), 3*time.Second)
		defer end()
		_ = w.Stop(stop)
	}()
	for {
		states, e = restored.MutualStates(ctx)
		check(e)
		if states[m.Actor].FollowState == "sent" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("delivery timed out", states[m.Actor].Phase)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if states[m.Actor].Phase != "awaiting" || len(posts) != 1 || !<-posts {
		t.Fatal("unexpected Follow or early acceptance")
	}
	check(restored.RespondMutual(ctx, "https://peer.example/accept", m.Actor, m.Inbox, "Accept", reverse))
	states, e = restored.MutualStates(ctx)
	check(e)
	if states[m.Actor].Phase != "accepted" {
		t.Fatal("reverse response not applied")
	}
}
