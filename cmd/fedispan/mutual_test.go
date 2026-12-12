package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/fedispan/internal/store"
)

func TestMutualCommand(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"base_url":"https://relay.example","allowed_hosts":["peer.example"],"mutual_peers":[{"actor":"https://peer.example/user","mode":"mutual_account","incoming_target":"actor"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := load(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, filepath.Join(dir, "test.db"), c.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := store.Member{Actor: c.MutualPeers[0].Actor, Host: "peer.example", Target: c.BaseURL + "/actor", Inbox: "https://peer.example/user/inbox", FollowID: "https://peer.example/f"}
	const mode = "mutual_account"
	if err := s.SubscribeMutual(ctx, m, mode); err != nil {
		t.Fatal(err)
	}
	if err := mutualCommand(ctx, s, c, []string{"approve", m.Actor, m.Inbox, m.Target, mode, m.FollowID}); err != nil {
		t.Fatal(err)
	}
	states, err := s.MutualStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"end", m.Actor, m.Inbox, m.Target, mode, m.FollowID, "https://relay.example/other"}
	if err := mutualCommand(ctx, s, c, args); err == nil {
		t.Fatal("stale reverse")
	}
	args[6] = states[m.Actor].ReverseID
	args[0] = "abandon"
	for _, bad := range [][]string{args, append(args, "-1"), append(args, "invalid")} {
		if err := mutualCommand(ctx, s, c, bad); err == nil || !strings.Contains(err.Error(), "UNDO_GENERATION") {
			t.Fatal("generation must be required", err)
		}
	}
	args[0] = "end"
	if err := mutualCommand(ctx, s, c, args); err != nil {
		t.Fatal(err)
	}
}
