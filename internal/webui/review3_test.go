package webui

import (
	"context"
	"example.com/fedispan/internal/store"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReview3UnblockAuthenticationAndConfirmation(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	actor := "https://source.example/actor"
	if err = s.Subscribe(ctx, store.Member{Actor: actor, Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Suspend(ctx, actor); err != nil {
		t.Fatal(err)
	}
	hash, err := PasswordHash("test-only-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://fedispan.example", map[string]bool{"source.example": true}, func(context.Context) error { return nil }, hash, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://fedispan.example"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://fedispan.example")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	form := url.Values{"action": {"unblock"}, "argument": {actor}}
	if w := request("/admin/action", form, nil); w.Code != 303 {
		t.Fatal("anonymous operation", w.Code)
	}
	w := request("/admin/login", url.Values{"password": {"test-only-password-long-enough"}}, nil)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatal("login", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if w = request("/admin/action", form, cookie); w.Code != 403 {
		t.Fatal("invalid CSRF", w.Code)
	}
	r := httptest.NewRequest("GET", "https://fedispan.example/admin?view=members", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	token := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || len(token) != 2 || !strings.Contains(w.Body.String(), "通信遮断を解除") {
		t.Fatal("unblock control unavailable", w.Code)
	}
	form.Set("csrf", token[1])
	if w = request("/admin/confirm", form, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "新しいFollow") {
		t.Fatal("confirmation", w.Code)
	}
	if w = request("/admin/action", form, cookie); w.Code != 303 {
		t.Fatal("unblock", w.Code)
	}
	if allowed, err := s.CommunicationAllowed(ctx, "source.example"); err != nil || !allowed {
		t.Fatal("block remains", err)
	}
	if approved, err := s.ApprovedHost(ctx, "source.example"); err != nil || approved {
		t.Fatal("unblock approved membership", err)
	}
	r = httptest.NewRequest("GET", "https://fedispan.example/admin?view=members", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "再申請待ち") {
		t.Fatal("unblocked state is ambiguous", w.Code)
	}
}
