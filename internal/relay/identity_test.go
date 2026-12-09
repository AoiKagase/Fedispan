package relay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNodeInfoIdentity(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/nodeinfo/2.1", nil))
	var info struct {
		Software struct{ Name, Version string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || info.Software.Name != "fedispan" || info.Software.Version != "0.1.0-dev" {
		t.Fatalf("unexpected identity: %s", w.Body.String())
	}
}

func TestFediSpanWebFinger(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/.well-known/webfinger?resource=acct:fedispan@fedispan.example", nil))
	var doc struct {
		Subject string
		Links   []struct{ Rel, Href string }
	}
	if w.Code != 200 {
		t.Fatalf("WebFinger status: %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || doc.Subject != "acct:fedispan@fedispan.example" || len(doc.Links) != 1 || doc.Links[0].Href != "https://fedispan.example/actor" {
		t.Fatalf("unexpected WebFinger: %d %s", w.Code, w.Body.String())
	}
}

func TestInboxDoesNotRelayAnnounce(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, map[string]bool{"remote.example": true}, false)
	for _, actor := range []string{"https://fedispan.example/actor", "https://remote.example/actor"} {
		body, err := json.Marshal(map[string]any{"id": actor + "/announces/1", "type": "Announce", "actor": actor, "object": "https://remote.example/notes/1"})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "https://fedispan.example/inbox", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/activity+json")
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, r)
		want := 422
		if actor == "https://fedispan.example/actor" {
			want = 403
		}
		if w.Code != want {
			t.Fatalf("Announce status: %d, want %d", w.Code, want)
		}
	}
}

func TestInboxRejectsInvalidMediaType(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	for _, ct := range []string{"application/activity+json-invalid", "application/ld+json-invalid", "application/activity+json; broken"} {
		t.Run(ct, func(t *testing.T) {
			r := httptest.NewRequest("POST", "https://fedispan.example/inbox", strings.NewReader("{}"))
			r.Header.Set("Content-Type", ct)
			w := httptest.NewRecorder()
			a.Routes().ServeHTTP(w, r)
			if w.Code != http.StatusUnsupportedMediaType {
				t.Fatalf("got %d, want 415", w.Code)
			}
		})
	}
}
