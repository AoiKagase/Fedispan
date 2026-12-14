package relay

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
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

func TestFriendicaParseDiagnostics(t *testing.T) {
	a, _ := lifecycleApp(t)
	a.FriendicaKey = a.Key
	post := func(body string) {
		r := httptest.NewRequest("POST", a.Base+"/friendica/inbox", strings.NewReader(body))
		r.Header.Set("Content-Type", federation.MediaType)
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		if w.Code != 400 || w.Body.String() != "invalid activity\n" {
			t.Fatal("unexpected public error")
		}
	}
	post(`{"@context":{"actor":"as:object"}}`)
	first := a.friendicaParseLog
	if !first[0].IsZero() || first[1].IsZero() {
		t.Fatal("missing context classification")
	}
	post(`{"@context":{"actor":"as:object"}}`)
	post(`{`)
	if a.friendicaParseLog[0].IsZero() || a.friendicaParseLog[1] != first[1] {
		t.Fatal("diagnostic rate limit")
	}
}

func TestFriendicaIsolatedDelivery(t *testing.T) {
	t.Run("invited", func(t *testing.T) { testFriendicaDelivery(t, false) })
	t.Run("manual", func(t *testing.T) { testFriendicaDelivery(t, true) })
}

func TestFriendicaManualApplicationAndRejectAfterRestart(t *testing.T) {
	ctx := t.Context()
	const base = "https://relay.example"
	const host = "applicant.example"
	const actor = "https://applicant.example/service"
	path := filepath.Join(t.TempDir(), "ledger.sqlite3")
	open := func() *store.Store {
		s, err := store.Open(ctx, path, base)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	defer s.Close()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, base, nil, map[string]bool{}, false)
	a.FriendicaKey = k
	kind := "Person"
	gets, posts := 0, 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			gets++
			if r.URL.String() != actor || !strings.Contains(r.Header.Get("Signature"), a.friendicaActor()+"#main-key") {
				t.Fatal("wrong key fetch")
			}
			b, _ := json.Marshal(map[string]any{"id": actor, "type": kind, "inbox": actor + "/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(k)}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
		}
		posts++
		b, e := io.ReadAll(r.Body)
		if e != nil || r.URL.String() != actor+"/inbox" || federation.Verify(r, b, a.friendicaActor()+"#main-key", &k.PublicKey, time.Now()) != nil {
			t.Fatal("wrong Reject signature or destination")
		}
		var msg struct{ Actor, Type string }
		if json.Unmarshal(b, &msg) != nil || msg.Actor != a.friendicaActor() || msg.Type != "Reject" {
			t.Fatal("wrong Reject actor")
		}
		return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
	})}
	post := func(target string) int {
		b, _ := json.Marshal(map[string]any{"type": "Follow", "id": actor + "/f", "actor": actor, "object": target})
		r := httptest.NewRequest("POST", base+"/friendica/inbox", bytes.NewReader(b))
		r.Header.Set("Content-Type", federation.MediaType)
		if err := federation.Sign(r, b, actor+"#key", k, time.Now()); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		return w.Code
	}
	if post(a.friendicaActor()) != 403 || gets != 0 {
		t.Fatal("invite_only opened")
	}
	s.EnableManualApproval()
	if post(federation.Public) != 403 || post(a.actor()) != 403 || gets != 0 {
		t.Fatal("invalid target consumed fetch budget")
	}
	a.FriendicaPeers = map[string]string{host: actor + "/other"}
	a.Allowed[host] = true
	if post(a.friendicaActor()) != 403 || gets != 0 {
		t.Fatal("configured actor bypass")
	}
	delete(a.Allowed, host)
	a.FriendicaPeers = nil
	if post(a.friendicaActor()) < 400 || gets != 1 {
		t.Fatal("personal membership")
	}
	kind = "Service"
	if post(a.friendicaActor()) != 202 || gets != 2 {
		t.Fatal("manual application")
	}
	if err = s.Reject(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	a.Store = s
	if err = s.ValidateFriendica(ctx, nil, true); err == nil {
		t.Fatal("invite_only silently accepted unlisted delivery")
	}
	s.EnableManualApproval()
	if err = s.ValidateFriendica(ctx, nil, false); err == nil {
		t.Fatal("disabled with pending Reject")
	}
	if err = s.ValidateFriendica(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 5)
	if err != nil || len(jobs) != 1 {
		t.Fatal("missing Reject", err)
	}
	if result := a.Deliver(ctx, jobs[0]); result.Err != nil || posts != 1 {
		t.Fatal("reject failed", result.Err)
	}
	if err = s.ValidateFriendica(ctx, nil, false); err != nil {
		t.Fatal(err)
	}
	a.applicationWindow = time.Now()
	a.applicationCount = 4
	if post(a.friendicaActor()) != 429 || gets != 2 {
		t.Fatal("application budget bypass")
	}
}

func testFriendicaDelivery(t *testing.T, manual bool) {
	a, key := lifecycleApp(t)
	ctx := t.Context()
	get := func(path string, want int) []byte {
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, httptest.NewRequest("GET", a.Base+path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.Bytes()
	}
	before := get("/actor", 200)
	get("/friendica/actor", 404)
	compat, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const host = "friend.example"
	const peer = "https://friend.example/friendica"
	a.FriendicaKey = compat
	if manual {
		a.Store.EnableManualApproval()
	} else {
		a.FriendicaPeers = map[string]string{host: peer}
		a.Allowed[host] = true
	}
	if !bytes.Equal(before, get("/actor", 200)) {
		t.Fatal("existing document changed")
	}
	var actor map[string]any
	if json.Unmarshal(get("/friendica/actor", 200), &actor) != nil || actor["id"] != a.friendicaActor() || actor["type"] != "Service" || actor["followers"] != nil || actor["following"] != nil || actor["discoverable"] != false {
		t.Fatal("invalid actor")
	}
	get("/.well-known/webfinger?resource=acct:friendica-relay@relay.example", 200)
	sent := map[string][][]byte{}
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			data, _ := json.Marshal(map[string]any{"id": peer, "type": "Application", "inbox": "https://friend.example/inbox", "publicKey": map[string]string{"id": peer + "#main-key", "owner": peer, "publicKeyPem": federation.PublicPEM(key)}})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
		}
		data, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		k, id := key, a.actor()
		if r.Host == host {
			k, id = compat, a.friendicaActor()
		}
		if e = federation.Verify(r, data, id+"#main-key", &k.PublicKey, time.Now()); e != nil {
			t.Fatal(e)
		}
		var doc map[string]any
		if json.Unmarshal(data, &doc) != nil || doc["actor"] != id {
			t.Fatal("wrong sending actor")
		}
		sent[r.Host] = append(sent[r.Host], data)
		return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
	})
	post := func(path, target, signer string) int {
		body, _ := json.Marshal(map[string]any{"actor": peer, "type": "Follow", "object": target, "to": []string{target}, "id": "https://friend.example/f1"})
		r := httptest.NewRequest("POST", a.Base+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", federation.MediaType)
		if err := federation.Sign(r, body, signer+"#main-key", key, time.Now()); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		return w.Code
	}
	for _, args := range [][3]string{{"/inbox", a.friendicaActor(), peer}, {"/friendica/inbox", a.actor(), peer}, {"/friendica/inbox", federation.Public, peer}, {"/friendica/inbox", a.friendicaActor(), peer + "2"}} {
		if post(args[0], args[1], args[2]) < 400 {
			t.Fatal("wrong endpoint, target or signer accepted")
		}
	}
	if code := post("/friendica/inbox", a.friendicaActor(), peer); code != 202 {
		t.Fatalf("follow %d", code)
	}
	if err = a.Store.ValidateFriendica(ctx, nil, false); err == nil {
		t.Fatal("disabled live membership")
	}
	if err = a.Store.ValidateFriendica(ctx, a.FriendicaPeers, true); err != nil {
		t.Fatal(err)
	}
	if err = a.Store.CheckInvitations(ctx, a.Allowed); err != nil {
		t.Fatal(err)
	}
	if err = a.Store.ValidateFriendica(ctx, map[string]string{host: peer + "2"}, true); err == nil {
		t.Fatal("different configured representative accepted")
	}
	if post("/inbox", a.actor(), peer) != 403 {
		t.Fatal("dedicated member used normal inbox")
	}
	if post("/friendica/inbox", a.friendicaActor(), peer) != 202 {
		t.Fatal("duplicate Follow failed")
	}
	jobs, e := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if e != nil || len(jobs) != 0 {
		t.Fatal("auto approval", e)
	}
	if err = a.Store.Approve(ctx, peer); err != nil {
		t.Fatal(err)
	}
	deliver := func(n int) {
		jobs, e := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
		if e != nil || len(jobs) != n {
			t.Fatalf("jobs %d want %d: %v", len(jobs), n, e)
		}
		for _, j := range jobs {
			if out := a.Deliver(ctx, j); out.Err != nil || out.Delay != 0 {
				t.Fatal(out)
			}
		}
	}
	publish := func(id string) {
		if e := a.Store.Publish(ctx, "https://source.example/a/"+id, "https://source.example/u", "source.example", "https://source.example/n/"+id); e != nil {
			t.Fatal(e)
		}
	}
	publish("before")
	deliver(2)
	if len(sent[host]) != 1 || !bytes.Contains(sent[host][0], []byte(`"type":"Accept"`)) {
		t.Fatal("accept gate")
	}
	publish("after")
	deliver(2)
	if len(sent[host]) != 2 || len(sent["destination.example"]) != 2 {
		t.Fatal("fanout")
	}
	var ann map[string]any
	if json.Unmarshal(sent[host][1], &ann) != nil || ann["cc"] != nil {
		t.Fatal("unexpected audience")
	}
	id := strings.TrimPrefix(ann["id"].(string), a.Base)
	if !strings.HasPrefix(id, "/friendica/activities/") || !bytes.Equal(get(id, 200), sent[host][1]) {
		t.Fatal("inconsistent public GET")
	}
	if !bytes.Contains(sent["destination.example"][1], []byte(a.Base+"/followers")) {
		t.Fatal("lost original audience")
	}
	if err = a.Store.Publish(ctx, "https://friend.example/a/1", "https://friend.example/user", host, "https://friend.example/n/1"); err != nil {
		t.Fatal(err)
	}
	deliver(2)
	if len(sent[host]) != 2 || len(sent["destination.example"]) != 3 || len(sent["source.example"]) != 1 {
		t.Fatal("reverse fanout or echo")
	}
	var outbound map[string]any
	if json.Unmarshal(sent["source.example"][0], &outbound) != nil {
		t.Fatal("invalid message")
	}
	get("/friendica"+strings.TrimPrefix(outbound["id"].(string), a.Base), 404)
	if err = a.Store.Suspend(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	get(id, 404)
}

func TestFriendicaOriginalAndUndo(t *testing.T) {
	a, key := lifecycleApp(t)
	a.FriendicaKey = key
	peer := "https://friend.example/friendica"
	a.FriendicaPeers = map[string]string{"friend.example": peer}
	original := []byte(`{ "type":"Undo", "actor":"https://origin.example/user" }`)
	d := store.Delivery{Recipient: peer, LocalTarget: a.friendicaActor(), Mode: "original", Body: original}
	if _, _, err := a.deliveryIdentity(&d); err != nil || !bytes.Equal(d.Body, original) {
		t.Fatal("rewrote original")
	}
	makeDoc := func(kind string, obj any) []byte {
		b, _ := json.Marshal(map[string]any{"type": kind, "actor": a.actor(), "id": a.Base + "/activities/" + store.Hash(kind), "object": obj, "cc": []string{a.Base + "/followers"}})
		return b
	}
	ann := makeDoc("Announce", "https://origin.example/n")
	expected, err := a.friendicaActivity(ann, "Announce")
	if err != nil {
		t.Fatal(err)
	}
	undo := makeDoc("Undo", json.RawMessage(ann))
	for range 2 {
		b, err := a.friendicaActivity(undo, "Undo")
		if err != nil || !bytes.Contains(b, expected) {
			t.Fatal("undo lost original identity")
		}
	}
	a.FriendicaKey = nil
	if _, _, err := a.deliveryIdentity(&d); err == nil {
		t.Fatal("key fallback")
	}
}

func TestFriendicaRestartRetryAndGone(t *testing.T) {
	ctx := t.Context()
	const base = "https://relay.example"
	const host = "friend.example"
	const peer = "https://friend.example/friendica"
	path := filepath.Join(t.TempDir(), "test.sqlite3")
	open := func() *store.Store {
		s, err := store.Open(ctx, path, base)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	m := store.Member{Actor: peer, Host: host, Target: base + "/friendica/actor", Inbox: "https://friend.example/inbox", FollowID: "https://friend.example/f1"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 5)
	if err != nil || len(jobs) != 1 {
		t.Fatal("missing Accept", err)
	}
	if err = s.Finish(ctx, jobs[0], "dead", "test"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	if err = s.Retry(ctx, jobs[0].DeliveryID); err != nil {
		t.Fatal(err)
	}
	retry, err := s.Batch(ctx, "pending", time.Now().Unix(), 5)
	if err != nil || len(retry) != 1 || retry[0].Generation == jobs[0].Generation {
		t.Fatal("missing retry", err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, base, nil, map[string]bool{host: true}, false)
	a.FriendicaKey = key
	a.FriendicaPeers = map[string]string{host: peer}
	calls := 0
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		b, e := io.ReadAll(r.Body)
		if e != nil || federation.Verify(r, b, a.friendicaActor()+"#main-key", &key.PublicKey, time.Now()) != nil {
			t.Fatal("incorrect retry identity")
		}
		calls++
		return &http.Response{StatusCode: 410, Header: http.Header{}, Body: http.NoBody}, nil
	})}
	a.Deliver(ctx, jobs[0])
	if calls != 0 {
		t.Fatal("stale job delivered")
	}
	a.Deliver(ctx, retry[0])
	members, err := s.Members(ctx)
	if err != nil || calls != 1 || len(members) != 1 || members[0].State != "left" {
		t.Fatal("410 did not terminate current generation", err)
	}
	m.FollowID = "https://friend.example/f2"
	m.Target = base + "/actor"
	if err = s.Subscribe(ctx, m, false); err == nil {
		t.Fatal("identity switched")
	}
	m.Target = a.friendicaActor()
	if err = s.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	a.Deliver(ctx, retry[0])
	members, err = s.Members(ctx)
	if err != nil || calls != 1 || len(members) != 1 || members[0].State != "pending" {
		t.Fatal("old job affected rejoin", err)
	}
}

func TestFriendicaPersonalPostDoesNotGrantMembership(t *testing.T) {
	t.Run("invited", func(t *testing.T) { testFriendicaPersonalPost(t, false) })
	t.Run("manual", func(t *testing.T) { testFriendicaPersonalPost(t, true) })
}

func testFriendicaPersonalPost(t *testing.T, manual bool) {
	a, key := lifecycleApp(t)
	const host = "friend.example"
	const peer = "https://friend.example/friendica"
	const person = "https://friend.example/profile/author"
	const object = "https://friend.example/n"
	a.FriendicaKey = key
	if manual {
		a.Store.EnableManualApproval()
	} else {
		a.Allowed[host] = true
		a.FriendicaPeers = map[string]string{host: peer}
	}
	note := map[string]any{"id": object, "type": "Note", "attributedTo": person, "to": []string{federation.Public}, "content": "example", "published": "2026-01-01T00:00:00Z"}
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		var doc any
		switch r.URL.String() {
		case person:
			doc = map[string]any{"id": person, "type": "Person", "inbox": person + "/inbox", "publicKey": map[string]string{"id": person + "#main-key", "owner": person, "publicKeyPem": federation.PublicPEM(key)}}
		case object:
			doc = note
		default:
			t.Fatal("unexpected fetch")
		}
		b, _ := json.Marshal(doc)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{"Content-Type": []string{federation.MediaType}}}, nil
	})}
	post := func(kind, actor string, obj any) int {
		b, _ := json.Marshal(map[string]any{"type": kind, "actor": actor, "id": "https://friend.example/events/" + kind, "object": obj, "to": []string{federation.Public}})
		req := httptest.NewRequest("POST", a.Base+"/friendica/inbox", bytes.NewReader(b))
		req.Header.Set("Content-Type", federation.MediaType)
		if err := federation.Sign(req, b, person+"#main-key", key, time.Now()); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, req)
		return w.Code
	}
	ctx := t.Context()
	m := store.Member{Host: host, Actor: peer, Inbox: "https://friend.example/inbox", Target: a.friendicaActor(), FollowID: "https://friend.example/f"}
	if err := a.Store.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	if post("Create", person, note) != 403 {
		t.Fatal("unapproved author")
	}
	if err := a.Store.Approve(ctx, peer); err != nil {
		t.Fatal(err)
	}
	if post("Follow", person, m.Target) != 403 || post("Block", person, m.Target) != 403 || post("Create", peer, note) != 403 || post("Undo", person, m.FollowID) != 403 {
		t.Fatal("escalated individual privileges")
	}
	if code := post("Create", person, note); code != 202 {
		t.Fatalf("author post: %d", code)
	}
}
