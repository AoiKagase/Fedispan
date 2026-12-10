package federation

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyAndDestinationTLSAreIndependent(t *testing.T) {
	cert, roots := proxyTestCertificate(t)
	for _, layer := range []string{"proxy", "destination"} {
		t.Run(layer, func(t *testing.T) {
			clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "https://proxy.example:8443"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
					if err := secure.Handshake(); err != nil {
						return
					}
					if layer == "proxy" {
						return
					}
					reader := bufio.NewReader(secure)
					_, err := http.ReadRequest(reader)
					if err != nil {
						return
					}
					_, _ = io.WriteString(secure, "HTTP/1.1 200 Connection established\r\n\r\n")
					bad, _ := proxyTestCertificate(t)
					inner := tls.Server(secure, &tls.Config{Certificates: []tls.Certificate{bad}, MinVersion: tls.VersionTLS12})
					_ = inner.Handshake()
				}()
				return client, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer clients.CloseIdleConnections()
			if layer == "destination" {
				clients.proxy.deps.roots = roots
			}
			resp, err := clients.Delivery.Get("https://destination.example/actor")
			if err == nil || resp != nil {
				t.Fatal("invalid TLS certificate accepted")
			}
			var pe *ProxyError
			if errors.As(err, &pe) != (layer == "proxy") {
				t.Fatalf("wrong TLS failure classification: %v", err)
			}
			if layer == "proxy" && pe.Category != "proxy_tls" {
				t.Fatal("wrong proxy TLS category")
			}
		})
	}
}

func TestProxyRebindingNeverUsesReResolvedHostname(t *testing.T) {
	var lookups, dials atomic.Int64
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		lookups.Add(1)
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: func(_ context.Context, _ string, addr string) (net.Conn, error) {
		dials.Add(1)
		if addr != "proxy.example:3128" {
			t.Error("direct dial")
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			r, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			if r.Host != "1.1.1.1:443" {
				t.Error("proxy can re-resolve destination")
			}
			_, _ = io.WriteString(server, "HTTP/1.1 410 Gone\r\n\r\n")
		}()
		return client, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	_, _ = c.Delivery.Get("https://destination.example/actor")
	if lookups.Load() != 1 || dials.Load() != 1 {
		t.Fatal("unexpected DNS/dial attempts")
	}
}

func TestProxyRefusesRedirectAndUnsafeURLs(t *testing.T) {
	var dials atomic.Int64
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{dial: func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("test dial forbidden")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	for _, target := range []string{"http://destination.example/inbox", "https://127.0.0.1/inbox", "https://[::ffff:127.0.0.1]/inbox", "https://destination.example:8443/inbox", "https://user:placeholder@destination.example/inbox"} {
		if _, err := c.Fetch.Get(target); !errors.Is(err, ErrUnsafeDestination) {
			t.Fatal("unsafe URL not rejected")
		}
	}
	if dials.Load() != 0 {
		t.Fatal("unsafe URL caused proxy connection")
	}
	if c.Fetch.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("redirect policy relaxed")
	}
}

func TestProxyBreakerRecoveryAndStaleSuccess(t *testing.T) {
	cert, roots := proxyTestCertificate(t)
	var dials atomic.Int64
	staleEntered, probeEntered := make(chan struct{}), make(chan struct{})
	releaseStale, releaseProbe := make(chan struct{}), make(chan struct{})
	var staleOnce, probeOnce sync.Once
	unblockStale := func() { staleOnce.Do(func() { close(releaseStale) }) }
	unblockProbe := func() { probeOnce.Do(func() { close(releaseProbe) }) }
	defer unblockStale()
	defer unblockProbe()
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: func(context.Context, string, string) (net.Conn, error) {
		n := dials.Add(1)
		if n == 2 {
			return nil, errors.New("test proxy offline")
		}
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
				return
			}
			_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
			secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err := secure.Handshake(); err != nil {
				return
			}
			r, err := http.ReadRequest(bufio.NewReader(secure))
			if err != nil {
				return
			}
			switch r.URL.Path {
			case "/stale":
				close(staleEntered)
				<-releaseStale
			case "/probe":
				close(probeEntered)
				<-releaseProbe
			}
			_, _ = io.WriteString(secure, "HTTP/1.1 202 Accepted\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		}()
		return client, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	get := func(path string) error {
		r, err := c.Fetch.Get("https://destination.example" + path)
		if r != nil {
			r.Body.Close()
		}
		return err
	}
	staleDone := make(chan error, 1)
	go func() { staleDone <- get("/stale") }()
	<-staleEntered
	if err := get("/failure"); err == nil {
		t.Fatal("outage not observed")
	}
	unblockStale()
	if err := <-staleDone; err != nil {
		t.Fatal(err)
	}
	if c.Snapshot().Breaker != "open" || c.ProxyDelay() <= 0 {
		t.Fatal("stale success closed breaker")
	}
	c.proxy.mu.Lock()
	c.proxy.until = time.Now().Add(-time.Second)
	c.proxy.mu.Unlock()
	probeDone := make(chan error, 1)
	go func() { probeDone <- get("/probe") }()
	<-probeEntered
	var pe *ProxyError
	if err := get("/blocked"); !errors.As(err, &pe) || pe.Category != "circuit_open" {
		t.Fatal("parallel half-open request admitted")
	}
	if dials.Load() != 3 {
		t.Fatal("multiple half-open dials")
	}
	unblockProbe()
	if err := <-probeDone; err != nil {
		t.Fatal(err)
	}
	if c.Snapshot().Breaker != "closed" {
		t.Fatal("successful probe did not close breaker")
	}
	if err := get("/recovered"); err != nil {
		t.Fatal(err)
	}
}

func TestSOCKS5AuthFailure(t *testing.T) {
	p := &proxyTransport{config: ProxyConfig{Username: "test-user", Password: "test-password"}}
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		b := make([]byte, 3)
		_, _ = io.ReadFull(server, b)
		_, _ = server.Write([]byte{5, 2})
		var h [2]byte
		_, _ = io.ReadFull(server, h[:])
		_, _ = io.CopyN(io.Discard, server, int64(h[1]))
		var l [1]byte
		_, _ = io.ReadFull(server, l[:])
		_, _ = io.CopyN(io.Discard, server, int64(l[0]))
		_, _ = server.Write([]byte{1, 1})
	}()
	err := p.socksConnect(client, "1.1.1.1:443")
	var pe *ProxyError
	if !errors.As(err, &pe) || pe.Category != "authentication" || strings.Contains(err.Error(), "test-password") {
		t.Fatal("unsafe SOCKS auth failure")
	}
	<-done
}

func TestProxyClientCancellationClosesInFlightConnection(t *testing.T) {
	for _, phase := range []string{"http", "https", "socks5", "destination_tls"} {
		t.Run(phase, func(t *testing.T) {
			connected, closed := make(chan struct{}), make(chan struct{})
			scheme := phase
			if phase == "destination_tls" {
				scheme = "http"
			}
			clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: scheme + "://proxy.example:3128"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer close(closed)
					defer server.Close()
					if phase == "destination_tls" {
						if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
							return
						}
						_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
					}
					close(connected)
					_, _ = io.Copy(io.Discard, server)
				}()
				return client, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer clients.CloseIdleConnections()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, "GET", "https://destination.example/actor", nil)
			done := make(chan error, 1)
			go func() { _, err := clients.Fetch.Do(req); done <- err }()
			<-connected
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("wrong cancellation: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("Do ignored cancellation")
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("request canceled but proxy connection remained open")
			}
			deadline := time.Now().Add(time.Second)
			for len(clients.proxy.slots) > 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if len(clients.proxy.slots) != 0 {
				t.Fatal("cancellation leaked negotiation slot")
			}
		})
	}
}

func TestSOCKSDestinationFailureDoesNotOpenProxyBreaker(t *testing.T) {
	var connections atomic.Int64
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "socks5://proxy.example:1080"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: func(context.Context, string, string) (net.Conn, error) {
		connections.Add(1)
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var greeting [3]byte
			_, _ = io.ReadFull(server, greeting[:])
			_, _ = server.Write([]byte{5, 0})
			var request [10]byte
			_, _ = io.ReadFull(server, request[:])
			_, _ = server.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		}()
		return client, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	for _, host := range []string{"unavailable.example", "destination.example"} {
		_, err := c.Fetch.Get("https://" + host + "/actor")
		var pe *ProxyError
		if err == nil || errors.As(err, &pe) {
			t.Fatalf("destination refusal classified as shared proxy failure: %v", err)
		}
	}
	if connections.Load() != 2 || c.Snapshot().Breaker != "closed" {
		t.Fatal("one recipient outage blocked another recipient")
	}
}

type proxyTrackedConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *proxyTrackedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func TestHTTPSProxyCancellationAbortsRawSocketDuringInnerTLS(t *testing.T) {
	cert, roots := proxyTestCertificate(t)
	ready, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "https://proxy.example:8443"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			outer := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err := outer.Handshake(); err != nil {
				return
			}
			if _, err := http.ReadRequest(bufio.NewReader(outer)); err != nil {
				return
			}
			_, _ = io.WriteString(outer, "HTTP/1.1 200 OK\r\n\r\n")
			hello := make([]byte, 4096)
			if _, err := outer.Read(hello); err != nil {
				return
			}
			close(ready)
			<-release
		}()
		return &proxyTrackedConn{Conn: client, closed: closed}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://destination.example/actor", nil)
	done := make(chan error, 1)
	go func() { _, err := c.Fetch.Do(req); done <- err }()
	<-ready
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation error lost")
		}
	case <-time.After(time.Second):
		t.Fatal("Do did not cancel")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("outer TLS close-notify delayed raw socket cancellation")
	}
}
