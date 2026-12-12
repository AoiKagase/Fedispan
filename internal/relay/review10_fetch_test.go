package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReview10UnapprovedCreateSkipsOriginalFetch(t *testing.T) {
	a, key := lifecycleApp(t)
	// Use a pending membership on the existing fixture origin.
	members, err := a.Store.Members(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.Host == "source.example" {
			if err := a.Store.Undo(context.Background(), "https://source.example/undo-test", m.Actor, m.FollowID, m.Target); err != nil {
				t.Fatal(err)
			}
			m.FollowID += "-new"
			if err := a.Store.Subscribe(context.Background(), store.Member{Actor: m.Actor, Host: m.Host, Inbox: m.Inbox, FollowID: m.FollowID, Target: m.Target}, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	base := a.HTTP.Transport
	fetches := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		fetches++
		return base.RoundTrip(r)
	})
	// A syntactically supported proof would fetch the author's key before
	// rejecting its fake signature, unless the membership gate runs first.
	body := `{"@context":["https://www.w3.org/ns/activitystreams","https://w3id.org/security/v1"],"id":"https://source.example/new-create","type":"Create","actor":"https://source.example/user","object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/user","to":["https://www.w3.org/ns/activitystreams#Public"],"content":"test"},"to":["https://www.w3.org/ns/activitystreams#Public"],"signature":{"type":"RsaSignature2017","creator":"https://source.example/user#key","signatureValue":"AA=="}}`
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), "https://source.example/actor", body))
	if w.Code != 403 || fetches != 1 {
		t.Fatalf("status=%d fetches=%d; want 403 and transport key only", w.Code, fetches)
	}
}

func TestReview10ForgedKeyFetchRate(t *testing.T) {
	a, key := lifecycleApp(t)
	wrong, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_ = key
	base := a.HTTP.Transport
	gets := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) { gets++; return base.RoundTrip(r) })
	a.HTTP = federation.WithFetchLimits(a.HTTP)
	body := selfDeleteBody("https://source.example/actor")
	for i := 0; i < 10; i++ {
		r := httptest.NewRequest("POST", "https://relay.example/inbox", bytes.NewBufferString(body))
		r.Header.Set("Content-Type", federation.MediaType)
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("unsigned request status: %d", w.Code)
		}
	}
	if gets != 0 {
		t.Fatal("unsigned requests caused outbound fetches", gets)
	}
	for i := 0; i < 6; i++ {
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, keyBudgetRequest(t, wrong, context.Background(), "https://source.example/actor", body))
		if i < 4 && w.Code != 401 {
			t.Fatalf("forged key accepted: %d", w.Code)
		}
		if i >= 4 && (w.Code != 429 || w.Header().Get("Retry-After") == "") {
			t.Fatalf("limit missing: %d", w.Code)
		}
	}
	if gets != 4 {
		t.Fatal("outbound amplification exceeded burst", gets)
	}
	if ok, err := a.Store.ApprovedHost(context.Background(), "source.example"); err != nil || !ok {
		t.Fatal("forged Delete mutated membership", err)
	}
}

func TestReview10ValidControlWithinFetchBudget(t *testing.T) {
	a, key := lifecycleApp(t)
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		actor := "https://source.example/actor"
		body, _ := json.Marshal(map[string]any{"id": actor, "type": "Service", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(key)}})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	a.HTTP = federation.WithFetchLimits(a.HTTP)
	body := `{"id":"https://source.example/follow","type":"Follow","actor":"https://source.example/actor","object":"https://relay.example/actor"}`
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), "https://source.example/actor", body))
	if w.Code != 202 {
		t.Fatalf("legitimate Follow rejected: %d %s", w.Code, w.Body.String())
	}
	undo := `{"id":"https://source.example/undo-follow","type":"Undo","actor":"https://source.example/actor","object":{"id":"https://source.example/follow","type":"Follow","actor":"https://source.example/actor","object":"https://relay.example/actor"}}`
	w = httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), "https://source.example/actor", undo))
	if w.Code != 202 {
		t.Fatalf("legitimate withdrawal rejected: %d %s", w.Code, w.Body.String())
	}
}
