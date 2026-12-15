package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
	_ "modernc.org/sqlite"
)

func TestPublicStatusPrivacyAndDisabledAdmin(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: "https://hidden.example/private-actor", Host: "hidden.example", Inbox: "https://hidden.example/private-inbox", FollowID: "https://hidden.example/follow", Target: "https://fedispan.example/actor"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "https://fedispan.example", nil, func(context.Context) error { return nil }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/api/status", "/readyz"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example"+path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "hidden.example") {
			t.Fatal("unlisted participant exposed")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/admin", nil))
	if w.Code != 404 {
		t.Fatal("unconfigured admin enabled")
	}
	if err := s.SetPublicListing(ctx, m.Actor, true); err != nil {
		t.Fatal(err)
	}
	h, err = New(s, "https://fedispan.example", map[string]bool{"hidden.example": true}, func(context.Context) error { return nil }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "hidden.example") || !strings.Contains(w.Body.String(), "handler@fedispan.example") || !strings.Contains(w.Body.String(), "/actor") {
		t.Fatal("public chart or join instructions missing", w.Code)
	}
	h, err = New(s, "https://fedispan.example", nil, func(context.Context) error { return errors.New("private infrastructure detail") }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/api/status", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "private infrastructure") {
		t.Fatal("failed readiness leaked details or appeared healthy")
	}
}

func TestReadinessQueueFailure(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ready.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := New(s, "https://relay.example", nil, func(context.Context) error { return errors.New("fixture queue failure") }, "", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://relay.example/readyz", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "fixture") {
		t.Fatal(w.Code)
	}
}

func TestStatusAndConsolePresentation(t *testing.T) {
	ctx := context.Background()
	const base = "https://relay.example"
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "presentation.sqlite3"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Host: "peer.example", Actor: "https://peer.example/actor", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/follow", Target: base + "/actor"}
	if err := s.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	var v *server
	_, err = New(s, base, map[string]bool{m.Host: true}, func(context.Context) error { return nil }, "", http.NotFoundHandler(), func(x *server) { v = x })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/", []string{"時間別の集計", "リレーの稼働状況", "時刻 JST", `aria-labelledby="tab-delivery"`}},
		{"/admin?view=members", []string{"承認待ち 1 件", "<details><summary>参加解除履歴", `href="/admin?view=members" aria-current="page"`}},
		{"/admin?view=deliveries", []string{`state=dead" aria-current="page"`}},
		{"/admin?view=deliveries&state=sent", []string{`state=sent" aria-current="page"`}},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", base+tc.path, nil)
		if tc.path == "/" {
			v.public(w, r)
		} else {
			v.admin(w, r)
		}
		for _, want := range tc.want {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s: missing %q", tc.path, want)
			}
		}
	}
	w := httptest.NewRecorder()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	v.public(w, httptest.NewRequest("GET", base+"/", nil).WithContext(cancelled))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "状態を確認できません") || strings.Contains(w.Body.String(), "正常に稼働") || strings.Contains(w.Body.String(), "時間別の集計") || strings.Contains(w.Body.String(), "0001-01-01") {
		t.Fatal("unavailable status displayed as observed data")
	}
}

func TestPublicStatusMetricsAndRegistration(t *testing.T) {
	const base = "https://relay.example"
	var v *server
	_, err := New(nil, base, nil, nil, "", http.NotFoundHandler(), func(x *server) { v = x })
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	data := PublicData{Healthy: true, Observed: now, Start: now.Truncate(time.Hour).Add(-23 * time.Hour)}
	source := store.PublicSource{PublicMember: store.PublicMember{Host: "alpha.example", Software: "Mastodon", Registration: "open"}}
	for i := 0; i < 24; i++ {
		n := 10 + i*i/4
		source.Received = append(source.Received, n)
		source.Hourly = append(source.Hourly, 2*n)
		source.ReceivedTotal += n
		source.Total += 2 * n
		data.History = append(data.History, store.DeliveryHour{Hour: data.Start.Add(time.Duration(i) * time.Hour).Unix(), Accepted: n, Sent: 2 * n, AverageSeconds: 1.5})
	}
	data.Participants = []store.PublicSource{source}

	w := httptest.NewRecorder()
	v.render(w, http.StatusOK, page{
		PublicData: data, Base: base, Handle: "handler@relay.example", Enabled: true,
		Scale: 300, GlobalScale: 300, ReceiveScale: 150, QueueScale: 1, LatencyScale: 2,
		SentPoints: chartPoints(source.Hourly, 300), ReceivedPoints: chartPoints(source.Received, 150),
		FailedPoints:  chartPoints(make([]int, 24), 300),
		TotalReceived: source.ReceivedTotal, TotalSent: source.Total,
	})
	body := w.Body.String()
	for _, want := range []string{"リレーは正常に稼働しています", "最終観測", "過去24時間の推移", "平均配送時間", "アカウント登録", "登録受付中", "未計測", `href="#join"`, `id="join"`, `class="volume incoming"`, `class="volume good"`, "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(body, `role="tabpanel"`) != 4 {
		t.Error("expected four metric panels")
	}
}
