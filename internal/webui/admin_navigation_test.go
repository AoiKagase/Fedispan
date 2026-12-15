package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"example.com/fedispan/internal/store"
)

func TestAdminNavigation(t *testing.T) {
	const base = "https://relay.example"
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v *server
	_, err = New(s, base, map[string]bool{"sora.example": true, "umi.example": true}, func(context.Context) error { return nil }, "", http.NotFoundHandler(), func(x *server) { v = x })
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string, status int, want ...string) string {
		t.Helper()
		w := httptest.NewRecorder()
		v.admin(w, httptest.NewRequest("GET", base+"/admin"+path, nil))
		if w.Code != status {
			t.Fatalf("%s: status %d", path, w.Code)
		}
		for _, label := range want {
			if !strings.Contains(w.Body.String(), label) {
				t.Errorf("%s: missing %s", path, label)
			}
		}
		return w.Body.String()
	}
	get("", 200, "配送失敗・承認待ちはありません", "最も古い未完了配送")
	for _, host := range []string{"sora.example", "umi.example"} {
		u := "https://" + host
		if err := s.Subscribe(ctx, store.Member{Host: host, Actor: u + "/actor", Inbox: u + "/inbox", FollowID: u + "/follow", Target: base + "/actor"}, host == "umi.example"); err != nil {
			t.Fatal(err)
		}
	}
	get("", 200, "参加申請を見る", "state=pending")
	if strings.Contains(get("?view=members&state=pending", 200, "sora.example", "承認待ち 1 件"), "umi.example") {
		t.Fatal("approved host in pending list")
	}
	if strings.Contains(get("?view=members&host=umi.example", 200, "管理操作", "通信を遮断", "接続情報と識別子", "umi.example/follow"), "sora.example") {
		t.Fatal("unrelated host on detail page")
	}
	get("?view=members&host=absent.example", 404)
	get("?view=members&state=unknown", 400)
	get("?view=recovery", 200, "サービスを停止", "restore.json")
	get("?view=deliveries", 200, "失敗した配送", "直近100件")
	r := httptest.NewRequest("POST", base+"/admin/confirm", nil)
	r.PostForm = url.Values{"action": {"suspend"}, "argument": {"https://umi.example/actor"}}
	w := httptest.NewRecorder()
	v.confirm(w, r)
	for _, label := range []string{"通信を遮断しますか？", "再申請", "承認済み", "キャンセル", "通信を遮断する"} {
		if !strings.Contains(w.Body.String(), label) {
			t.Errorf("confirmation missing %s", label)
		}
	}
	get("?view=members&state=approved", 200, "umi.example")
}
