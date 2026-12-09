package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPublicListingRequiresConsentAndApproval(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := Member{Actor: "https://remote.example/actor", Host: "remote.example", Inbox: "https://remote.example/inbox", FollowID: "https://remote.example/follow", Target: "https://fedispan.example/actor"}
	if err := s.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	assertCount := func(want int) {
		t.Helper()
		got, err := s.PublicMembers(ctx)
		if err != nil || len(got) != want {
			t.Fatalf("public participants: %v %v", got, err)
		}
	}
	assertCount(0)
	if err := s.Approve(ctx, m.Actor); err != nil {
		t.Fatal(err)
	}
	assertCount(0)
	if err := s.SetPublicListing(ctx, m.Actor, true); err != nil {
		t.Fatal(err)
	}
	assertCount(1)
	if err := s.Suspend(ctx, m.Actor); err != nil {
		t.Fatal(err)
	}
	assertCount(0)
}
