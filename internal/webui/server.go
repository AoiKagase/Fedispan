package webui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"example.com/fedispan/internal/displaytime"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"example.com/fedispan/internal/telemetry"
	"example.com/fedispan/internal/version"
)

//go:embed assets/*
var assets embed.FS

type PublicData struct {
	Healthy      bool                 `json:"healthy"`
	Observed     time.Time            `json:"observed"`
	Start        time.Time            `json:"start"`
	Version      string               `json:"version"`
	Participants []store.PublicSource `json:"participants"`
	History      []store.DeliveryHour `json:"history"`
}
type page struct {
	MemberState, DetailHost, ActionLabel, CurrentState string
	Danger                                             bool
	DeliveryState                                      string
	PendingRequests, TotalReceived                     int
	ManualApproval                                     bool
	Mutual                                             map[string]store.MutualState
	MutualForm                                         mutualForm
	LedgerObserved                                     time.Time
	LedgerStale                                        bool
	Proxy                                              federation.ProxySnapshot
	ProxyWaiting                                       int
	PublicData
	Base, Handle, CSRF, View, Error, Action, Argument, Generation        string
	Admin, Login, Confirm, Enabled                                       bool
	Stats                                                                map[string]int
	Lifecycle                                                            map[string]int64
	OriginalVerified, OriginalInvalid, OriginalUnsupported, LoopRejected uint64
	FetchTemporary, FetchPermanent, NormalizationLimited                 uint64
	Oldest                                                               int64
	Members                                                              []store.Member
	AcceptStates                                                         map[string]string
	MembershipEvents                                                     []store.MembershipEvent
	ActorCancellations                                                   []store.ActorCancellationProgress
	Restrictions                                                         map[string]store.MemberRestriction
	Deliveries                                                           []store.DeliverySummary
	Listing                                                              map[string]bool
	Scale                                                                int
	GlobalScale, TotalSent, TotalFailed                                  int
	SentPoints, FailedPoints                                             string
	ReceivedPoints                                                       string
	ReceiveScale, QueueScale                                             int
	LatencyScale                                                         float64
	PendingSegments, QueuedSegments, LatencySegments                     []string
}
type server struct {
	ledgerLast atomic.Pointer[ledgerSample]
	ledgerMu   sync.Mutex
	ledgerAt   time.Time
	ledger     ledgerSample
	ledgerErr  error
	outbound   *federation.OutboundClients
	s          *store.Store
	base       string
	allowed    map[string]bool
	ready      func(context.Context) error
	auth       *Auth
	template   *template.Template
	mu         sync.Mutex
	cache      PublicData
	cachedAt   time.Time
	cachedErr  error
}

func New(s *store.Store, base string, allowed map[string]bool, ready func(context.Context) error, hash string, fallback http.Handler, options ...Option) (http.Handler, error) {
	v := &server{s: s, base: base, allowed: allowed, ready: ready}
	for _, option := range options {
		option(v)
	}
	var err error
	if hash != "" {
		v.auth, err = NewAuth(base, hash)
		if err != nil {
			return nil, err
		}
	}
	v.template, err = template.New("page.html").Funcs(template.FuncMap{"deliveryLabel": deliveryLabel, "points": chartPoints, "hours": chartHours, "join": func(h string) string { return "https://" + h }, "initial": func(s string) string {
		r := []rune(s)
		if len(r) == 0 {
			return "?"
		}
		return strings.ToUpper(string(r[0]))
	},
		"dateTime":      displaytime.DateTime,
		"directiveTime": displaytime.OptionalUnix,
		"timestamp":     func(n int64) string { return displaytime.Hour(time.Unix(n, 0)) },
		"inc":           func(n int) int { return n + 1 },
	}).ParseFS(assets, "assets/*.html")
	if err != nil {
		return nil, err
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", v.public)
	m.HandleFunc("GET /api/status", v.status)
	m.HandleFunc("GET /readyz", v.readiness)
	m.HandleFunc("GET /icons/{hash}", func(w http.ResponseWriter, r *http.Request) {
		hash := r.PathValue("hash")
		if len(hash) != 64 {
			http.NotFound(w, r)
			return
		}
		for _, c := range hash {
			if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9') {
				http.NotFound(w, r)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		body, err := v.s.PublicIcon(ctx, hash, v.allowed)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.ServeContent(w, r, "icon.png", time.Time{}, bytes.NewReader(body))
	})
	m.HandleFunc("GET /assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		media := ""
		switch name {
		case "application.css":
			media = "text/css; charset=utf-8"
		case "application.js":
			media = "text/javascript; charset=utf-8"
		default:
			http.NotFound(w, r)
			return
		}
		b, err := assets.ReadFile("assets/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", media)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(b)
	})
	if v.auth != nil {
		m.HandleFunc("GET /admin/login", func(w http.ResponseWriter, r *http.Request) {
			v.render(w, 200, page{Login: true, Base: base, PublicData: PublicData{Version: version.Version}})
		})
		m.HandleFunc("POST /admin/login", v.auth.Login)
		m.Handle("GET /admin", v.auth.Protect(http.HandlerFunc(v.admin)))
		m.Handle("POST /admin/confirm", v.auth.Protect(http.HandlerFunc(v.confirm)))
		m.Handle("POST /admin/action", v.auth.Protect(http.HandlerFunc(v.action)))
		m.Handle("POST /admin/logout", v.auth.Protect(http.HandlerFunc(v.auth.Logout)))
		m.Handle("GET /admin/metrics", v.auth.Protect(http.HandlerFunc(v.metrics)))
	} else {
		m.HandleFunc("/admin", http.NotFound)
		m.HandleFunc("/admin/", http.NotFound)
	}
	m.Handle("/", fallback)
	origin, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		if r.Host != origin.Host {
			http.Error(w, "wrong host", 400)
			return
		}
		m.ServeHTTP(w, r)
	}), nil
}
func deliveryLabel(state string) string {
	switch state {
	case "pending":
		return "待機中"
	case "queued":
		return "キュー登録済み"
	case "sent":
		return "送信済み"
	case "dead":
		return "失敗"
	case "cancelled":
		return "取消済み"
	case "":
		return "未作成"
	default:
		return state
	}
}

func chartPoints(values []int, scale int) string {
	var b strings.Builder
	scale = max(scale, 1)
	for i, n := range values {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", 10+float64(i)*320/23, 66-float64(n)*56/float64(scale))
	}
	return b.String()
}
func chartHours(start time.Time, i int) string {
	return displaytime.Hour(start.Add(time.Duration(i) * time.Hour))
}
func (v *server) snapshot(ctx context.Context) (PublicData, error) {
	if err := ctx.Err(); err != nil {
		return PublicData{}, err
	}
	if !v.mu.TryLock() {
		return PublicData{}, errors.New("public sampling in progress")
	}
	defer v.mu.Unlock()
	now := time.Now().UTC()
	if now.Sub(v.cachedAt) < 10*time.Second {
		if v.cachedErr != nil {
			return PublicData{}, v.cachedErr
		}
		// Consent and membership may have changed outside the web UI. Recheck
		// the small public member list, without rerunning historical aggregates.
		query, cancel := context.WithTimeout(ctx, ledgerQueryBudget)
		defer cancel()
		members, err := v.s.PublicMembers(query, v.allowed)
		if err != nil {
			v.cachedAt, v.cachedErr = now, err
			return PublicData{}, err
		}
		data := v.cache
		data.Participants = nil
		for _, p := range v.cache.Participants {
			for _, m := range members {
				if p.Host == m.Host {
					p.PublicMember = m
					data.Participants = append(data.Participants, p)
					break
				}
			}
		}
		data.Healthy = v.ready != nil && v.ready(query) == nil
		return data, nil
	}
	data := PublicData{Observed: now, Start: now.Truncate(time.Hour).Add(-23 * time.Hour), Version: version.Version}
	query, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	v.cachedAt = now
	var err error
	data.Participants, err = v.s.SourceHistory(query, now, v.allowed)
	if err != nil {
		v.cachedErr = err
		return data, err
	}
	data.Healthy = v.ready != nil && v.ready(query) == nil
	data.History, err = v.s.DeliveryHistory(query, now)
	if err != nil {
		v.cachedErr = err
		return data, err
	}
	v.cache = data
	v.cachedAt = now
	v.cachedErr = nil
	return data, nil
}
func (v *server) render(w http.ResponseWriter, status int, p page) {
	p.ManualApproval = v.s != nil && v.s.ManualApproval()
	if p.Login || p.Admin {
		// no-referrer can turn the Origin of a same-origin form POST into null.
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := v.template.ExecuteTemplate(w, "page.html", p); err != nil {
		slog.Warn("page rendering failed")
	}
}
func (v *server) public(w http.ResponseWriter, r *http.Request) {
	data, err := v.snapshot(r.Context())
	code := 200
	if err != nil || !data.Healthy {
		code = 503
	}
	u, _ := url.Parse(v.base)
	p := page{PublicData: data, Base: v.base, Handle: federation.RelayUsername + "@" + u.Hostname(), Scale: 1, Enabled: v.auth != nil}
	for _, m := range data.Participants {
		for _, n := range m.Hourly {
			p.Scale = max(p.Scale, n)
		}
		for _, n := range m.Received {
			p.Scale = max(p.Scale, n)
		}
	}
	sent := make([]int, len(data.History))
	failed := make([]int, len(data.History))
	p.GlobalScale = 1
	for i, h := range data.History {
		sent[i] = h.Sent
		failed[i] = h.Failed
		p.GlobalScale = max(p.GlobalScale, h.Sent, h.Failed)
		p.TotalSent += h.Sent
		p.TotalFailed += h.Failed
	}
	p.SentPoints = chartPoints(sent, p.GlobalScale)
	p.FailedPoints = chartPoints(failed, p.GlobalScale)
	received := make([]int, len(data.History))
	pending := make([]*float64, len(data.History))
	queued := make([]*float64, len(data.History))
	latency := make([]*float64, len(data.History))
	p.ReceiveScale = 1
	p.QueueScale = 1
	p.LatencyScale = 1
	for i, h := range data.History {
		received[i] = h.Accepted
		p.TotalReceived += h.Accepted
		p.ReceiveScale = max(p.ReceiveScale, h.Accepted)
		if h.Pending != nil {
			value := float64(*h.Pending)
			pending[i] = &value
			p.QueueScale = max(p.QueueScale, *h.Pending)
		}
		if h.Queued != nil {
			value := float64(*h.Queued)
			queued[i] = &value
			p.QueueScale = max(p.QueueScale, *h.Queued)
		}
		if h.Sent > 0 {
			value := h.AverageSeconds
			latency[i] = &value
			p.LatencyScale = max(p.LatencyScale, value)
		}
	}
	p.ReceivedPoints = chartPoints(received, p.ReceiveScale)
	p.PendingSegments = sparsePoints(pending, float64(p.QueueScale))
	p.QueuedSegments = sparsePoints(queued, float64(p.QueueScale))
	p.LatencySegments = sparsePoints(latency, p.LatencyScale)
	if err != nil {
		p.Error = "ステータスを取得できません。時間をおいて再確認してください。"
	}
	v.render(w, code, p)
}
func sparsePoints(values []*float64, scale float64) []string {
	var result, current []string
	flush := func() {
		if len(current) == 1 {
			current = append(current, current[0])
		}
		if len(current) > 0 {
			result = append(result, strings.Join(current, " "))
			current = nil
		}
	}
	for i, v := range values {
		if v == nil {
			flush()
			continue
		}
		current = append(current, fmt.Sprintf("%.1f,%.1f", 10+float64(i)*320/23, 66-*v*56/max(scale, 1)))
	}
	flush()
	return result
}
func (v *server) status(w http.ResponseWriter, r *http.Request) {
	d, err := v.snapshot(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(503)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "unavailable"})
		return
	}
	if !d.Healthy {
		w.WriteHeader(503)
	}
	_ = json.NewEncoder(w).Encode(d)
}
func (v *server) readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if v.s.Ping(ctx) != nil || v.ready == nil || v.ready(ctx) != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte("ok\n"))
}
func (v *server) admin(w http.ResponseWriter, r *http.Request) {
	p := page{Admin: true, Base: v.base, CSRF: CSRF(r), View: r.URL.Query().Get("view"), PublicData: PublicData{Version: version.Version}, Listing: map[string]bool{}}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var err error
	switch p.View {
	case "members":
		p.MemberState = r.URL.Query().Get("state")
		p.DetailHost = r.URL.Query().Get("host")
		switch p.MemberState {
		case "", "pending", "approved", "suspended", "left":
		default:
			http.Error(w, "invalid state", 400)
			return
		}
		p.Members, err = v.s.Members(ctx)
		selected := p.Members[:0]
		for _, member := range p.Members {
			if member.State == "pending" {
				p.PendingRequests++
			}
			if (p.DetailHost == "" || member.Host == p.DetailHost) && (p.MemberState == "" || member.State == p.MemberState) {
				selected = append(selected, member)
			}
		}
		p.Members = selected
		if err == nil && p.DetailHost != "" && len(selected) != 1 {
			http.NotFound(w, r)
			return
		}
		if err == nil {
			p.Mutual, err = v.s.MutualStates(ctx)
		}
		if err == nil {
			p.AcceptStates, err = v.s.AcceptStates(ctx)
		}
		if err == nil {
			p.MembershipEvents, err = v.s.MembershipEvents(ctx)
		}
		if err == nil {
			p.ActorCancellations, err = v.s.ActorCancellations(ctx)
		}
		if err == nil && p.DetailHost != "" {
			actor := selected[0].Actor
			events := p.MembershipEvents[:0]
			for _, event := range p.MembershipEvents {
				if event.Actor == actor {
					events = append(events, event)
				}
			}
			p.MembershipEvents = events
			cancellations := p.ActorCancellations[:0]
			for _, event := range p.ActorCancellations {
				if event.Actor == actor {
					cancellations = append(cancellations, event)
				}
			}
			p.ActorCancellations = cancellations
		}
		if err == nil {
			p.Restrictions, err = v.s.MemberRestrictions(ctx)
		}
		if err == nil {
			var public []store.PublicMember
			public, err = v.s.PublicMembers(ctx)
			for _, m := range public {
				p.Listing[m.Host] = true
			}
		}
	case "deliveries":
		state := r.URL.Query().Get("state")
		if state == "" {
			state = "dead"
		}
		switch state {
		case "pending", "queued", "sent", "dead", "cancelled":
			p.DeliveryState = state
			p.Deliveries, err = v.s.Deliveries(ctx, state, 100)
		default:
			http.Error(w, "invalid state", 400)
			return
		}
	case "recovery":
	case "":
		p.View = "overview"
		fallthrough
	case "overview":
		if count, countErr := v.s.PendingMemberCount(ctx); countErr == nil {
			p.PendingRequests = count
		} else {
			p.PendingRequests = -1
		}
		if v.outbound != nil {
			p.Proxy = v.outbound.Snapshot()
		}
		var ledger ledgerSample
		ledger, err = v.ledgerSnapshot(ctx)
		p.LedgerObserved, p.LedgerStale = ledger.observed, err != nil
		if err != nil {
			p.Error = "台帳集計を取得できません。最後の正常値がある場合は古い観測値を表示しています。"
			err = nil
		}
		p.Stats, p.Oldest, p.Lifecycle, p.ProxyWaiting = ledger.stats, ledger.oldest, ledger.lifecycle, ledger.waiting
		p.OriginalVerified = telemetry.OriginalVerified.Load()
		p.OriginalInvalid = telemetry.OriginalInvalid.Load()
		p.OriginalUnsupported = telemetry.OriginalUnsupported.Load()
		p.LoopRejected = telemetry.LifecycleLoop.Load()
		p.FetchTemporary = telemetry.FetchTemporary.Load()
		p.FetchPermanent = telemetry.FetchPermanent.Load()
		p.NormalizationLimited = telemetry.NormalizationLimited.Load()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "administration temporarily unavailable", 503)
		return
	}
	v.render(w, 200, p)
}

type mutualForm struct {
	Mode, Inbox, Target, FollowID, ReverseID string
}

func readMutualForm(r *http.Request) mutualForm {
	return mutualForm{Mode: r.PostForm.Get("mode"), Inbox: r.PostForm.Get("inbox"), Target: r.PostForm.Get("target"), FollowID: r.PostForm.Get("follow"), ReverseID: r.PostForm.Get("reverse")}
}

func (v *server) validateAction(r *http.Request) (string, string, error) {
	op, arg := r.PostForm.Get("action"), r.PostForm.Get("argument")
	switch op {
	case "approve", "reject", "suspend", "unblock", "listing-show", "listing-hide", "mutual-approve", "mutual-reject", "mutual-end", "mutual-abandon":
		host := federation.Host(arg)
		permitted := v.allowed[host]
		if !permitted && v.s != nil && !strings.HasPrefix(op, "mutual-") {
			var err error
			permitted, err = v.s.HostPermitted(r.Context(), v.allowed, host)
			if err != nil {
				return "", "", err
			}
		}
		if host == "" || (!permitted && op != "suspend" && op != "listing-hide") {
			return "", "", fmt.Errorf("not invited")
		}
	case "retry", "mutual-retry":
		if len(arg) != 64 {
			return "", "", fmt.Errorf("invalid delivery")
		}
	default:
		return "", "", fmt.Errorf("unknown action")
	}
	return op, arg, nil
}
func (v *server) confirm(w http.ResponseWriter, r *http.Request) {
	op, arg, err := v.validateAction(r)
	if err != nil {
		http.Error(w, "invalid operation", 400)
		return
	}
	p := page{Admin: true, Confirm: true, Base: v.base, CSRF: CSRF(r), Action: op, Argument: arg, Generation: r.PostForm.Get("generation"), MutualForm: readMutualForm(r), PublicData: PublicData{Version: version.Version}}
	p.ActionLabel = map[string]string{
		"approve": "参加を承認", "reject": "参加を拒否", "suspend": "通信を遮断", "unblock": "通信遮断を解除",
		"listing-show": "公開一覧に掲載", "listing-hide": "掲載を解除", "retry": "配送を再投入", "mutual-retry": "配送を再投入",
		"mutual-approve": "相互購読を承認", "mutual-reject": "相互購読を拒否", "mutual-end": "相互購読を終了", "mutual-abandon": "解除処理を打ち切る",
	}[op]
	p.Danger = op == "suspend" || op == "reject" || op == "mutual-reject" || op == "mutual-end" || op == "mutual-abandon"
	p.View = "members"
	if op == "retry" || op == "mutual-retry" {
		p.View = "deliveries"
	} else {
		p.DetailHost = federation.Host(arg)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		members, e := v.s.Members(ctx)
		if e != nil {
			http.Error(w, "administration temporarily unavailable", 503)
			return
		}
		for _, m := range members {
			if m.Actor == arg {
				p.CurrentState = map[string]string{"pending": "承認待ち", "approved": "承認済み", "left": "退会済み", "suspended": "参加停止中"}[m.State]
				break
			}
		}
	}
	v.render(w, 200, p)
}
func (v *server) action(w http.ResponseWriter, r *http.Request) {
	op, arg, err := v.validateAction(r)
	if err != nil {
		http.Error(w, "invalid operation", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	switch op {
	case "mutual-approve", "mutual-reject", "mutual-end", "mutual-abandon":
		f := readMutualForm(r)
		m := store.Member{Actor: arg, Host: federation.Host(arg), Inbox: f.Inbox, Target: f.Target, FollowID: f.FollowID}
		var generation []int
		if op == "mutual-abandon" {
			g, e := strconv.Atoi(r.PostForm.Get("generation"))
			if e != nil || g < 0 {
				http.Error(w, "invalid generation", 400)
				return
			}
			generation = []int{g}
		}
		err = v.s.MutualAction(ctx, strings.TrimPrefix(op, "mutual-"), m, f.Mode, f.ReverseID, generation...)
	case "approve":
		err = v.s.Approve(ctx, arg)
	case "reject":
		err = v.s.Reject(ctx, arg)
	case "suspend":
		err = v.s.Suspend(ctx, arg)
	case "unblock":
		err = v.s.Unblock(ctx, arg)
	case "listing-show":
		if r.PostForm.Get("consent") != "confirmed" {
			http.Error(w, "listing consent required", 400)
			return
		}
		err = v.s.SetPublicListing(ctx, arg, true)
	case "listing-hide":
		err = v.s.SetPublicListing(ctx, arg, false)
	case "retry", "mutual-retry":
		generation, e := strconv.Atoi(r.PostForm.Get("generation"))
		if e != nil || generation < 0 {
			http.Error(w, "invalid generation", 400)
			return
		}
		if op == "mutual-retry" {
			f := readMutualForm(r)
			err = v.s.RetryMutual(ctx, arg, generation, f.FollowID, f.ReverseID)
		} else {
			err = v.s.RetryGeneration(ctx, arg, generation)
		}
	}
	if err != nil {
		slog.Warn("admin action failed", "action", op)
		var refusal store.RetryRefusal
		if errors.As(err, &refusal) {
			http.Error(w, string(refusal), 409)
			return
		}
		http.Error(w, "operation could not be applied; refresh current state", 409)
		return
	}
	v.mu.Lock()
	v.cachedAt = time.Time{}
	v.mu.Unlock()
	slog.Info("admin action completed", "action", op)
	http.Redirect(w, r, "/admin", 303)
}
func (v *server) metrics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	ledger, err := v.ledgerSnapshot(ctx)
	stats, age, lifecycle, waiting := ledger.stats, ledger.oldest, ledger.lifecycle, ledger.waiting
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	success := 1
	if err != nil {
		success = 0
	}
	fmt.Fprintf(w, "fedispan_ledger_sample_success %d\n", success)
	fmt.Fprintf(w, "fedispan_ledger_sample_stale %d\n", 1-success)
	busy, available := 0, 0
	if errors.Is(err, errLedgerSampling) {
		busy = 1
	}
	if !ledger.observed.IsZero() {
		available = 1
	}
	fmt.Fprintf(w, "fedispan_ledger_sample_in_progress %d\n", busy)
	fmt.Fprintf(w, "fedispan_ledger_sample_available %d\n", available)
	if !ledger.attempted.IsZero() {
		fmt.Fprintf(w, "fedispan_ledger_sample_attempt_timestamp_seconds %d\n", ledger.attempted.Unix())
	}
	telemetry.Write(w)
	if v.outbound != nil {
		v.outbound.WriteMetrics(w)
	}
	if ledger.observed.IsZero() {
		return
	}
	fmt.Fprintf(w, "fedispan_ledger_sample_timestamp_seconds %d\n", ledger.observed.Unix())
	fmt.Fprintf(w, "fedispan_ledger_sample_age_seconds %.3f\n", time.Since(ledger.observed).Seconds())
	fmt.Fprintln(w, "# TYPE fedispan_deliveries gauge")
	for _, state := range []string{"pending", "queued", "sent", "dead", "cancelled"} {
		fmt.Fprintf(w, "fedispan_deliveries{state=%q} %d\n", state, stats[state])
	}
	fmt.Fprintln(w, "# TYPE fedispan_oldest_outstanding_seconds gauge")
	fmt.Fprintf(w, "fedispan_oldest_outstanding_seconds %d\n", age)
	fmt.Fprintln(w, "# TYPE fedispan_lifecycle_inbox_gone_total counter")
	for name, count := range lifecycle {
		fmt.Fprintf(w, "fedispan_lifecycle_%s %d\n", name, count)
	}
	if v.outbound != nil {
		fmt.Fprintf(w, "fedispan_proxy_waiting_deliveries %d\n", waiting)
	}
}
