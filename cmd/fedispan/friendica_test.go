package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"example.com/fedispan/internal/config"
	"example.com/fedispan/internal/store"
)

func TestFriendicaPeerConstraints(t *testing.T) {
	p := friendicaPeer{Host: "friend.example", Actor: "https://friend.example/friendica"}
	c := Config{BaseURL: "https://relay.example", AllowedHosts: []string{p.Host}, Friendica: friendicaConfig{Enabled: true, Peers: []friendicaPeer{p}}}
	if c.validateFriendica() != nil || c.friendicaPeers()[p.Host] != p.Actor {
		t.Fatal("valid peer rejected")
	}
	c.MutualPeers = []config.MutualPeer{{Actor: p.Actor}}
	if c.validateFriendica() == nil {
		t.Fatal("overlap")
	}
	c.MutualPeers = nil
	for _, bad := range []friendicaPeer{{"other.example", "https://other.example/actor"}, {p.Host, "https://other.example/actor"}, {p.Host, p.Actor + "#key"}} {
		c.Friendica.Peers = []friendicaPeer{bad}
		if c.validateFriendica() == nil {
			t.Fatal("invalid peer accepted")
		}
	}
	c.Friendica.Peers = []friendicaPeer{p, p}
	if c.validateFriendica() == nil {
		t.Fatal("duplicate peer")
	}
	c.Friendica.Enabled = false
	if len(c.friendicaPeers()) != 0 {
		t.Fatal("disabled peer active")
	}
}

func TestFriendicaKeyBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix private key permissions required")
	}
	ctx := t.Context()
	data := t.TempDir()
	c := Config{BaseURL: "https://relay.example", DataDir: data, Friendica: friendicaConfig{Enabled: true}}
	s, err := store.Open(ctx, filepath.Join(data, "fedispan.sqlite3"), c.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	primary := filepath.Join(data, "actor.pem")
	if err = initKey(primary); err != nil {
		t.Fatal(err)
	}
	if err = bindKey(ctx, s, primary); err != nil {
		t.Fatal(err)
	}
	if _, err = c.servingFriendicaKey(ctx, s); err == nil {
		t.Fatal("uninitialized identity")
	}
	if err = initFriendica(ctx, s, c); err != nil {
		t.Fatal(err)
	}
	if err = initFriendica(ctx, s, c); err != nil {
		t.Fatal(err)
	}
	key, err := c.servingFriendicaKey(ctx, s)
	if err != nil || key == nil {
		t.Fatal("missing key", err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	restored := filepath.Join(t.TempDir(), "restore")
	if err = backupData(ctx, s, data, backup, c.BaseURL); err != nil {
		t.Fatal(err)
	}
	if err = restoreData(ctx, backup, restored, c.BaseURL); err != nil {
		t.Fatal(err)
	}
	if _, err = checkedFriendicaKey(restored, friendicaFingerprint(key)); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(data, friendicaFile), filepath.Join(data, "saved.pem")); err != nil {
		t.Fatal(err)
	}
	if err = initFriendica(ctx, s, c); err == nil {
		t.Fatal("regenerated missing key")
	}
	if err = copyExclusive(primary, filepath.Join(data, friendicaFile)); err != nil {
		t.Fatal(err)
	}
	if _, err = c.servingFriendicaKey(ctx, s); err == nil {
		t.Fatal("substituted key")
	}
}
