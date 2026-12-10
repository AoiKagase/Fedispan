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
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
)

func keyBudgetRequest(t *testing.T, key *rsa.PrivateKey, ctx context.Context, actor, body string) *http.Request {
	t.Helper()
	r := httptest.NewRequest("POST", "https://relay.example/inbox", strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("Content-Type", federation.MediaType)
	if err := federation.Sign(r, []byte(body), actor+"#key", key, time.Now()); err != nil {
		t.Fatal(err)
	}
	return r
}

func selfDeleteBody(actor string) string {
	body, _ := json.Marshal(map[string]any{"id": actor + "#delete", "type": "Delete", "actor": actor, "object": actor})
	return string(body)
}

func TestKeyFetchHostCannotOccupyOtherHosts(t *testing.T) {
	a, key := lifecycleApp(t)
	a.Allowed["healthy.example"] = true
	base := a.HTTP.Transport
	started := make(chan string, 8)
	release := make(chan struct{})
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "source.example" && strings.HasPrefix(r.URL.Path, "/slow-") {
			started <- r.URL.Path
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		if r.URL.Hostname() == "healthy.example" {
			actor := "https://healthy.example/actor"
			doc, _ := json.Marshal(map[string]any{"id": actor, "type": "Service", "inbox": "https://healthy.example/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(key)}})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(doc))}, nil
		}
		return base.RoundTrip(r)
	})
	done := make(chan int, 2)
	defer func() {
		close(release)
		for n := 0; n < 2; n++ {
			select {
			case code := <-done:
				if code != 202 {
					t.Errorf("released request: %d", code)
				}
			case <-time.After(3 * time.Second):
				t.Error("owned slow request did not stop")
			}
		}
	}()
	for _, actor := range []string{"https://source.example/slow-one", "https://source.example/slow-two"} {
		request := keyBudgetRequest(t, key, context.Background(), actor, selfDeleteBody(actor))
		go func() {
			w := httptest.NewRecorder()
			a.Routes().ServeHTTP(w, request)
			done <- w.Code
		}()
	}
	for n := 0; n < 2; n++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("expected two in-flight key fetches")
		}
	}
	for _, actor := range []string{"https://source.example/slow-three", "https://source.example:443/slow-three"} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, ctx, actor, selfDeleteBody(actor)))
		cancel()
		if w.Code != 429 || w.Header().Get("Retry-After") != "5" {
			t.Fatalf("third key fetch was not shed: %d", w.Code)
		}
		select {
		case <-started:
			t.Fatal("shed request still performed a network key fetch")
		default:
		}
	}
	body := `{"id":"https://healthy.example/follow","type":"Follow","actor":"https://healthy.example/actor","object":"https://relay.example/actor"}`
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), "https://healthy.example/actor", body))
	if w.Code != 202 {
		t.Fatalf("slow host blocked a healthy host: %d", w.Code)
	}
}

func TestKeyFetchIndependentDeadlineAndRetry(t *testing.T) {
	a, key := lifecycleApp(t)
	seen := false
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		seen = true
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 8*time.Second {
			t.Error("key retrieval lacks its independent eight-second deadline")
		}
		return nil, context.DeadlineExceeded
	})
	actor := "https://source.example/actor"
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), actor, selfDeleteBody(actor)))
	if !seen || w.Code != 503 || w.Header().Get("Retry-After") != "5" {
		t.Fatalf("failed key lookup did not expose retry semantics: %d", w.Code)
	}
}

func TestKeyFetchInvalidSignaturesReleaseHostBudget(t *testing.T) {
	a, key := lifecycleApp(t)
	wrong, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	actor := "https://source.example/unknown"
	body := selfDeleteBody(actor)
	for n := 0; n < 5; n++ {
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, keyBudgetRequest(t, wrong, context.Background(), actor, body))
		if w.Code != 401 {
			t.Fatalf("invalid signature allocated a persistent host slot: %d", w.Code)
		}
	}
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), actor, body))
	if w.Code != 202 {
		t.Fatalf("valid request failed after invalid signatures: %d", w.Code)
	}
}

func TestKeyFetchParentCancellationReleasesBudget(t *testing.T) {
	a, key := lifecycleApp(t)
	base := a.HTTP.Transport
	started := make(chan struct{}, 1)
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/cancelled/") {
			started <- struct{}{}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return base.RoundTrip(r)
	})
	done := make(chan *httptest.ResponseRecorder, 1)
	for _, suffix := range []string{"one", "two"} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		actor := "https://source.example/cancelled/" + suffix
		request := keyBudgetRequest(t, key, ctx, actor, selfDeleteBody(actor))
		go func() {
			w := httptest.NewRecorder()
			a.Routes().ServeHTTP(w, request)
			done <- w
		}()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("cancelled lookup did not start")
		}
		cancel()
		select {
		case response := <-done:
			if response.Code != 503 || response.Header().Get("Retry-After") != "5" {
				t.Fatalf("cancelled key fetch: %d", response.Code)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancelled key fetch did not stop")
		}
	}
	actor := "https://source.example/after-cancellation"
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, keyBudgetRequest(t, key, context.Background(), actor, selfDeleteBody(actor)))
	if w.Code != 202 {
		t.Fatalf("parent cancellation leaked a key slot: %d", w.Code)
	}
}
