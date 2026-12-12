package config

import (
	"errors"
	"strings"

	"example.com/fedispan/internal/federation"
)

type MutualPeer struct {
	Actor          string `json:"actor"`
	Mode           string `json:"mode"`
	IncomingTarget string `json:"incoming_target"`
}

func ValidateMutualPeers(peers []MutualPeer, base string, allowed []string) error {
	available := make(map[string]bool, len(allowed))
	for _, host := range allowed {
		available[host] = true
	}
	for _, p := range peers {
		host := federation.Host(p.Actor)
		if host == "" || host == federation.Host(base) || !available[host] || strings.ContainsAny(p.Actor, "# \t\r\n") {
			return errors.New("mutual_peers requires distinct invited remote HTTPS actors")
		}
		delete(available, host)
		if p.Mode != "mutual_server" && p.Mode != "mutual_account" ||
			p.IncomingTarget != "actor" && !(p.IncomingTarget == "public" && p.Mode == "mutual_server") {
			return errors.New("invalid mutual_peers mode or incoming_target")
		}
	}
	return nil
}
