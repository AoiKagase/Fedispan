package webui

import (
	"context"
	"example.com/fedispan/internal/store"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMutualAdmin(t *testing.T) {
	const base = "https://relay.example"
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Host: "peer.example", Actor: "https://peer.example/user", Inbox: "https://peer.example/user/inbox", Target: base + "/actor", FollowID: "https://peer.example/f"}
	if err := s.SubscribeMutual(ctx, m, "mutual_account"); err != nil {
		t.Fatal(err)
	}
	var v *server
	h, err := New(s, base, map[string]bool{m.Host: true}, func(context.Context) error { return nil }, "", http.NotFoundHandler(), func(x *server) { v = x })
	if err != nil {
		t.Fatal(err)
	}
	show := func() string {
		w := httptest.NewRecorder()
		v.admin(w, httptest.NewRequest("GET", base+"/admin?view=members", nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if body := show(); !strings.Contains(body, "mutual-approve") || !strings.Contains(body, m.FollowID) {
		t.Fatal("missing bound approval")
	}
	r := httptest.NewRequest("POST", base+"/admin/action", nil)
	r.PostForm = url.Values{"action": {"mutual-approve"}, "argument": {m.Actor}, "follow": {m.FollowID}, "mode": {"mutual_account"}, "target": {m.Target}, "inbox": {m.Inbox}}
	w := httptest.NewRecorder()
	v.confirm(w, r)
	if !strings.Contains(w.Body.String(), "指定本人") || !strings.Contains(w.Body.String(), m.Inbox) {
		t.Fatal("scope missing")
	}
	r.PostForm.Set("follow", m.FollowID+"2")
	w = httptest.NewRecorder()
	v.action(w, r)
	if w.Code != 409 {
		t.Fatal("stale approval", w.Code)
	}
	r.PostForm.Set("follow", m.FollowID)
	w = httptest.NewRecorder()
	v.action(w, r)
	if w.Code != 303 {
		t.Fatal("approval", w.Code)
	}
	if body := show(); !strings.Contains(body, "waiting_accept") || strings.Contains(body, "listing-show") {
		t.Fatal("account display")
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Accept" {
			if err := s.Finish(ctx, j, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if body := show(); !strings.Contains(body, "通常配送待機中") || strings.Contains(body, "配送可能") {
		t.Fatal("Accept alone must not enable delivery")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", base+"/", nil))
	if strings.Contains(w.Body.String(), m.Host) {
		t.Fatal("public disclosure")
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("reverse follow", err)
	}
	ok, err := s.BeginAttempt(ctx, jobs[0])
	if err != nil || !ok {
		t.Fatal("begin follow", err)
	}
	s.EndAttempt(jobs[0])
	states, err := s.MutualStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reverse := states[m.Actor].ReverseID
	if err := s.MutualAction(ctx, "end", m, "mutual_account", reverse); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("reverse undo", err, len(jobs))
	}
	if err := s.Finish(ctx, jobs[0], "dead", "failure"); err != nil {
		t.Fatal(err)
	}
	if body := show(); !strings.Contains(body, "mutual-abandon") || !strings.Contains(body, `name="generation" value="0"`) {
		t.Fatal("missing generation")
	}
	r.PostForm.Set("action", "mutual-abandon")
	r.PostForm.Set("reverse", reverse)
	w = httptest.NewRecorder()
	v.action(w, r)
	if w.Code != 400 {
		t.Fatal("missing generation", w.Code)
	}
	r.PostForm.Set("generation", "1")
	w = httptest.NewRecorder()
	v.action(w, r)
	if w.Code != 409 {
		t.Fatal("wrong generation", w.Code)
	}
	r.PostForm.Set("generation", "0")
	w = httptest.NewRecorder()
	v.confirm(w, r)
	if !strings.Contains(w.Body.String(), "配送世代 0") {
		t.Fatal("generation confirmation")
	}
	w = httptest.NewRecorder()
	v.action(w, r)
	if w.Code != 303 {
		t.Fatal("abandon", w.Code)
	}
}
