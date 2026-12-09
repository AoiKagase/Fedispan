package relay

import (
	"bytes"
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
	"example.com/fedispan/internal/telemetry"
	"example.com/fedispan/internal/version"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type App struct {
	Store           *store.Store
	Base            string
	Key             *rsa.PrivateKey
	Allowed         map[string]bool
	AutoApprove     bool
	HTTP            *http.Client
	incoming        chan struct{}
	mu              sync.Mutex
	busy            map[string]int
	circuits        map[string]*circuit
	SignatureFormat string
	lineages        map[string]bool
}

func New(s *store.Store, base string, key *rsa.PrivateKey, allowed map[string]bool, auto bool) *App {
	return &App{Store: s, Base: base, Key: key, Allowed: allowed, AutoApprove: auto, HTTP: federation.NewHTTPClient(), incoming: make(chan struct{}, 8), busy: map[string]int{}, circuits: map[string]*circuit{}, lineages: map[string]bool{}}
}
func (a *App) actor() string { return a.Base + "/actor" }
func (a *App) keyID() string { return a.actor() + "#main-key" }
func jsonResponse(w http.ResponseWriter, status int, media string, v any) {
	w.Header().Set("Content-Type", media)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (a *App) Routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "FediSpan\nBridging the Fediverse.\nActor: %s\nInbox: %s/inbox\nInvitation only; no production guarantee.\n", a.actor(), a.Base)
	})
	m.HandleFunc("GET /actor", a.actorDoc)
	m.HandleFunc("POST /inbox", a.inbox)
	m.HandleFunc("GET /.well-known/webfinger", a.webfinger)
	m.HandleFunc("GET /.well-known/nodeinfo", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, "application/json", map[string]any{"links": []any{map[string]string{"rel": "http://nodeinfo.diaspora.software/ns/schema/2.1", "href": a.Base + "/nodeinfo/2.1"}}})
	})
	m.HandleFunc("GET /nodeinfo/2.1", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, "application/json", map[string]any{"version": "2.1", "software": map[string]string{"name": version.Name, "version": version.Version}, "protocols": []string{"activitypub"}, "services": map[string][]string{"inbound": {}, "outbound": {}}, "openRegistrations": false, "usage": map[string]any{"users": map[string]int{"total": 0}, "localPosts": 0}, "metadata": map[string]any{}})
	})
	for _, p := range []string{"/inbox", "/outbox", "/followers", "/following"} {
		path := p
		m.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(w, 200, federation.MediaType, map[string]any{"@context": federation.AS, "id": a.Base + path, "type": "OrderedCollection", "totalItems": 0, "orderedItems": []any{}})
		})
	}
	m.HandleFunc("GET /activities/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if len(id) != 64 {
			http.NotFound(w, r)
			return
		}
		b, e := a.Store.Announcement(r.Context(), a.Base+"/activities/"+id)
		if errors.Is(e, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if e != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", federation.MediaType)
		_, _ = w.Write(b)
	})
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if _, e := a.Store.Stats(r.Context()); e != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		w.Write([]byte("ok\n"))
	})
	return m
}
func (a *App) actorDoc(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, federation.MediaType, map[string]any{"@context": []string{federation.AS, "https://w3id.org/security/v1"}, "id": a.actor(), "type": "Service", "preferredUsername": federation.RelayUsername, "name": "FediSpan", "summary": "Bridging the Fediverse. Invitation-only experimental public-post relay.", "inbox": a.Base + "/inbox", "outbox": a.Base + "/outbox", "followers": a.Base + "/followers", "following": a.Base + "/following", "publicKey": map[string]string{"id": a.keyID(), "owner": a.actor(), "publicKeyPem": federation.PublicPEM(a.Key)}})
}
func (a *App) webfinger(w http.ResponseWriter, r *http.Request) {
	resource := r.URL.Query().Get("resource")
	u, _ := url.Parse(a.Base)
	acct := "acct:" + federation.RelayUsername + "@" + u.Hostname()
	// Preserve the old discovery alias without changing the persistent actor ID.
	if resource == "acct:relay@"+u.Hostname() || resource == "acct:fedispan@"+u.Hostname() {
		acct = resource
	}
	if resource != acct && resource != a.actor() {
		http.NotFound(w, r)
		return
	}
	jsonResponse(w, 200, "application/jrd+json", map[string]any{"subject": acct, "aliases": []string{a.actor()}, "links": []any{map[string]string{"rel": "self", "type": federation.MediaType, "href": a.actor()}}})
}
func (a *App) inbox(w http.ResponseWriter, r *http.Request) {
	select {
	case a.incoming <- struct{}{}:
		defer func() { <-a.incoming }()
	default:
		w.Header().Set("Retry-After", "5")
		http.Error(w, "busy", 429)
		return
	}
	u, _ := url.Parse(a.Base)
	if r.Host != u.Host || r.URL.RawQuery != "" {
		http.Error(w, "wrong inbox host or target", 400)
		return
	}
	ct, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaErr != nil || ct != federation.MediaType && ct != "application/ld+json" {
		http.Error(w, "unsupported media type", 415)
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if e != nil {
		http.Error(w, "body too large or unreadable", 413)
		return
	}
	act, e := federation.Parse(body)
	if e != nil {
		http.Error(w, "invalid activity", 400)
		return
	}
	host := federation.Host(act.Actor)
	if host == u.Hostname() || !a.Allowed[host] {
		http.Error(w, "host not invited", 403)
		return
	}
	if act.Type != "Follow" && act.Type != "Undo" && act.Type != "Create" && act.Type != "Update" && act.Type != "Delete" && act.Type != "Block" {
		http.Error(w, "activity not supported by prototype", 422)
		return
	}
	var note federation.Note
	var target string
	var undo federation.Activity
	var changedObject string
	var publicUpdate bool
	switch act.Type {
	case "Update":
		var changed federation.Note
		changed, publicUpdate, e = act.ChangedNote()
		changedObject = changed.ID
		if e != nil {
			http.Error(w, "invalid updated object", 422)
			return
		}
	case "Delete":
		changedObject, e = act.DeletedObject()
		if e != nil {
			http.Error(w, "invalid deleted object", 422)
			return
		}
	case "Block":
		target, e = act.FollowTarget()
		if e != nil || target != a.actor() {
			http.Error(w, "wrong block target", 422)
			return
		}
	case "Create":
		note, e = act.PublicNote()
		if e != nil {
			http.Error(w, "not an explicit public Note", 422)
			return
		}
		ok, e := a.Store.ApprovedHost(r.Context(), host)
		if e != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		if !ok {
			http.Error(w, "host not approved", 403)
			return
		}
	case "Follow":
		target, e = act.FollowTarget()
		if e != nil || target != a.actor() && target != federation.Public {
			http.Error(w, "wrong follow target", 422)
			return
		}
	case "Undo":
		undo, e = federation.Parse(act.Object)
		if e != nil || (undo.Type != "Follow" && undo.Type != "Block") || undo.Actor != act.Actor {
			http.Error(w, "only embedded Undo Follow or Block supported", 422)
			return
		}
		target, e = undo.FollowTarget()
		if e != nil || target != a.actor() && (undo.Type != "Follow" || target != federation.Public) {
			http.Error(w, "wrong undo target", 422)
			return
		}
	}
	keyID, e := federation.Preflight(r, body, time.Now())
	if e != nil {
		http.Error(w, "invalid signature envelope", 401)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	remote, key, e := federation.FetchActorWithFormat(ctx, a.HTTP, act.Actor, keyID, a.keyID(), a.Key, a.SignatureFormat)
	if e != nil {
		http.Error(w, "actor verification unavailable", 503)
		return
	}
	if e = federation.Verify(r, body, keyID, key, time.Now()); e != nil {
		http.Error(w, "bad signature", 401)
		return
	}
	switch act.Type {
	case "Update", "Delete":
		e = a.Store.ChangeObject(ctx, store.ObjectChange{Activity: act.ID, Actor: act.Actor, Host: host, Object: changedObject, Kind: act.Type, Public: publicUpdate})
	case "Block":
		e = a.Store.Block(ctx, act.ID, act.Actor)
	case "Follow":
		if remote.Type != "Service" && remote.Type != "Application" {
			http.Error(w, "instance service actor required", 422)
			return
		}
		e = a.Store.Subscribe(ctx, store.Member{Actor: act.Actor, Host: host, Inbox: remote.Inbox, FollowID: act.ID, Target: target}, a.AutoApprove)
	case "Undo":
		if undo.Type == "Block" {
			e = a.Store.UndoBlock(ctx, act.ID, act.Actor, undo.ID)
		} else {
			e = a.Store.Undo(ctx, act.ID, act.Actor, undo.ID, target)
		}
	case "Create":
		e = a.Store.Publish(ctx, act.ID, act.Actor, host, note.ID)
	}
	if e != nil {
		switch {
		case errors.Is(e, store.ErrForbidden):
			http.Error(w, "not approved", 403)
		case errors.Is(e, store.ErrConflict):
			http.Error(w, "conflict", 409)
		default:
			slog.Warn("inbox persistence failed")
			w.Header().Set("Retry-After", "30")
			http.Error(w, "unable to persist", 503)
		}
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
func (a *App) acquire(host string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy[host] >= 2 {
		return false
	}
	a.busy[host]++
	return true
}
func (a *App) release(host string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.busy[host]--
	if a.busy[host] == 0 {
		delete(a.busy, host)
	}
}
func (a *App) Deliver(ctx context.Context, j jobqueue.Job) jobqueue.Outcome {
	start := time.Now()
	defer func() { telemetry.DeliveryDuration.Observe(time.Since(start)) }()
	retry := func(e error) jobqueue.Outcome { return jobqueue.Outcome{Err: e} }
	d, e := a.Store.Delivery(ctx, j)
	if errors.Is(e, sql.ErrNoRows) {
		return jobqueue.Outcome{}
	}
	if e != nil {
		return retry(e)
	}
	if d.State != "pending" && d.State != "queued" {
		return jobqueue.Outcome{}
	}
	if d.ObjectRef != "" && (d.Kind == "Announce" || d.Kind == "Undo") {
		lineage := store.Hash(d.ObjectRef, d.Recipient)
		if !a.acquireLineage(lineage) {
			return jobqueue.Outcome{Delay: time.Second}
		}
		defer a.releaseLineage(lineage)
		d, e = a.Store.Delivery(ctx, j)
		if errors.Is(e, sql.ErrNoRows) {
			return jobqueue.Outcome{}
		}
		if e != nil {
			return retry(e)
		}
		if d.State != "pending" && d.State != "queued" {
			return jobqueue.Outcome{}
		}
	}
	terminal := func(state, reason string) jobqueue.Outcome {
		if e := a.Store.Finish(ctx, j, state, reason); e != nil {
			return retry(e)
		}
		if state == "dead" {
			return jobqueue.Outcome{Permanent: true, Err: errors.New(reason)}
		}
		return jobqueue.Outcome{}
	}
	if time.Now().Unix()-d.Created > int64((7*24*time.Hour)/time.Second) {
		return terminal("dead", "delivery expired")
	}
	host := federation.Host(d.Inbox)
	if host == "" || !a.Allowed[host] {
		return terminal("cancelled", "destination not invited")
	}
	if d.SourceActor != "" && !a.Allowed[federation.Host(d.SourceActor)] {
		return terminal("cancelled", "source not invited")
	}
	if !a.acquire(host) {
		return jobqueue.Outcome{Delay: 2 * time.Second}
	}
	defer a.release(host)
	ok, e := a.Store.Eligible(ctx, d)
	if e != nil {
		return retry(e)
	}
	if !ok {
		return terminal("cancelled", "membership changed")
	}
	r, e := http.NewRequestWithContext(ctx, "POST", d.Inbox, bytes.NewReader(d.Body))
	if e != nil {
		return terminal("dead", "invalid destination")
	}
	r.Header.Set("Content-Type", federation.MediaType)
	r.Header.Set("User-Agent", version.UserAgent)
	if e = federation.SignWithFormat(r, d.Body, a.keyID(), a.Key, time.Now(), a.SignatureFormat); e != nil {
		return retry(e)
	}
	if delay := a.circuitDelay(host, time.Now()); delay > 0 {
		return jobqueue.Outcome{Delay: delay}
	}
	resp, e := a.HTTP.Do(r)
	if e != nil {
		a.circuitResult(host, ctx.Err() == nil, time.Now())
		return retry(fmt.Errorf("delivery network error"))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	code := resp.StatusCode
	a.circuitResult(host, code == 408 || code == 429 || code >= 500, time.Now())
	if code >= 200 && code < 300 {
		return terminal("sent", "")
	}
	reason := fmt.Sprintf("HTTP %d", code)
	if code == 408 || code == 429 || code >= 500 {
		return jobqueue.Outcome{Err: errors.New(reason), RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	return terminal("dead", reason)
}
func retryAfter(s string, now time.Time) time.Duration {
	var seconds int64
	if n, e := fmt.Sscanf(s, "%d", &seconds); n == 1 && e == nil && seconds >= 0 {
		if seconds > 28800 {
			seconds = 28800
		}
		return max(time.Duration(seconds)*time.Second, time.Second)
	}
	if t, e := http.ParseTime(s); e == nil && t.After(now) {
		return min(t.Sub(now), 8*time.Hour)
	}
	return 0
}
