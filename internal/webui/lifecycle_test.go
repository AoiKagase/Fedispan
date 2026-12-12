package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"example.com/fedispan/internal/store"
)

func TestLifecycleOverviewAndMetricsRequireAuthentication(t *testing.T) {
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.sqlite3"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	password := "fictitious-test-password-only"
	hash, err := PasswordHash(password)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://relay.example", nil, nil, hash, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin", "/admin/metrics"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://relay.example"+path, nil))
		if w.Code != 303 {
			t.Fatal("aggregate authentication missing", w.Code)
		}
	}
	loginURL := "https://relay.example/admin/login"
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", loginURL, nil))
	if page.Code != 200 || page.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatalf("login page: %d policy %q", page.Code, page.Header().Get("Referrer-Policy"))
	}
	form := url.Values{"password": {password}}
	for _, origin := range []string{"", "null", "https://other.example"} {
		req := httptest.NewRequest("POST", loginURL, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		if resp.Code != http.StatusForbidden || len(resp.Result().Cookies()) != 0 {
			t.Fatalf("login origin %q: %d", origin, resp.Code)
		}
	}
	r := httptest.NewRequest("POST", "https://relay.example/admin/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://relay.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	if w.Code != 303 || len(cookies) != 1 {
		t.Fatal("login", w.Code)
	}
	for _, tc := range []struct{ path, expected string }{{"/admin", "ライフサイクル"}, {"/admin/metrics", "fedispan_lifecycle_received_create 0"}} {
		r = httptest.NewRequest("GET", "https://relay.example"+tc.path, nil)
		r.AddCookie(cookies[0])
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.expected) {
			t.Fatalf("%s lacks aggregate: %d", tc.path, w.Code)
		}
		if tc.path == "/admin" {
			if w.Header().Get("Referrer-Policy") != "same-origin" {
				t.Fatal("admin forms must preserve same-origin POST Origin")
			}
			for _, expected := range []string{"最古の未完了指示", "最大連続失敗", "投入枠", "なし"} {
				if !strings.Contains(w.Body.String(), expected) {
					t.Fatalf("admin missing %s", expected)
				}
			}
		} else {
			for _, key := range []string{"membership_cancellation_oldest_created", "membership_cancellation_failures_max", "actor_cancellation_oldest_created", "actor_cancellation_failures_max", "enqueue_window_stale"} {
				if !strings.Contains(w.Body.String(), "fedispan_lifecycle_"+key+" 0") {
					t.Fatalf("metrics missing %s", key)
				}
			}
		}
		if strings.Contains(w.Body.String(), "proofValue") || strings.Contains(w.Body.String(), "publicKeyPem") {
			t.Fatal("signature material exposed")
		}
	}
}
