package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/relay"
	"example.com/fedispan/internal/store"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func discoveryHandler(ctx context.Context, c Config, dbPath, keyPath string) (http.Handler, error) {
	if c.Friendica.Enabled {
		return nil, errors.New("Friendica unavailable in discovery mode")
	}
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 || len(c.AllowedHosts) != 0 || len(c.MutualPeers) != 0 || c.AutoApprove || c.manualApproval() {
		return nil, errors.New("discovery requires a numeric loopback listener and no invitations")
	}
	key, err := readKey(keyPath)
	if err != nil {
		return nil, errors.New("discovery actor key unavailable")
	}
	sum := sha256.Sum256([]byte(federation.PublicPEM(key)))
	if err := store.CheckDiscovery(ctx, dbPath, c.BaseURL, hex.EncodeToString(sum[:])); err != nil {
		return nil, err
	}
	return relay.DiscoveryOnly(c.BaseURL, key), nil
}
func serveDiscovery(c Config, dbPath, keyPath string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	h, err := discoveryHandler(startup, c, dbPath, keyPath)
	cancel()
	if err != nil {
		return err
	}
	server := &http.Server{Addr: c.Listen, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case <-done:
		return errors.New("discovery listener unavailable")
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return errors.New("discovery listener failed")
		}
		return nil
	}
}
