// Package webui provides the public status page and private administration.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

type passwordSpec struct {
	memory, iterations uint32
	parallel           uint8
	salt, key          []byte
}
type session struct {
	csrf          string
	created, last time.Time
}
type csrfKey struct{}
type Auth struct {
	base      string
	password  passwordSpec
	mu        sync.Mutex
	sessions  map[[32]byte]session
	window    time.Time
	attempts  int
	loginBusy chan struct{}
}

func PasswordHash(password string) (string, error) {
	if len(password) < 16 || len(password) > 1024 {
		return "", fmt.Errorf("password length must be 16 through 1024 bytes")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}
func parsePassword(hash string) (passwordSpec, error) {
	var p passwordSpec
	parts := strings.Split(hash, "$")
	bad := func() (passwordSpec, error) { return p, fmt.Errorf("invalid or unsupported Argon2id password hash") }
	if len(hash) > 512 || len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return bad()
	}
	parameters := strings.Split(parts[3], ",")
	if len(parameters) != 3 {
		return bad()
	}
	for i, prefix := range []string{"m=", "t=", "p="} {
		if !strings.HasPrefix(parameters[i], prefix) {
			return bad()
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(parameters[i], prefix), 10, 32)
		if err != nil {
			return bad()
		}
		switch i {
		case 0:
			p.memory = uint32(n)
		case 1:
			p.iterations = uint32(n)
		case 2:
			if n > 4 {
				return bad()
			}
			p.parallel = uint8(n)
		}
	}
	if p.memory < 32768 || p.memory > 65536 || p.iterations < 2 || p.iterations > 4 || p.parallel < 1 {
		return bad()
	}
	var err error
	p.salt, err = base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(p.salt) < 16 || len(p.salt) > 32 {
		return bad()
	}
	p.key, err = base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(p.key) != 32 {
		return bad()
	}
	return p, nil
}
func NewAuth(base, hash string) (*Auth, error) {
	p, err := parsePassword(hash)
	if err != nil {
		return nil, err
	}
	return &Auth{base: base, password: p, sessions: make(map[[32]byte]session), loginBusy: make(chan struct{}, 1)}, nil
}
func token() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b), err
}
func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.Header.Get("Origin") != a.base {
		http.Error(w, "forbidden origin", 403)
		return
	}
	now := time.Now()
	a.mu.Lock()
	if now.Sub(a.window) >= time.Minute {
		a.window = now
		a.attempts = 0
	}
	a.attempts++
	limited := a.attempts > 10
	a.mu.Unlock()
	if limited {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "login temporarily limited", 429)
		return
	}
	select {
	case a.loginBusy <- struct{}{}:
		defer func() { <-a.loginBusy }()
	default:
		w.Header().Set("Retry-After", "5")
		http.Error(w, "login busy", 429)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid login", 400)
		return
	}
	password := r.PostForm.Get("password")
	if len(password) > 1024 {
		http.Error(w, "invalid login", 400)
		return
	}
	p := a.password
	got := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.parallel, 32)
	if subtle.ConstantTimeCompare(got, p.key) != 1 {
		http.Error(w, "invalid credentials", 401)
		return
	}
	id, err := token()
	if err != nil {
		http.Error(w, "session unavailable", 503)
		return
	}
	csrf, err := token()
	if err != nil {
		http.Error(w, "session unavailable", 503)
		return
	}
	a.mu.Lock()
	for k, s := range a.sessions {
		if now.Sub(s.created) > 8*time.Hour || now.Sub(s.last) > time.Hour {
			delete(a.sessions, k)
		}
	}
	if len(a.sessions) >= 64 {
		a.mu.Unlock()
		http.Error(w, "session capacity reached", 503)
		return
	}
	a.sessions[sha256.Sum256([]byte(id))] = session{csrf: csrf, created: now, last: now}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "__Host-fedispan", Value: id, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 3600})
	http.Redirect(w, r, "/admin", 303)
}
func (a *Auth) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie("__Host-fedispan")
		if err != nil || len(cookie.Value) > 128 {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
		now := time.Now()
		key := sha256.Sum256([]byte(cookie.Value))
		a.mu.Lock()
		s, ok := a.sessions[key]
		if ok && (now.Sub(s.created) > 8*time.Hour || now.Sub(s.last) > time.Hour) {
			delete(a.sessions, key)
			ok = false
		}
		if ok {
			s.last = now
			a.sessions[key] = s
		}
		a.mu.Unlock()
		if !ok {
			http.Redirect(w, r, "/admin/login", 303)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			if r.Header.Get("Origin") != a.base || r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(s.csrf)) != 1 {
				http.Error(w, "invalid CSRF token or origin", 403)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), csrfKey{}, s.csrf)))
	})
}
func CSRF(r *http.Request) string { s, _ := r.Context().Value(csrfKey{}).(string); return s }
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("__Host-fedispan"); err == nil {
		a.mu.Lock()
		delete(a.sessions, sha256.Sum256([]byte(c.Value)))
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "__Host-fedispan", Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(w, r, "/admin/login", 303)
}
