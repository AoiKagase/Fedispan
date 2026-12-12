package webui

import (
	"context"
	"example.com/fedispan/internal/store"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActorCancellationProgressRequiresAuthentication(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "progress.sqlite"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err = s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, jobErr := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if jobErr != nil || len(jobs) == 0 {
		t.Fatal("accept fixture", jobErr)
	}
	for _, job := range jobs {
		if err := s.Finish(ctx, job, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 65; i++ {
		c := store.IncomingActivity{CanonicalVerified: true, ID: fmt.Sprintf("https://source.example/create/%d", i), Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: fmt.Sprintf("https://source.example/note/%d", i), Mode: "reference", Public: true, Version: time.Now()}
		if err = s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	d := store.IncomingActivity{ID: "https://source.example/delete-actor", Actor: "https://source.example/alice", Author: "https://source.example/alice", Object: "https://source.example/alice", Host: "source.example", Kind: "Delete", Mode: "reference"}
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	hash, err := PasswordHash("test-only-password-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://relay.example", map[string]bool{"source.example": true, "destination.example": true}, func(context.Context) error { return nil }, hash, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin?view=members", "/admin/metrics"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://relay.example"+path, nil))
		if w.Code != 303 || strings.Contains(w.Body.String(), d.Actor) {
			t.Fatal("unauthenticated progress exposed", w.Code)
		}
	}
	login := httptest.NewRequest("POST", "https://relay.example/admin/login", strings.NewReader(url.Values{"password": {"test-only-password-long-enough"}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Header.Set("Origin", "https://relay.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, login)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatal("login", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	get := func(path string) string {
		r := httptest.NewRequest("GET", "https://relay.example"+path, nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	body := get("/admin?view=members")
	if !strings.Contains(body, "取消処理中") || !strings.Contains(body, d.Actor) {
		t.Fatal("pending progress missing")
	}
	metrics := get("/admin/metrics")
	if !strings.Contains(metrics, "fedispan_lifecycle_actor_cancellation_pending 1") || strings.Contains(metrics, d.Actor) {
		t.Fatal("missing or unsafe pending metric")
	}
	for _, metric := range []string{"actor_notification_expired_recipients", "actor_notification_expanded_recipients", "actor_notification_queued_deliveries", "actor_notification_sent_deliveries", "actor_notification_dead_deliveries", "actor_notification_cancelled_deliveries"} {
		if !strings.Contains(metrics, "fedispan_lifecycle_"+metric+" 0") {
			t.Fatal("notification metric missing", metric)
		}
	}
	for n := 0; n < 100; n++ {
		if err = s.AdvanceActorDeletions(ctx, 128); err != nil {
			t.Fatal(err)
		}
		stats, err := s.AggregateLifecycle(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats["actor_cancellation_pending"]+stats["actor_notification_pending"] == 0 {
			break
		}
	}
	if !strings.Contains(get("/admin?view=members"), "ローカル整理完了") {
		t.Fatal("completed local status missing")
	}
	body = get("/admin?view=members")
	for _, text := range []string{"通知候補の確認完了", "原本期限切れ・未展開の宛先: 0", "展開済み: 1 / 投入待ち: 1 / queued: 0 / sent: 0 / dead: 0 / cancelled: 0"} {
		if !strings.Contains(body, text) {
			t.Fatal("notification outcomes missing", text)
		}
	}
}
