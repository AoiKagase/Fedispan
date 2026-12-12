package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestManualApprovalRestartAndLimits(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.sqlite3")
	const base = "https://relay.example"
	s, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	s.EnableManualApproval()
	if err := s.BindIdentityKey(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	member := func(i int) Member {
		h := fmt.Sprintf("peer%d.example", i)
		u := "https://" + h
		return Member{Actor: u + "/actor", Host: h, Inbox: u + "/inbox", FollowID: u + "/follow", Target: base + "/actor"}
	}
	for i := 0; i < 25; i++ {
		if err := s.Subscribe(ctx, member(i), true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Subscribe(ctx, member(0), false); err != nil {
		t.Fatal("duplicate", err)
	}
	if err := s.Subscribe(ctx, member(25), false); !errors.Is(err, ErrApplicationLimit) {
		t.Fatal("pending limit", err)
	}
	if err := s.Approve(ctx, member(0).Actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, member(25), false); err != nil {
		t.Fatal("retry", err)
	}
	if err := s.SetPublicListing(ctx, member(0).Actor, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = nil
	report, err := AuditInvitationsWithPolicy(ctx, path, base, "fixture", nil, true)
	if err != nil || report.Gate() != nil {
		t.Fatal(report.Gate(), err)
	}
	s, err = Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	if s.CheckInvitations(ctx, nil) == nil {
		t.Fatal("invite-only rollback must reject unlisted hosts")
	}
	s.EnableManualApproval()
	if err := s.CheckInvitations(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if members, err := s.PublicMembers(ctx, map[string]bool{}); err != nil || len(members) != 1 {
		t.Fatal("listing", err, len(members))
	}
	if err := s.ValidateMutual(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 75; i++ {
		if err := s.Approve(ctx, member(i).Actor); err != nil {
			t.Fatal(err)
		}
		if i < 75 {
			if err := s.Subscribe(ctx, member(i+25), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Subscribe(ctx, member(100), false); !errors.Is(err, ErrApplicationLimit) {
		t.Fatal("active limit", err)
	}
}
