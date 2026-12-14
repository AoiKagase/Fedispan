package webui

import (
	"context"
	"example.com/fedispan/internal/store"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
)

func TestManualApprovalAdminActions(t *testing.T) {
	t.Run("regular", func(t *testing.T) { testManualApprovalAdminActions(t, "https://relay.example/actor") })
	t.Run("friendica", func(t *testing.T) { testManualApprovalAdminActions(t, "https://relay.example/friendica/actor") })
}

func testManualApprovalAdminActions(t *testing.T, target string) {
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.sqlite3"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.EnableManualApproval()
	v := &server{s: s, allowed: map[string]bool{}}
	for _, op := range []string{"approve", "reject"} {
		host := op + ".example"
		base := "https://" + host
		m := store.Member{Host: host, Actor: base + "/actor", Inbox: base + "/inbox", FollowID: base + "/follow", Target: target}
		r := httptest.NewRequest("POST", "https://relay.example/admin/action", nil)
		r.PostForm = url.Values{"action": {op}, "argument": {m.Actor}}
		if _, _, err := v.validateAction(r); err == nil {
			t.Fatal("unknown host")
		}
		if err := s.Subscribe(ctx, m, false); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		v.action(w, r)
		if w.Code != 303 {
			t.Fatal(op, w.Code)
		}
		if ok, err := s.ApprovedHost(ctx, host); err != nil || ok != (op == "approve") {
			t.Fatal(op, ok, err)
		}
	}
}
