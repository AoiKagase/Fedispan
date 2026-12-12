package main

import (
	"context"
	"encoding/json"
	"example.com/fedispan/internal/config"
	"example.com/fedispan/internal/store"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDiscoveryGate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX actor key permissions")
	}
	ctx := context.Background()
	dir := t.TempDir()
	key := filepath.Join(dir, "actor.pem")
	db := filepath.Join(dir, "fresh.db")
	if err := initKey(key); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0600); err != nil {
		t.Fatal(err)
	}
	c := Config{BaseURL: "https://relay.example", Listen: netip.AddrPortFrom(netip.IPv6Loopback(), 8080).String()}
	s, err := store.Open(ctx, db, c.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := bindKey(ctx, s, key); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	h, err := discoveryHandler(ctx, c, db, key)
	if err != nil {
		t.Fatal(err)
	}
	check := func(method, path, host string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d", method, path, w.Code)
		}
		return w.Body.String()
	}
	const host = "relay.example"
	if !strings.Contains(check("GET", "/", host, 200), "参加受付前") {
		t.Fatal("notice missing")
	}
	for _, path := range []string{"/", "/actor", "/.well-known/nodeinfo", "/nodeinfo/2.1", "/.well-known/webfinger?resource=acct:handler@relay.example"} {
		check("GET", path, "other.example", 400)
		check("POST", path, host, 405)
		if path != "/" && !json.Valid([]byte(check("GET", path, host, 200))) {
			t.Fatal("invalid discovery JSON")
		}
	}
	for _, p := range []string{"/admin", "/admin/metrics", "/healthz", "/readyz", "/api/status", "/inbox", "/outbox", "/followers", "/following", "/activities/a", "/assets/application.js", "//actor", "/a/../actor", "/%61ctor", "/actor/"} {
		check("GET", p, host, 404)
		check("HEAD", p, host, 404)
		check("POST", p, host, 405)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	req, _ := http.NewRequest("HEAD", ts.URL+"/actor", nil)
	req.Host = host
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	reject := func(cfg Config, path, k string) {
		t.Helper()
		if _, err := discoveryHandler(ctx, cfg, path, k); err == nil {
			t.Fatal("unexpected admission")
		}
	}
	bad := c
	bad.MutualPeers = []config.MutualPeer{{Actor: "https://peer.example/user", Mode: "mutual_account", IncomingTarget: "actor"}}
	reject(bad, db, key)
	bad = c
	bad.AllowedHosts = []string{"peer.example"}
	reject(bad, db, key)
	bad = c
	bad.Listen = ":8080"
	reject(bad, db, key)
	bad = c
	bad.BaseURL = "https://other.example"
	reject(bad, db, key)
	other := filepath.Join(dir, "other.pem")
	if err := initKey(other); err != nil {
		t.Fatal(err)
	}
	reject(c, db, other)
	missing := filepath.Join(dir, "missing.db")
	reject(c, missing, key)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("missing DB created")
	}
}
