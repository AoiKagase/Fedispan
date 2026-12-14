package main

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

const friendicaFile = "friendica-actor.pem"

type friendicaPeer struct {
	Host  string `json:"host"`
	Actor string `json:"actor"`
}
type friendicaConfig struct {
	Enabled bool            `json:"enabled"`
	Peers   []friendicaPeer `json:"peers"`
}

func (c Config) friendicaPeers() map[string]string {
	peers := map[string]string{}
	if c.Friendica.Enabled {
		for _, p := range c.Friendica.Peers {
			peers[p.Host] = p.Actor
		}
	}
	return peers
}

func (c Config) validateFriendica() error {
	allowed := invitedHosts(c)
	for _, p := range c.MutualPeers {
		delete(allowed, federation.Host(p.Actor))
	}
	for _, p := range c.Friendica.Peers {
		u, err := federation.URL(p.Actor)
		if err != nil || u.RawQuery != "" || u.ForceQuery || u.Port() != "" || strings.Contains(p.Actor, "#") || !allowed[p.Host] || federation.Host(p.Actor) != p.Host {
			return errors.New("invalid or conflicting Friendica peer")
		}
		delete(allowed, p.Host)
	}
	return nil
}

func friendicaFingerprint(k *rsa.PrivateKey) string {
	h := sha256.Sum256([]byte(federation.PublicPEM(k)))
	return hex.EncodeToString(h[:])
}

func checkedFriendicaKey(dir, saved string) (*rsa.PrivateKey, error) {
	path := filepath.Join(dir, friendicaFile)
	if saved == "" {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, errors.New("unregistered Friendica key")
	}
	k, err := readKey(path)
	if err != nil || friendicaFingerprint(k) != saved {
		return nil, errors.New("Friendica key missing or changed")
	}
	return k, nil
}

func initFriendica(ctx context.Context, s *store.Store, c Config) error {
	if !c.Friendica.Enabled {
		return errors.New("enable friendica_relay before initialization")
	}
	if err := s.ValidateFriendica(ctx, c.friendicaPeers(), c.Friendica.Enabled); err != nil {
		return err
	}
	saved, err := s.FriendicaKey(ctx)
	if err != nil {
		return err
	}
	if saved != "" {
		_, err = checkedFriendicaKey(c.DataDir, saved)
		return err
	}
	path := filepath.Join(c.DataDir, friendicaFile)
	if err = initKey(path); err != nil {
		return err
	}
	key, err := readKey(path)
	if err != nil {
		return err
	}
	return s.RegisterFriendicaKey(ctx, friendicaFingerprint(key))
}

func (c Config) servingFriendicaKey(ctx context.Context, s *store.Store) (*rsa.PrivateKey, error) {
	saved, err := s.FriendicaKey(ctx)
	if err != nil {
		return nil, err
	}
	if !c.Friendica.Enabled && saved == "" {
		return nil, nil
	}
	if err = s.ValidateFriendica(ctx, c.friendicaPeers(), c.Friendica.Enabled); err != nil {
		return nil, err
	}
	key, err := checkedFriendicaKey(c.DataDir, saved)
	if err != nil || !c.Friendica.Enabled {
		return nil, err
	}
	if key == nil {
		return nil, errors.New("run init-friendica first")
	}
	return key, nil
}
