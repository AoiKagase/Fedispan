package webui

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAuthenticationAndCSRF(t *testing.T) {
	hash, err := PasswordHash("test-only-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAuth("https://fedispan.example", hash)
	if err != nil {
		t.Fatal(err)
	}
	protected := a.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	r := httptest.NewRequest("GET", "https://fedispan.example/admin", nil)
	w := httptest.NewRecorder()
	protected.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal("anonymous access allowed", w.Code)
	}
	form := url.Values{"password": {"test-only-password-long-enough"}}
	r = httptest.NewRequest("POST", "https://fedispan.example/admin/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://fedispan.example")
	w = httptest.NewRecorder()
	a.Login(w, r)
	if w.Code != 303 {
		t.Fatal("login failed", w.Code)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("session missing")
	}
	cookie := cookies[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe cookie")
	}
	r = httptest.NewRequest("POST", "https://fedispan.example/admin/action", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("CSRF allowed", w.Code)
	}
	r = httptest.NewRequest("GET", "https://fedispan.example/admin", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal("valid session rejected", w.Code)
	}
	a.mu.Lock()
	csrf := a.sessions[sha256.Sum256([]byte(cookie.Value))].csrf
	a.mu.Unlock()
	r = httptest.NewRequest("POST", "https://fedispan.example/admin/action", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://fedispan.example")
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal("valid CSRF rejected", w.Code)
	}
	logout := a.Protect(http.HandlerFunc(a.Logout))
	r = httptest.NewRequest("POST", "https://fedispan.example/admin/logout", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://fedispan.example")
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	logout.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal("logout failed")
	}
	r = httptest.NewRequest("GET", "https://fedispan.example/admin", nil)
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal("logged-out session remained usable")
	}
}
func TestMalformedPasswordHash(t *testing.T) {
	for _, s := range []string{"", "plaintext", "$argon2id$v=19$m=999999999,t=1,p=1$c2FsdA$aGFzaA"} {
		if _, err := NewAuth("https://fedispan.example", s); err == nil {
			t.Fatal("invalid hash accepted")
		}
	}
}
