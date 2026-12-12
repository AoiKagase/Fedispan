package relay

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

func TestReview12RetryAfter(t *testing.T) {
	now := time.Unix(1234567890, 0).UTC()
	for value, want := range map[string]time.Duration{
		"": 0, "0": time.Second, " 120\t": 120 * time.Second, "28801": 8 * time.Hour,
		"0002": 2 * time.Second, "+3": 0, "-1": 0, "3s": 0, "1.5": 0, "1, 60": 0,
		"999999999999999999999999999":                     8 * time.Hour,
		now.Add(90 * time.Second).Format(http.TimeFormat): 90 * time.Second,
		now.Add(-time.Second).Format(http.TimeFormat):     0,
		now.Add(30 * time.Hour).Format(http.TimeFormat):   8 * time.Hour,
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("%q got %v want %v", value, got, want)
		}
	}
}

// Check the wire image without reusing the relay signature parser.
func checkReview12POST(t *testing.T, r *http.Request, key *rsa.PublicKey) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if r.Method != "POST" || r.URL.Scheme != "https" || r.Host != r.URL.Host || r.Header.Get("Digest") != "SHA-256="+base64.StdEncoding.EncodeToString(sum[:]) {
		t.Fatal("invalid request or digest")
	}
	signed := "(request-target): post " + r.URL.RequestURI() + "\nhost: " + r.Host + "\ndate: " + r.Header.Get("Date") + "\ndigest: " + r.Header.Get("Digest")
	hash := sha256.Sum256([]byte(signed))
	prefix := `keyId="https://relay.example/actor#main-key",algorithm="rsa-sha256",headers="(request-target) host date digest",signature="`
	value, ok := strings.CutPrefix(r.Header.Get("Signature"), prefix)
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(value, `"`))
	if !ok || err != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, hash[:], sig) != nil {
		t.Fatal("invalid signed POST")
	}
}

// Two existing members include the source. Add peers up to the invitation cap.
func TestReview12Fanout(t *testing.T) {
	for _, size := range []int{2, 5, 10, 25, 50, 100} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			a, key := lifecycleApp(t)
			ctx := t.Context()
			for i := 2; i < size; i++ {
				host := fmt.Sprintf("peer-%d.example", i)
				base := "https://" + host
				a.Allowed[host] = true
				if err := a.Store.Subscribe(ctx, store.Member{Actor: base + "/actor", Host: host, Inbox: base + "/inbox", FollowID: base + "/follow", Target: a.actor()}, true); err != nil {
					t.Fatal(err)
				}
			}
			counts := map[string]int{}
			a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
				checkReview12POST(t, r, &key.PublicKey)
				counts[r.Host]++
				return &http.Response{StatusCode: 202, Header: http.Header{}, Body: http.NoBody}, nil
			})
			deliver := func(want int) {
				t.Helper()
				jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 150)
				if err != nil || len(jobs) != want {
					t.Fatalf("pending %d want %d err %v", len(jobs), want, err)
				}
				for _, job := range jobs {
					if out := a.Deliver(ctx, job); out.Err != nil || out.Delay != 0 {
						t.Fatal(out)
					}
				}
			}
			deliver(size - 2)
			clear(counts)
			samples := []time.Duration{}
			duration := time.Duration(0)
			if size == 100 && os.Getenv("FEDISPAN_REVIEW12_DURATION") != "" {
				var err error
				duration, err = time.ParseDuration(os.Getenv("FEDISPAN_REVIEW12_DURATION"))
				if err != nil || duration <= 0 || duration > 24*time.Hour {
					t.Fatal("invalid review duration")
				}
			}
			end := time.Now().Add(duration)
			for n := 1; ; n++ {
				start := time.Now()
				if err := a.Store.Publish(ctx, fmt.Sprintf("https://source.example/a/%d", n), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/n/%d", n)); err != nil {
					t.Fatal(err)
				}
				deliver(size - 1)
				samples = append(samples, time.Since(start))
				for host := range a.Allowed {
					if host != "source.example" && counts[host] != n {
						t.Fatal("missing or duplicate delivery")
					}
				}
				if time.Now().After(end) {
					break
				}
			}
			deliver(0)
			if counts["source.example"] != 0 {
				t.Fatal("relay loop")
			}
			t.Logf("hosts=%d cycles=%d fanout_ms p50=%.2f p95=%.2f p99=%.2f", size, len(samples), review9Percentile(samples, 50), review9Percentile(samples, 95), review9Percentile(samples, 99))
		})
	}
}

func TestReview12Discovery(t *testing.T) {
	a, key := lifecycleApp(t)
	// Use an HTTP server to include net/http's HEAD response suppression.
	server := httptest.NewServer(a.Routes())
	defer server.Close()
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/.well-known/webfinger?resource=acct%3Ahandler%40relay.example", 200},
		{"GET", "/.well-known/webfinger?resource=acct%3Aunknown%40relay.example", 404},
		{"GET", "/actor/", 404}, {"POST", "/actor", 405}, {"HEAD", "/actor", 200}, {"GET", "/actor", 200},
		{"GET", "/following", 200}, {"GET", "/followers", 200}, {"GET", "/inbox", 200}, {"GET", "/outbox", 200},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, server.URL+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "relay.example"
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.code {
			t.Fatal(tc.path, resp.StatusCode, err)
		}
		if tc.method == "HEAD" && len(body) != 0 {
			t.Fatal("unexpected HEAD payload")
		}
		if tc.code != 200 || tc.method != "GET" {
			continue
		}
		var doc struct {
			ID, Type, Inbox, Outbox, PreferredUsername, Subject string
			Aliases                                             []string
			Links                                               []struct{ Rel, Href, Type string }
			PublicKey                                           struct{ ID, Owner, PublicKeyPem string }
			OrderedItems                                        []json.RawMessage
		}
		if err = json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		if tc.path == "/actor" {
			if doc.ID != a.actor() || doc.Type != "Service" || doc.PreferredUsername != "handler" || doc.Inbox != a.Base+"/inbox" || doc.Outbox != a.Base+"/outbox" || doc.PublicKey.ID != a.keyID() || doc.PublicKey.Owner != doc.ID || doc.PublicKey.PublicKeyPem != federation.PublicPEM(key) {
				t.Fatal("invalid actor identity")
			}
		} else if strings.HasPrefix(tc.path, "/.well-known") {
			if resp.Header.Get("Content-Type") != "application/jrd+json" || doc.Subject != "acct:handler@relay.example" || len(doc.Aliases) != 1 || doc.Aliases[0] != a.actor() || len(doc.Links) != 1 || doc.Links[0].Href != a.actor() || doc.Links[0].Type != federation.MediaType || doc.Links[0].Rel != "self" {
				t.Fatal("invalid discovery")
			}
		} else if doc.ID != a.Base+tc.path || doc.Type != "OrderedCollection" || doc.OrderedItems == nil || len(doc.OrderedItems) != 0 {
			t.Fatal("invalid collection")
		}
	}
}

// A blocked peer must not hold the SQLite transaction or another host's slot.
// Release its response only after the other peer's signed POST has succeeded.
func TestReview12SlowPeer(t *testing.T) {
	a, key := lifecycleApp(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	const host = "slow.example"
	a.Allowed[host] = true
	if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://slow.example/actor", Host: host, Inbox: "https://slow.example/inbox", FollowID: "https://slow.example/follow", Target: a.actor()}, true); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		checkReview12POST(t, r, &key.PublicKey)
		return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
	})
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 5)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	if o := a.Deliver(ctx, jobs[0]); o.Err != nil || o.Delay != 0 {
		t.Fatal(o)
	}
	if err = a.Store.Publish(ctx, "https://source.example/a", "https://source.example/alice", "source.example", "https://source.example/n"); err != nil {
		t.Fatal(err)
	}
	jobs, err = a.Store.Batch(ctx, "pending", time.Now().Unix(), 5)
	if err != nil || len(jobs) != 2 {
		t.Fatal(err, len(jobs))
	}
	d, err := a.Store.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	if d.Inbox != "https://slow.example/inbox" {
		jobs[0], jobs[1] = jobs[1], jobs[0]
	}
	normal := a.HTTP.Transport
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Host != host {
			return normal.RoundTrip(r)
		}
		close(started)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"60"}}, Body: http.NoBody}, nil
		}
	})
	done := make(chan struct{})
	var result jobqueue.Outcome
	go func() { defer close(done); result = a.Deliver(ctx, jobs[0]) }()
	defer func() { cancel(); <-done }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("slow request did not start")
	}
	o := a.Deliver(ctx, jobs[1])
	if o.Err != nil || o.Delay != 0 {
		t.Fatal(o)
	}
	close(release)
	<-done
	if result.Err == nil || result.Permanent || result.RetryAfter != time.Minute {
		t.Fatal(result)
	}
	a.HTTP.Transport = normal
	if o = a.Deliver(ctx, jobs[0]); o.Err != nil || o.Delay != 0 {
		t.Fatal(o)
	}
	for _, job := range jobs {
		d, err = a.Store.Delivery(ctx, job)
		if err != nil || d.State != "sent" {
			t.Fatal(err, d.State)
		}
	}
}

// Exercise the public handler and inspect the committed ledger through a
// separate connection. Only the temporary fixture is locked.
func TestReview12InboxCommit(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "inbox.db")
	s, err := store.Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, "https://relay.example", key, map[string]bool{"peer.example": true}, false)
	const peer = "https://peer.example/actor"
	const follow = `{"type":"Follow","actor":"https://peer.example/actor","id":"https://peer.example/f","object":"https://relay.example/actor"}`
	owner := "https://peer.example/other"
	gets := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != peer {
			t.Fatal("unexpected outbound request")
		}
		gets++
		body, err := json.Marshal(map[string]any{"id": peer, "type": "Service", "inbox": "https://peer.example/inbox", "publicKey": map[string]string{"id": peer + "#key", "owner": owner, "publicKeyPem": federation.PublicPEM(remote)}})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	check := func(want int) {
		t.Helper()
		var members, receipts, deliveries int
		if err := db.QueryRow("SELECT (SELECT count(*) FROM members),(SELECT count(*) FROM receipts),(SELECT count(*) FROM deliveries)").Scan(&members, &receipts, &deliveries); err != nil || members != want || receipts != want || deliveries != 0 {
			t.Fatal("inconsistent admission", err, members, receipts, deliveries)
		}
	}
	for _, tc := range []struct{ n, code int }{{256 << 10, 400}, {(256 << 10) + 1, 413}} {
		req := httptest.NewRequest("POST", a.Base+"/inbox", strings.NewReader(strings.Repeat(" ", tc.n)))
		req.Header.Set("Content-Type", federation.MediaType)
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
	}
	const loop = `{"type":"Announce","actor":"https://relay.example/actor","id":"https://relay.example/boost","object":"https://peer.example/post","to":["https://www.w3.org/ns/activitystreams#Public"]}`
	if code := signedInbox(t, a, key, loop, a.actor()); code != 403 || gets != 0 {
		t.Fatal(code, gets)
	}
	if code := signedInbox(t, a, remote, follow, peer); code != 503 || gets != 1 {
		t.Fatal("wrong owner", code, gets)
	}
	check(0)
	owner = peer
	exerciseSlowBodies(t, a, func() int { return signedInbox(t, a, remote, follow, peer) })
	check(0)
	if _, err = db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	code := signedInbox(t, a, remote, follow, peer)
	if _, err = db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if code != 503 {
		t.Fatal("write contention", code)
	}
	check(0)
	if code = signedInbox(t, a, remote, follow, peer); code != 202 {
		t.Fatal(code)
	}
	check(1)
	a.HTTP = federation.WithFetchLimits(a.HTTP)
	accepted, limited := 0, 0
	before := gets
	for i := 0; i < 12; i++ {
		switch code = signedInbox(t, a, remote, follow, peer); code {
		case 202:
			accepted++
		case 429:
			limited++
		default:
			t.Fatal(code)
		}
	}
	if accepted < 4 || limited == 0 || gets-before != accepted {
		t.Fatal("unexpected Follow budget", accepted, limited, gets-before)
	}
	check(1)
}
