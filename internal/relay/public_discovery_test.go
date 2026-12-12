package relay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

// Exercise the publication boundary without connecting to any external peer.
func TestPublicDiscoveryBeforeInvitations(t *testing.T) {
	ctx := context.Background()
	const base = "https://relay.example"
	const peer = "https://peer.example/actor"
	const follow = `{"id":"https://peer.example/f","actor":"https://peer.example/actor","type":"Follow","object":"https://www.w3.org/ns/activitystreams#Public"}`
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "relay.db"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, base, key, map[string]bool{}, false)
	if err = s.CheckInvitations(ctx, a.Allowed); err != nil {
		t.Fatal(err)
	}
	gets := 0
	var posts []string
	actorType := "Application"
	status := 503
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "peer.example" {
			t.Fatal("unexpected outbound host")
		}
		var body []byte
		code := 200
		switch {
		case r.Method == "GET" && r.URL.Path == "/actor":
			gets++
			body, _ = json.Marshal(map[string]any{"id": peer, "type": actorType, "inbox": "https://peer.example/inbox", "publicKey": map[string]string{"owner": peer, "id": peer + "#key", "publicKeyPem": federation.PublicPEM(remote)}})
		case r.Method == "POST" && r.URL.Path == "/inbox":
			data, e := io.ReadAll(r.Body)
			if e != nil {
				t.Fatal(e)
			}
			if e = federation.Verify(r, data, a.keyID(), &key.PublicKey, time.Now()); e != nil {
				t.Fatal(e)
			}
			var activity struct {
				Type   string
				Object json.RawMessage
			}
			if e = json.Unmarshal(data, &activity); e != nil {
				t.Fatal(e)
			}
			if activity.Type == "Accept" {
				var obj struct{ ID, Type, Actor, Object string }
				if e = json.Unmarshal(activity.Object, &obj); e != nil || obj.ID != "https://peer.example/f" || obj.Type != "Follow" || obj.Actor != peer || obj.Object != federation.Public {
					t.Fatal("invalid Accept object", e)
				}
			}
			posts = append(posts, activity.Type)
			if activity.Type == "Announce" && string(activity.Object) != `"https://source.example/fresh"` {
				t.Fatal("unexpected backlog")
			}
			code = status
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {federation.MediaType}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})}
	h := a.Routes()
	for _, path := range []string{"/.well-known/webfinger?resource=acct:handler@relay.example", "/actor", "/.well-known/nodeinfo", "/nodeinfo/2.1"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", base+path, nil))
		if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
			t.Fatal(path, w.Code)
		}
	}
	if code := signedInbox(t, a, remote, follow, peer); code != 403 {
		t.Fatal(code)
	}
	if err = s.CheckInvitations(ctx, a.Allowed); err != nil {
		t.Fatal(err)
	}
	if err = a.RefreshMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	members, err := s.Members(ctx)
	if err != nil || len(members) != 0 || gets != 0 || len(posts) != 0 {
		t.Fatal("unexpected pre-invitation activity", err)
	}
	a.Allowed = map[string]bool{"peer.example": true, "source.example": true}
	// A user following the relay actor (Mitra-style) cannot be elevated
	// to a host-wide relay membership, even on an invited server.
	actorType = "Person"
	userFollow := strings.Replace(follow, federation.Public, a.actor(), 1)
	if code := signedInbox(t, a, remote, userFollow, peer); code != 422 {
		t.Fatal("user Follow", code)
	}
	if ms, e := s.Members(ctx); e != nil || len(ms) != 0 || len(posts) != 0 {
		t.Fatal("unexpected user subscription", e)
	}
	actorType = "Application"
	old := remote
	remote, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if code := signedInbox(t, a, old, follow, peer); code != 401 {
		t.Fatal("stale key", code)
	}
	if code := signedInbox(t, a, remote, follow, peer); code != 202 || gets != 3 {
		t.Fatal(code, gets)
	}
	members, err = s.Members(ctx)
	if err != nil || len(members) != 1 || members[0].State != "pending" {
		t.Fatal("manual approval missing", err)
	}
	if err = s.Approve(ctx, peer); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	j := jobs[0]
	if o := a.Deliver(ctx, j); o.Err == nil || o.Permanent {
		t.Fatal("503 should retry")
	}
	if err = s.Subscribe(ctx, store.Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/f", Target: base + "/actor"}, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	post := func(name string) {
		t.Helper()
		if err := s.Ingest(ctx, store.IncomingActivity{ID: "https://source.example/create/" + name, Actor: "https://source.example/user", Host: "source.example", Object: "https://source.example/" + name, Kind: "Create", Mode: "reference", CanonicalVerified: true, Public: true, Version: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	post("early")
	status = 202
	if o := a.Deliver(ctx, j); o.Err != nil {
		t.Fatal(o.Err)
	}
	post("fresh")
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatal("expected one source Accept and one fresh announcement", err, len(jobs))
	}
	for _, job := range jobs {
		d, err := s.Delivery(ctx, job)
		if err != nil {
			t.Fatal(err)
		}
		if d.Recipient == peer {
			if o := a.Deliver(ctx, job); o.Err != nil {
				t.Fatal(o.Err)
			}
		}
	}
	if fmt.Sprint(posts) != "[Accept Accept Announce]" {
		t.Fatal(posts)
	}
}
