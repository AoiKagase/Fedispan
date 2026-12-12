package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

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
	key, err := readKey(keyPath)
	if err != nil {
		return store.InvitationReport{}, fmt.Errorf("invitation check unavailable: actor key unreadable")
	}
	sum := sha256.Sum256([]byte(federation.PublicPEM(key)))
	return store.AuditInvitations(ctx, dbPath, c.BaseURL, hex.EncodeToString(sum[:]), invitedHosts(c))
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
