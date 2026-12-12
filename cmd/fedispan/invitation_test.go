package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"example.com/fedispan/internal/store"
)

func TestServeRejectsExcludedBeforeKeyAndRedis(t *testing.T) {
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: "https://excluded.example/actor", Host: "excluded.example", Inbox: "https://excluded.example/inbox", FollowID: "https://excluded.example/follow", Target: "https://relay.example/actor"}
	if err = s.Subscribe(context.Background(), m, false); err != nil {
		t.Fatal(err)
	}
	err = serve(Config{}, s, filepath.Join(t.TempDir(), "missing-key"))
	if err == nil || !strings.Contains(err.Error(), "count=1") || strings.Contains(err.Error(), "excluded.example") || !strings.Contains(err.Error(), "check-invitations") || strings.Contains(err.Error(), "/actor") {
		t.Fatal("startup gate failed or exposed membership details", err)
	}
}
