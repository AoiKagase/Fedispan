package federation

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"example.com/fedispan/internal/telemetry"
)

// ProxyError deliberately contains no remote-controlled text or endpoint details.
type ProxyError struct{ Category string }

var ErrDestinationUnavailable = errors.New("federation destination unavailable")
var ErrDestinationTLS = errors.New("federation destination TLS failed")
var ErrDestinationDNS = errors.New("federation destination DNS failed")

// DestinationFailureCategory is a fixed vocabulary safe for queue diagnostics.
func DestinationFailureCategory(err error) string {
	if errors.Is(err, ErrUnsafeDestination) {
		return "unsafe_destination"
	}
	if errors.Is(err, ErrDestinationTLS) {
		return "destination_tls"
	}
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return "destination_tls"
	}
	if errors.Is(err, ErrDestinationDNS) {
		return "destination_dns"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "destination_dns"
	}
	return "network"
}

type proxyRequestContextKey struct{}

func (e *ProxyError) Error() string { return "outbound proxy unavailable (" + e.Category + ")" }

type ProxySnapshot struct {
	Enabled                bool
	Scope                  string
	State                  string
	Breaker                string
	Requests               uint64
	Connections            uint64
	Failures               uint64
	AuthenticationFailures uint64
	ConnectFailures        uint64
	TLSFailures            uint64
	DNSFailures            uint64
	AmbiguousFailures      uint64
}

type OutboundClients struct {
	Delivery *http.Client
	Fetch    *http.Client
	proxy    *proxyTransport
}

func NewOutboundClients(c ProxyConfig) (*OutboundClients, error) {
	return newOutboundClients(c, proxyDependencies{})
}

// Dependencies are private test seams, never runtime SSRF/TLS bypass switches.
type proxyDependencies struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
	roots  *x509.CertPool
}

func newOutboundClients(c ProxyConfig, deps proxyDependencies) (*OutboundClients, error) {
	c, err := ResolveProxyCredentials(c, nil)
	if err != nil {
		return nil, err
	}
	direct := NewHTTPClient()
	clients := &OutboundClients{Delivery: direct, Fetch: direct}
	if !c.Enabled {
		return clients, nil
	}
	endpoint, err := c.endpoint()
	if err != nil {
		return nil, err
	}
	if deps.lookup == nil {
		deps.lookup = net.DefaultResolver.LookupNetIP
	}
	if deps.dial == nil {
		d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
		deps.dial = d.DialContext
	}
	p := &proxyTransport{config: c, endpoint: endpoint, deps: deps, slots: make(chan struct{}, 8), stats: ProxySnapshot{Enabled: true, Scope: c.Scope, State: "unknown", Breaker: "closed"}}
	proxied := newHTTPClient(p.dialDestination)
	p.transport = proxied.Transport.(*http.Transport)
	p.transport.DialTLSContext = p.dialTLS
	if deps.roots != nil {
		p.transport.TLSClientConfig = &tls.Config{RootCAs: deps.roots, MinVersion: tls.VersionTLS12}
	}
	proxied.Transport = p
	clients.proxy = p
	clients.Delivery = proxied
	if c.Scope == "all" {
		clients.Fetch = proxied
	}
	return clients, nil
}

func (c *OutboundClients) CloseIdleConnections() {
	c.Delivery.CloseIdleConnections()
	if c.Fetch != c.Delivery {
		c.Fetch.CloseIdleConnections()
	}
}
func (c *OutboundClients) Snapshot() ProxySnapshot {
	if c.proxy == nil {
		return ProxySnapshot{Scope: "disabled", State: "disabled", Breaker: "closed"}
	}
	return c.proxy.snapshot()
}

// ProxyDelay lets workers wait before committing a recipient attempt.
func (c *OutboundClients) ProxyDelay() time.Duration {
	if c.proxy == nil {
		return 0
	}
	p := c.proxy
	p.mu.Lock()
	defer p.mu.Unlock()
	if delay := time.Until(p.until); delay > 0 {
		return delay
	}
	if p.probe {
		return time.Second
	}
	return 0
}
func (c *OutboundClients) WriteMetrics(w io.Writer) {
	writeProxyMetrics(w, c.Snapshot())
	if c.proxy != nil {
		c.proxy.duration.Write(w, "fedispan_proxy_connect_seconds")
	}
}

type proxyTransport struct {
	config       ProxyConfig
	endpoint     *url.URL
	deps         proxyDependencies
	transport    *http.Transport
	slots        chan struct{}
	duration     telemetry.Histogram
	mu           sync.Mutex
	stats        ProxySnapshot
	until        time.Time
	probe        bool
	failureEpoch uint64
}

func (p *proxyTransport) snapshot() ProxySnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.stats
	if !p.until.IsZero() {
		if time.Now().Before(p.until) {
			s.Breaker = "open"
		} else {
			s.Breaker = "half_open"
		}
	}
	return s
}
func (p *proxyTransport) CloseIdleConnections() { p.transport.CloseIdleConnections() }

func (p *proxyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, err := URL(r.URL.String()); err != nil {
		return nil, ErrUnsafeDestination
	}
	// Transport detaches dial cancellation for pooling. Preserve the owning
	// request explicitly so canceled negotiations cannot occupy proxy slots.
	r = r.Clone(context.WithValue(r.Context(), proxyRequestContextKey{}, r.Context()))
	r.Header.Del("Proxy-Authorization")
	p.mu.Lock()
	if !p.until.IsZero() {
		if time.Now().Before(p.until) || p.probe {
			p.mu.Unlock()
			return nil, &ProxyError{Category: "circuit_open"}
		}
		p.probe = true
	}
	epoch := p.failureEpoch
	isProbe := p.probe
	p.stats.Requests++
	p.mu.Unlock()
	response, err := p.transport.RoundTrip(r)
	p.mu.Lock()
	defer p.mu.Unlock()
	var pe *ProxyError
	if errors.As(err, &pe) {
		if pe.Category == "connect_response" {
			// A CONNECT status cannot prove whether the proxy or this target
			// failed. Preserve that uncertainty without stopping other targets.
			p.stats.AmbiguousFailures++
		} else if pe.Category != "circuit_open" {
			p.failureEpoch++
			p.stats.State = "unavailable"
			p.stats.Failures++
			switch pe.Category {
			case "authentication":
				p.stats.AuthenticationFailures++
			case "proxy_tls":
				p.stats.TLSFailures++
			case "proxy_dns":
				p.stats.DNSFailures++
			default:
				p.stats.ConnectFailures++
			}
			p.until = time.Now().Add(30 * time.Second)
		}
	} else if (err == nil || errors.Is(err, ErrDestinationUnavailable) || errors.Is(err, ErrDestinationTLS)) && epoch == p.failureEpoch {
		p.stats.State = "connected"
		p.until = time.Time{}
	}
	if isProbe {
		p.probe = false
	}
	return response, err
}

func (p *proxyTransport) dialDestination(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, finish := proxyDialContext(ctx)
	defer finish()
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" {
		return nil, ErrUnsafeDestination
	}
	ips, err := p.deps.lookup(ctx, "ip", host)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrDestinationDNS
	}
	if len(ips) == 0 {
		return nil, ErrDestinationDNS
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, ErrUnsafeDestination
		}
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var last error
	for _, ip := range ips {
		conn, err := p.tunnel(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Retry an ambiguous target response on the next validated numeric IP.
		// Authentication/TLS/malformed replies are not address-specific.
		var pe *ProxyError
		if errors.As(err, &pe) && pe.Category != "connect" && pe.Category != "connect_response" {
			break
		}
	}
	return nil, last
}

func proxyDialContext(ctx context.Context) (context.Context, context.CancelFunc) {
	original, ok := ctx.Value(proxyRequestContextKey{}).(context.Context)
	if !ok {
		return context.WithCancel(ctx)
	}
	merged, cancel := context.WithCancel(original)
	stop := context.AfterFunc(ctx, cancel)
	return merged, func() { stop(); cancel() }
}

func (p *proxyTransport) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, finish := proxyDialContext(ctx)
	defer finish()
	conn, err := p.dialDestination(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = abortTunnel(conn) })
	defer stop()
	fail := func(err error) (net.Conn, error) {
		_ = abortTunnel(conn)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err = stageDeadline(ctx, conn); err != nil {
		return fail(ErrDestinationTLS)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fail(ErrUnsafeDestination)
	}
	secure := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: p.deps.roots, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}})
	if err = secure.HandshakeContext(ctx); err != nil {
		return fail(ErrDestinationTLS)
	}
	if !stop() && ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if err = ctx.Err(); err != nil {
		return fail(err)
	}
	if err = secure.SetDeadline(time.Time{}); err != nil {
		return fail(ErrDestinationTLS)
	}
	return secure, nil
}

func stageDeadline(ctx context.Context, c net.Conn) error {
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	return c.SetDeadline(deadline)
}

func (p *proxyTransport) tunnel(ctx context.Context, network, target string) (result net.Conn, err error) {
	start := time.Now()
	defer func() { p.duration.Observe(time.Since(start)) }()
	raw, err := p.deps.dial(ctx, network, p.endpoint.Host)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var dns *net.DNSError
		if errors.As(err, &dns) {
			return nil, &ProxyError{Category: "proxy_dns"}
		}
		return nil, &ProxyError{Category: "connection"}
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer func() {
		stop()
		if err != nil {
			_ = raw.Close()
		}
	}()
	conn := raw
	if err = stageDeadline(ctx, conn); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ProxyError{Category: "connection"}
	}
	if p.endpoint.Scheme == "https" {
		secure := tls.Client(conn, &tls.Config{ServerName: p.endpoint.Hostname(), RootCAs: p.deps.roots, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
		if err = secure.HandshakeContext(ctx); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &ProxyError{Category: "proxy_tls"}
		}
		conn = secure
	}
	if err = stageDeadline(ctx, conn); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ProxyError{Category: "connection"}
	}
	if p.endpoint.Scheme == "socks5" {
		err = p.socksConnect(conn, target)
	} else {
		conn, err = p.httpConnect(conn, target)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if !stop() && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return nil, &ProxyError{Category: "connection"}
	}
	p.mu.Lock()
	p.stats.Connections++
	p.mu.Unlock()
	return conn, nil
}

type bufferedProxyConn struct {
	net.Conn
	reader *bufio.Reader
}

// A failed nested TLS handshake must abort TCP immediately. Graceful outer TLS
// Close can wait for close-notify writes while an unresponsive proxy is stalled.
func abortTunnel(conn net.Conn) error {
	for {
		switch c := conn.(type) {
		case *bufferedProxyConn:
			conn = c.Conn
		case *tls.Conn:
			conn = c.NetConn()
		default:
			return conn.Close()
		}
	}
}

func (c *bufferedProxyConn) Read(b []byte) (int, error) { return c.reader.Read(b) }

func (p *proxyTransport) httpConnect(conn net.Conn, target string) (net.Conn, error) {
	header := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if p.config.Username != "" {
		header += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(p.config.Username+":"+p.config.Password)) + "\r\n"
	}
	if _, err := io.WriteString(conn, header+"\r\n"); err != nil {
		return nil, &ProxyError{Category: "connect"}
	}
	reader := bufio.NewReaderSize(conn, 4096)
	headerBytes := make([]byte, 0, 512)
	for len(headerBytes) < 16<<10 {
		b, err := reader.ReadByte()
		if err != nil {
			// The proxy accepted TCP/TLS, but has not explained whether it or
			// this destination failed. EOF/reset/timeout cannot stop all hosts.
			return nil, &ProxyError{Category: "connect_response"}
		}
		headerBytes = append(headerBytes, b)
		if len(headerBytes) >= 4 && string(headerBytes[len(headerBytes)-4:]) == "\r\n\r\n" {
			response, err := http.ReadResponse(bufio.NewReader(strings.NewReader(string(headerBytes))), &http.Request{Method: "CONNECT"})
			if err != nil {
				return nil, &ProxyError{Category: "negotiation"}
			}
			if response.ProtoMajor != 1 || response.ProtoMinor > 1 {
				return nil, &ProxyError{Category: "negotiation"}
			}
			if response.StatusCode == 407 {
				return nil, &ProxyError{Category: "authentication"}
			}
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				return nil, &ProxyError{Category: "connect_response"}
			}
			return &bufferedProxyConn{Conn: conn, reader: reader}, nil
		}
	}
	return nil, &ProxyError{Category: "negotiation"}
}
