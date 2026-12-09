package relay

import (
	"bytes"
	"context"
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

type inboxTransport func(*http.Request) (*http.Response, error)

func (f inboxTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func lifecycleApp(t *testing.T) (*App, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.sqlite3"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, host := range []string{"source.example", "destination.example"} {
		err = s.Subscribe(context.Background(), store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(context.Background(), "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err = s.Finish(context.Background(), j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	a := New(s, "https://relay.example", key, map[string]bool{"source.example": true, "destination.example": true}, false)
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.URL.String() == "https://origin.example/n" {
			body = []byte(`{"id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/user","to":["https://www.w3.org/ns/activitystreams#Public"]}`)
		} else {
			id := r.URL.String()
			body, _ = json.Marshal(map[string]any{"id": id, "type": "Person", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": id + "#key", "owner": id, "publicKeyPem": federation.PublicPEM(key)}})
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	return a, key
}

func signedInbox(t *testing.T, a *App, key *rsa.PrivateKey, body, signer string) int {
	t.Helper()
	r := httptest.NewRequest("POST", "https://relay.example/inbox", strings.NewReader(body))
	r.Header.Set("Content-Type", federation.MediaType)
	if err := federation.Sign(r, []byte(body), signer+"#key", key, time.Now()); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, r)
	if w.Code >= 400 {
		t.Logf("inbox rejection: %d %s", w.Code, w.Body.String())
	}
	return w.Code
}

func TestPublicThirdPartyBoostAndIndividualUndoInbox(t *testing.T) {
	a, key := lifecycleApp(t)
	for _, who := range []string{"one", "two"} {
		body := `{"id":"https://source.example/boost/` + who + `","type":"Announce","actor":"https://source.example/` + who + `","to":["https://www.w3.org/ns/activitystreams#Public"],"object":"https://origin.example/n"}`
		if code := signedInbox(t, a, key, body, "https://source.example/"+who); code != 202 {
			t.Fatalf("boost: %d", code)
		}
	}
	undo := `{"id":"https://source.example/undo/one","type":"Undo","actor":"https://source.example/one","object":"https://source.example/boost/one"}`
	if code := signedInbox(t, a, key, undo, "https://source.example/one"); code != 202 {
		t.Fatalf("Undo: %d", code)
	}
	stats, err := a.Store.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats["cancelled"] != 1 || stats["pending"] != 2 {
		t.Fatalf("individual cancellation: %v", stats)
	}
}

func TestInvalidOriginalCannotFallBackToReferenceInbox(t *testing.T) {
	a, key := lifecycleApp(t)
	body := `{"id":"https://source.example/create/1","type":"Create","actor":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"]},"proof":{"type":"DataIntegrityProof","cryptosuite":"unknown"}}`
	if code := signedInbox(t, a, key, body, "https://source.example/one"); code == 202 {
		t.Fatal("invalid proof downgraded")
	}
	stats, err := a.Store.Stats(context.Background())
	if err != nil || stats["pending"] != 0 {
		t.Fatalf("invalid proof persisted: %v %v", stats, err)
	}
}

func TestTransportSignerCannotImpersonateOriginalActor(t *testing.T) {
	a, key := lifecycleApp(t)
	body := `{"id":"https://source.example/create/1","type":"Create","actor":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"]}}`
	if code := signedInbox(t, a, key, body, "https://source.example/two"); code != 401 {
		t.Fatalf("impersonation status: %d", code)
	}
}
