package main

import (
	"context"
	"errors"
	"strconv"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

func peerSettings(c Config) map[string]store.PeerSetting {
	peers := make(map[string]store.PeerSetting, len(c.MutualPeers))
	for _, p := range c.MutualPeers {
		target := c.BaseURL + "/actor"
		if p.IncomingTarget == "public" {
			target = federation.Public
		}
		peers[federation.Host(p.Actor)] = store.PeerSetting{Actor: p.Actor, Mode: p.Mode, Target: target}
	}
	return peers
}

func mutualCommand(ctx context.Context, s *store.Store, c Config, args []string) error {
	usage := errors.New("usage: mutual status | mutual approve|reject ACTOR INBOX TARGET MODE FOLLOW_ID | mutual abandon ACTOR INBOX TARGET MODE FOLLOW_ID REVERSE_ID UNDO_GENERATION | mutual end ACTOR INBOX TARGET MODE FOLLOW_ID REVERSE_ID | mutual retry DELIVERY_ID GENERATION FOLLOW_ID REVERSE_ID")
	if len(args) == 1 && args[0] == "status" {
		states, err := s.MutualStates(ctx)
		if err != nil {
			return err
		}
		return printJSON(states)
	}
	if len(args) == 5 && args[0] == "retry" {
		g, err := strconv.Atoi(args[2])
		if err != nil || g < 0 || args[3] == "" || args[4] == "" {
			return usage
		}
		if err := s.ValidateMutual(ctx, peerSettings(c)); err != nil {
			return err
		}
		reverse := args[4]
		if reverse == "-" {
			reverse = ""
		}
		return s.RetryMutual(ctx, args[1], g, args[3], reverse)
	}
	var reverse string
	var generation []int
	switch {
	case len(args) == 6 && (args[0] == "approve" || args[0] == "reject"):
	case len(args) == 8 && args[0] == "abandon" && args[6] != "":
		g, err := strconv.Atoi(args[7])
		if err != nil || g < 0 {
			return usage
		}
		generation = []int{g}
		reverse = args[6]
	case len(args) == 7 && args[0] == "end" && args[6] != "":
		reverse = args[6]
	default:
		return usage
	}
	m := store.Member{Actor: args[1], Host: federation.Host(args[1]), Inbox: args[2], Target: args[3], FollowID: args[5]}
	if peerSettings(c)[m.Host] != (store.PeerSetting{Actor: m.Actor, Mode: args[4], Target: m.Target}) || m.FollowID == "" || !invitedHosts(c)[m.Host] {
		return errors.New("mutual invitation mismatch")
	}
	return s.MutualAction(ctx, args[0], m, args[4], reverse, generation...)
}
