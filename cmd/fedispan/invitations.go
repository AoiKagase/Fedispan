package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

func invitedHosts(c Config) map[string]bool {
	allowed := make(map[string]bool, len(c.AllowedHosts))
	for _, host := range c.AllowedHosts {
		allowed[host] = true
	}
	return allowed
}

func inspectInvitations(ctx context.Context, c Config, dbPath, keyPath string) (store.InvitationReport, error) {
	saved, err := store.SnapshotFriendicaKey(ctx, dbPath)
	if err != nil {
		return store.InvitationReport{}, err
	}
	if _, err = checkedFriendicaKey(c.DataDir, saved); err != nil {
		return store.InvitationReport{}, err
	}
	key, err := readKey(keyPath)
	if err != nil {
		return store.InvitationReport{}, fmt.Errorf("invitation check unavailable: actor key unreadable")
	}
	sum := sha256.Sum256([]byte(federation.PublicPEM(key)))
	return store.AuditInvitationsWithPolicy(ctx, dbPath, c.BaseURL, hex.EncodeToString(sum[:]), invitedHosts(c), c.manualApproval())
}

func validateExclusionArgs(hosts []string) error {
	if len(hosts) == 0 {
		return fmt.Errorf("exclude-uninvited requires explicit hosts")
	}
	seen := map[string]bool{}
	for _, h := range hosts {
		if h == "" || h[0] == '-' || seen[h] || federation.Host("https://"+h) != h {
			return fmt.Errorf("invalid or repeated exclusion host")
		}
		seen[h] = true
	}
	return nil
}

func parseReverseAbandonment(args []string) (*store.ReverseAbandonment, error) {
	if len(args) == 0 || args[0] != "--force-abandon-reverse" {
		return nil, nil
	}
	usage := fmt.Errorf("usage: exclude-uninvited --force-abandon-reverse HOST FOLLOW_ID REVERSE_ID UNDO_DELIVERY_ID UNDO_GENERATION")
	if len(args) != 6 || validateExclusionArgs(args[1:2]) != nil || args[2] == "" || args[3] == "" || args[4] == "" {
		return nil, usage
	}
	g, err := strconv.ParseUint(args[5], 10, strconv.IntSize-1)
	if err != nil {
		return nil, usage
	}
	return &store.ReverseAbandonment{Host: args[1], Follow: args[2], Reverse: args[3], Delivery: args[4], Generation: int(g)}, nil
}
