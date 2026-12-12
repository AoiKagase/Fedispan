package relay

import (
	"context"
	"database/sql"
	"example.com/fedispan/internal/store"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHealthIndependentOfDeliveryStats(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "health.db")
	s, err := store.Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := New(s, "https://relay.example", nil, nil, false).Routes()
	check := func(ctx context.Context, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil).WithContext(ctx))
		if w.Code != want {
			t.Fatal(w.Code, want)
		}
	}
	check(ctx, 200)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("ALTER TABLE deliveries RENAME TO hidden_deliveries"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Stats(ctx); err == nil {
		t.Fatal("stats fixture still available")
	}
	check(ctx, 200)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	check(cancelled, 503)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	check(ctx, 503)
}
