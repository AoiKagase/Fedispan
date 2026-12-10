package webui

import (
	"context"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxyAdministrationIsPrivate(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clients, err := federation.NewOutboundClients(federation.ProxyConfig{Enabled: true, URL: "https://proxy.example:8443", Username: "fixture-user", Password: "fixture-password"})
	if err != nil {
		t.Fatal(err)
	}
	defer clients.CloseIdleConnections()
	hash, err := PasswordHash("fixture-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://relay.example", nil, func(context.Context) error { return nil }, hash, http.NotFoundHandler(), WithOutboundProxy(clients))
	if err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRequest("POST", "https://relay.example/admin/login", strings.NewReader(url.Values{"password": {"fixture-admin-password"}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Header.Set("Origin", "https://relay.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatal("login failed")
	}
	cookie := w.Result().Cookies()[0]
	for _, tc := range []struct {
		path          string
		auth, visible bool
	}{{"/", false, false}, {"/api/status", false, false}, {"/admin", false, false}, {"/admin/metrics", false, false}, {"/admin", true, true}, {"/admin/metrics", true, true}} {
		t.Run(tc.path+map[bool]string{false: "/public", true: "/authenticated"}[tc.auth], func(t *testing.T) {
			r := httptest.NewRequest("GET", "https://relay.example"+tc.path, nil)
			if tc.auth {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			body := w.Body.String()
			if tc.visible {
				if w.Code != 200 || !strings.Contains(body, map[bool]string{true: "fedispan_proxy_enabled 1", false: "プロキシ"}[strings.Contains(tc.path, "metrics")]) {
					t.Fatal("missing private proxy status", w.Code)
				}
			} else if strings.Contains(body, "fedispan_proxy_") || strings.Contains(body, "プロキシ") {
				t.Fatal("proxy state leaked publicly")
			}
			for _, secret := range []string{"fixture-user", "fixture-password", "proxy.example"} {
				if strings.Contains(body, secret) {
					t.Fatal("sensitive proxy detail leaked")
				}
			}
		})
	}
}
