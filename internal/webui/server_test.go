package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"example.com/fedispan/internal/store"
	_ "modernc.org/sqlite"
)

func TestPublicStatusPrivacyAndDisabledAdmin(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: "https://hidden.example/private-actor", Host: "hidden.example", Inbox: "https://hidden.example/private-inbox", FollowID: "https://hidden.example/follow", Target: "https://fedispan.example/actor"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://fedispan.example", nil, func(context.Context) error { return nil }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/api/status", "/readyz"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example"+path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "hidden.example") {
			t.Fatal("unlisted participant exposed")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/admin", nil))
	if w.Code != 404 {
		t.Fatal("unconfigured admin enabled")
	}
	if err := s.SetPublicListing(ctx, m.Actor, true); err != nil {
		t.Fatal(err)
	}
	h, err = New(s, "https://fedispan.example", map[string]bool{"hidden.example": true}, func(context.Context) error { return nil }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hidden.example") || !strings.Contains(w.Body.String(), "handler@fedispan.example") || !strings.Contains(w.Body.String(), "/actor") {
		t.Fatal("public chart or join instructions missing", w.Code)
	}
	h, err = New(s, "https://fedispan.example", nil, func(context.Context) error { return errors.New("private infrastructure detail") }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/api/status", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "private infrastructure") {
		t.Fatal("failed readiness leaked details or appeared healthy")
	}
}

func TestReadinessQueueFailure(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ready.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := New(s, "https://relay.example", nil, func(context.Context) error { return errors.New("fixture queue failure") }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://relay.example/readyz", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "fixture") {
		t.Fatal(w.Code)
	}
}
