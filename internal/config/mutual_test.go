package config

import "testing"

func TestMutualPeers(t *testing.T) {
	const base = "https://relay.example"
	const actor = "https://peer.example/user"
	allowed := []string{"relay.example", "peer.example"}
	for _, p := range []MutualPeer{{actor, "mutual_account", "actor"}, {actor, "mutual_server", "actor"}, {actor, "mutual_server", "public"}} {
		if err := ValidateMutualPeers([]MutualPeer{p}, base, allowed); err != nil {
			t.Fatal(err)
		}
	}
	for _, peers := range [][]MutualPeer{
		{{actor, "mutual_account", "public"}},
		{{actor, "mutual_server", "other"}},
		{{actor, "one_way", "actor"}},
		{{actor, "mutual_account", "actor"}, {actor + "2", "mutual_server", "public"}},
		{{base + "/actor", "mutual_server", "public"}},
		{{"https://other.example/user", "mutual_server", "actor"}},
		{{"http://peer.example/user", "mutual_account", "actor"}},
		{{actor + "#key", "mutual_account", "actor"}},
	} {
		if ValidateMutualPeers(peers, base, allowed) == nil {
			t.Error("invalid peer configuration accepted", peers)
		}
	}
}
