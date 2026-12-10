package webui

import (
	"context"
	"example.com/fedispan/internal/federation"
)

type Option func(*server)

// WithOutboundProxy attaches only authenticated administration diagnostics.
func WithOutboundProxy(clients *federation.OutboundClients) Option {
	return func(s *server) { s.outbound = clients }
}

func (v *server) proxyWaiting(ctx context.Context, s federation.ProxySnapshot) (int, error) {
	if !s.Enabled || s.Breaker == "closed" {
		return 0, nil
	}
	var allowed []string
	for host, ok := range v.allowed {
		if ok {
			allowed = append(allowed, host)
		}
	}
	return v.s.CountEligibleOutstanding(ctx, allowed)
}
