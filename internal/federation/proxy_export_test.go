package federation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/netip"
	"testing"
)

// Test-only exports allow external-package ledger integration tests without
// introducing any production option that relaxes destination or TLS policy.
func ProxyClientsForTest(c ProxyConfig, roots *x509.CertPool, dial func(context.Context, string, string) (net.Conn, error)) (*OutboundClients, error) {
	return newOutboundClients(c, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: dial})
}

func ProxyCertificateForTest(t testing.TB) (tls.Certificate, *x509.CertPool) {
	return proxyTestCertificate(t)
}
