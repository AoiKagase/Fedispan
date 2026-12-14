package relay

import (
	"bytes"
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/config"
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
	"strings"
	"sync"
	"time"
)

type App struct {
	FriendicaKey       *rsa.PrivateKey
	FriendicaPeers     map[string]string
	friendicaParseLog  [2]time.Time
	Store              *store.Store
	Base               string
	Key                *rsa.PrivateKey
	Allowed            map[string]bool
	MutualPeers        []config.MutualPeer
	AutoApprove        bool
	HTTP               *http.Client
	DeliveryHTTP       *http.Client
	Outbound           *federation.OutboundClients
	incoming           chan struct{}
	incomingHosts      map[string]int
	incomingActors     map[string]int
	applicationFetches int
	applicationWindow  time.Time
	applicationCount   int
	keyFetchHosts      map[string]int
	mu                 sync.Mutex
	busy               map[string]int
	circuits           map[string]*circuit
	circuitSequence    uint64
	ambiguousProxy     map[string]*ambiguousProxyCircuit
	ambiguousSequence  uint64
	SignatureFormat    string
	OriginalRetention  time.Duration
	lineages           map[string]bool
}

func New(s *store.Store, base string, key *rsa.PrivateKey, allowed map[string]bool, auto bool) *App {
	return &App{Store: s, Base: base, Key: key, Allowed: allowed, AutoApprove: auto, HTTP: federation.NewHTTPClient(), incoming: make(chan struct{}, 8), incomingHosts: map[string]int{}, incomingActors: map[string]int{}, keyFetchHosts: map[string]int{}, busy: map[string]int{}, circuits: map[string]*circuit{}, lineages: map[string]bool{}}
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
	a.registerDiscovery(m)
	a.registerFriendica(m)
	m.HandleFunc("POST /inbox", a.inbox)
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
		b, e := a.Store.Announcement(r.Context(), a.Base+"/activities/"+id, a.Allowed)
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
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if e := a.Store.Ping(ctx); e != nil {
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
	if compat := "acct:friendica-relay@" + u.Hostname(); a.FriendicaKey != nil && (resource == compat || resource == a.friendicaActor()) {
		jsonResponse(w, 200, "application/jrd+json", map[string]any{"subject": compat, "aliases": []string{a.friendicaActor()}, "links": []any{map[string]string{"rel": "self", "type": federation.MediaType, "href": a.friendicaActor()}}})
		return
	}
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
		if r.URL.Path == "/friendica/inbox" {
			a.logFriendicaParseError(e, time.Now())
		}
		http.Error(w, "invalid activity", 400)
		return
	}
	a.acceptActivity(w, r, act, body, u.Hostname())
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
func (a *App) Deliver(ctx context.Context, j jobqueue.Job) (out jobqueue.Outcome) {
	start := time.Now()
	defer func() { telemetry.DeliveryDuration.Observe(time.Since(start)) }()
	defer func() {
		kind, delay := "", out.Delay
		if out.Delay > 0 {
			kind = "delay"
		} else if out.Err != nil && !out.Permanent {
			kind, delay = "retry", out.RetryAfter
		}
		if kind != "" {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if err := a.Store.ObserveEnqueueWait(c, j, kind, delay); err != nil {
				slog.Warn("delivery wait observation unavailable")
			}
		}
	}()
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
	if d.ObjectRef != "" {
		lineage := store.Hash(d.ObjectRef, d.Recipient)
		if !a.acquireLineage(lineage) {
			if err := a.Store.ReleaseEnqueue(ctx, j, "lineage"); err != nil {
				return retry(err)
			}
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
	if time.Now().Unix()-d.Created >= int64(store.DeliveryLifetime/time.Second) {
		return terminal("dead", "delivery expired")
	}
	if d.Mode == "original" && (len(d.Body) == 0 || d.OriginalExpires <= time.Now().Unix()) {
		return terminal("dead", "original expired or unavailable")
	}
	host := federation.Host(d.Inbox)
	permitted, e := a.Store.HostPermitted(ctx, a.Allowed, host)
	if e != nil {
		return retry(e)
	}
	if !permitted {
		return terminal("cancelled", "destination not invited")
	}
	if d.SourceActor != "" {
		permitted, e = a.Store.HostPermitted(ctx, a.Allowed, federation.Host(d.SourceActor))
		if e != nil {
			return retry(e)
		}
	}
	if !permitted {
		return terminal("cancelled", "source not invited")
	}
	ok, e := a.Store.Eligible(ctx, d)
	if errors.Is(e, store.ErrReverseBusy) {
		return jobqueue.Outcome{Delay: time.Second}
	}
	if e != nil {
		return retry(e)
	}
	if !ok {
		return terminal("cancelled", "membership changed")
	}
	waiting, e := a.Store.WaitingForPredecessor(ctx, j)
	if e != nil {
		return retry(e)
	}
	if waiting {
		if err := a.Store.ReleaseEnqueue(ctx, j, "ordering"); err != nil {
			return retry(err)
		}
		return jobqueue.Outcome{Delay: time.Second}
	}
	if !a.acquire(host) {
		return jobqueue.Outcome{Delay: 2 * time.Second}
	}
	defer a.release(host)
	keyID, key, e := a.deliveryIdentity(&d)
	if e != nil {
		return retry(e)
	}
	r, e := http.NewRequestWithContext(ctx, "POST", d.Inbox, bytes.NewReader(d.Body))
	if e != nil {
		return terminal("dead", "invalid destination")
	}
	r.Header.Set("Content-Type", federation.MediaType)
	r.Header.Set("User-Agent", version.UserAgent)
	if e = federation.SignWithFormat(r, d.Body, keyID, key, time.Now(), a.SignatureFormat); e != nil {
		return retry(e)
	}
	if a.Outbound != nil {
		if delay := a.Outbound.ProxyDelay(); delay > 0 {
			return jobqueue.Outcome{Delay: delay}
		}
	}
	delay, lease := a.ambiguousProxyPermit(host, time.Now())
	if delay > 0 {
		return jobqueue.Outcome{Delay: delay}
	}
	defer a.releaseAmbiguousProxyProbe(host, lease)
	circuitStarted := time.Now()
	delay, circuitLease := a.circuitPermit(host, circuitStarted)
	if delay > 0 {
		return jobqueue.Outcome{Delay: delay}
	}
	defer a.releaseCircuitProbe(host, circuitLease)
	allowed, e := a.Store.BeginAttempt(ctx, j)
	if errors.Is(e, store.ErrReverseBusy) {
		return jobqueue.Outcome{Delay: time.Second}
	}
	if e != nil {
		if errors.Is(e, store.ErrDeliveryExpired) {
			return terminal("dead", "delivery expired")
		}
		return retry(e)
	}
	if !allowed {
		return terminal("cancelled", "delivery no longer eligible")
	}
	defer a.Store.EndAttempt(j)
	client := a.DeliveryHTTP
	if client == nil {
		client = a.HTTP
	}
	started := time.Now()
	resp, e := client.Do(r)
	if e != nil {
		var proxyError *federation.ProxyError
		if errors.As(e, &proxyError) {
			if proxyError.Category == "connect_response" {
				a.ambiguousProxyResult(host, true, started, time.Now())
				return jobqueue.Outcome{Delay: a.ambiguousProxyDelay(host, time.Now())}
			}
			return jobqueue.Outcome{Delay: 30 * time.Second}
		}
		a.circuitResult(host, ctx.Err() == nil, circuitLease, circuitStarted, time.Now())
		return retry(fmt.Errorf("delivery %s error", federation.DestinationFailureCategory(e)))
	}
	defer resp.Body.Close()
	a.ambiguousProxyResult(host, false, started, time.Now())
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	code := resp.StatusCode
	a.circuitResult(host, code == 408 || code == 429 || code >= 500, circuitLease, circuitStarted, time.Now())
	if code >= 200 && code < 300 {
		return terminal("sent", "")
	}
	reason := fmt.Sprintf("HTTP %d", code)
	if code == http.StatusGone {
		if _, err := a.Store.HandleInboxGone(ctx, d); err != nil {
			return retry(err)
		}
		return terminal("dead", reason)
	}
	if code == 408 || code == 429 || code >= 500 {
		return jobqueue.Outcome{Err: errors.New(reason), RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	return terminal("dead", reason)
}
func retryAfter(s string, now time.Time) time.Duration {
	const limit = 8 * time.Hour
	s = strings.Trim(s, " \t")
	if s == "" {
		return 0
	}
	// Accept only a complete delay-seconds value. Saturate while parsing
	// so an oversized decimal cannot overflow or hide a malformed suffix.
	var seconds time.Duration
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			if t, e := http.ParseTime(s); e == nil && t.After(now) {
				return min(t.Sub(now), limit)
			}
			return 0
		}
		seconds = min(seconds*10+time.Duration(s[i]-'0'), limit/time.Second)
	}
	return max(seconds*time.Second, time.Second)
}

func (a *App) registerDiscovery(m *http.ServeMux) {
	m.HandleFunc("GET /actor", a.actorDoc)
	m.HandleFunc("GET /.well-known/webfinger", a.webfinger)
	m.HandleFunc("GET /.well-known/nodeinfo", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, "application/json", map[string]any{"links": []any{map[string]string{"rel": "http://nodeinfo.diaspora.software/ns/schema/2.1", "href": a.Base + "/nodeinfo/2.1"}}})
	})
	m.HandleFunc("GET /nodeinfo/2.1", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, "application/json", map[string]any{"version": "2.1", "software": map[string]string{"name": version.Name, "version": version.Version}, "protocols": []string{"activitypub"}, "services": map[string][]string{"inbound": {}, "outbound": {}}, "openRegistrations": false, "usage": map[string]any{"users": map[string]int{"total": 0}, "localPosts": 0}, "metadata": map[string]any{}})
	})
}

// DiscoveryOnly deliberately omits the general router and all background work.
func DiscoveryOnly(base string, key *rsa.PrivateKey) http.Handler {
	a := &App{Base: base, Key: key}
	m := http.NewServeMux()
	a.registerDiscovery(m)
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "FediSpan — 連携試験準備中。参加受付前です。")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if "https://"+r.Host != base {
			http.Error(w, "invalid host", 400)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", 405)
			return
		}
		switch r.URL.EscapedPath() {
		case "/", "/actor", "/.well-known/webfinger", "/.well-known/nodeinfo", "/nodeinfo/2.1":
			m.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}
