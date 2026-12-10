package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
)

func TestInboxGoneAdminHistoryIsPrivateAndSurvivesRejoin(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: "https://peer.example/actor", Host: "peer.example", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/follow", Target: "https://fedispan.example/actor"}
	if err = s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPublicListing(ctx, m.Actor, true); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := s.HandleInboxGone(ctx, d); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if public, err := s.PublicMembers(ctx); err != nil || len(public) != 0 {
		t.Fatal("departed peer remains public", public, err)
	}
	hash, err := PasswordHash("test-only-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://fedispan.example", map[string]bool{"peer.example": true}, func(context.Context) error { return nil }, hash, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRequest("POST", "https://fedispan.example/admin/login", strings.NewReader(url.Values{"password": {"test-only-password-long-enough"}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Header.Set("Origin", "https://fedispan.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatal("login", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	get := func(path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://fedispan.example"+path, nil)
		if auth {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/admin?view=members", "/admin/metrics"} {
		if w := get(path, false); w.Code != 303 || strings.Contains(w.Body.String(), "inbox_gone") {
			t.Fatal("private history leaked", path, w.Code)
		}
	}
	if w := get("/admin?view=members", true); w.Code != 200 || !strings.Contains(w.Body.String(), "inbox_gone") || !strings.Contains(w.Body.String(), "再参加待ち") || !strings.Contains(w.Body.String(), m.FollowID) {
		t.Fatal("missing termination history", w.Code, w.Body.String())
	}
	if w := get("/admin/metrics", true); w.Code != 200 || !strings.Contains(w.Body.String(), "fedispan_lifecycle_inbox_gone_total 1") || strings.Contains(w.Body.String(), "peer.example") {
		t.Fatal("unsafe or missing cumulative metric", w.Code, w.Body.String())
	}
	m.FollowID += "/new"
	if err = s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(ctx, m.Actor); err != nil {
		t.Fatal(err)
	}
	if w := get("/admin?view=members", true); w.Code != 200 || !strings.Contains(w.Body.String(), "inbox_gone") {
		t.Fatal("rejoin erased history", w.Code)
	}
}
