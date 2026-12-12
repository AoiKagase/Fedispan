package federation

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func proxyTestCertificate(t testing.TB) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "destination.example"}, DNSNames: []string{"destination.example", "proxy.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots
}

func TestProxyTunnel(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		for _, protocol := range []string{"http/1.1", "h2"} {
			t.Run(scheme+"/"+protocol, func(t *testing.T) {
				cert, roots := proxyTestCertificate(t)
				var delivered, connected atomic.Int64
				destination := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					delivered.Add(1)
					if r.Host != "destination.example" || r.URL.Path != "/inbox" || r.TLS.ServerName != "destination.example" {
						t.Error("destination identity changed")
					}
					if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" {
						t.Error("proxy headers leaked")
					}
					if r.Header.Get("Signature") != "test-signature" || r.Header.Get("Digest") != "test-digest" {
						t.Error("signed headers changed")
					}
					b, _ := io.ReadAll(r.Body)
					if string(b) != "unchanged-original" {
						t.Error("body changed")
					}
					if r.Proto != map[string]string{"h2": "HTTP/2.0", "http/1.1": "HTTP/1.1"}[protocol] {
						t.Errorf("protocol=%s", r.Proto)
					}
					w.WriteHeader(202)
				}))
				destination.EnableHTTP2 = protocol == "h2"
				destination.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
				destination.StartTLS()
				defer destination.Close()
				proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					connected.Add(1)
					if r.Method != "CONNECT" || r.Host != "1.1.1.1:443" {
						t.Errorf("unvalidated CONNECT destination: %s", r.Host)
					}
					if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("test-user:test-password")) {
						t.Error("missing proxy authentication")
					}
					remote, err := net.Dial("tcp", destination.Listener.Addr().String())
					if err != nil {
						t.Error(err)
						return
					}
					client, rw, err := w.(http.Hijacker).Hijack()
					if err != nil {
						remote.Close()
						t.Error(err)
						return
					}
					defer client.Close()
					defer remote.Close()
					_, _ = rw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
					_ = rw.Flush()
					done := make(chan struct{})
					go func() { _, _ = io.Copy(remote, rw); _ = remote.Close(); close(done) }()
					_, _ = io.Copy(client, remote)
					_ = client.Close()
					<-done
				}))
				proxy.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
				if scheme == "https" {
					proxy.StartTLS()
				} else {
					proxy.Start()
				}
				defer proxy.Close()
				var proxyDials atomic.Int64
				clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: scheme + "://proxy.example:3128", Username: "test-user", Password: "test-password"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
				}, dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					proxyDials.Add(1)
					if addr != "proxy.example:3128" {
						t.Error("direct connection attempted")
					}
					return (&net.Dialer{}).DialContext(ctx, network, proxy.Listener.Addr().String())
				}})
				if err != nil {
					t.Fatal(err)
				}
				defer clients.CloseIdleConnections()
				for range 2 {
					r, _ := http.NewRequest("POST", "https://destination.example/inbox", strings.NewReader("unchanged-original"))
					r.Header.Set("Signature", "test-signature")
					r.Header.Set("Digest", "test-digest")
					resp, err := clients.Delivery.Do(r)
					if err != nil {
						t.Fatal(err)
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if resp.StatusCode != 202 {
						t.Fatal(resp.StatusCode)
					}
				}
				if delivered.Load() != 2 || connected.Load() != 1 || proxyDials.Load() != 1 {
					t.Fatalf("pool reuse: deliveries=%d tunnels=%d dials=%d", delivered.Load(), connected.Load(), proxyDials.Load())
				}
				snapshot := clients.Snapshot()
				if !snapshot.Enabled || snapshot.Scope != "all" || snapshot.Requests != 2 || snapshot.State != "connected" {
					t.Fatalf("bad sanitized snapshot: %+v", snapshot)
				}
			})
		}
	}
}

func TestProxyRejectsUnsafeDNSWithoutDial(t *testing.T) {
	for _, addresses := range [][]string{{"127.0.0.1"}, {"10.0.0.1"}, {"169.254.169.254"}, {"::ffff:127.0.0.1"}, {"1.1.1.1", "192.168.1.1"}, {"2001:db8::1"}} {
		t.Run(strings.Join(addresses, ","), func(t *testing.T) {
			clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				var ips []netip.Addr
				for _, s := range addresses {
					ips = append(ips, netip.MustParseAddr(s))
				}
				return ips, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				t.Error("unsafe destination caused connection")
				return nil, errors.New("test dial forbidden")
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer clients.CloseIdleConnections()
			_, err = clients.Fetch.Get("https://destination.example/actor")
			if !errors.Is(err, ErrUnsafeDestination) {
				t.Fatalf("wrong error: %v", err)
			}
		})
	}
}

func TestProxyErrorsFailClosed(t *testing.T) {
	for _, response := range []string{"HTTP/1.1 410 Gone\r\n\r\n", "HTTP/1.1 407 Authentication required\r\n\r\n", "HTTP/1.1 403 Forbidden\r\n\r\n", "HTTP/1.1 429 Limited\r\n\r\n", "HTTP/1.1 503 Unavailable\r\n\r\n", "invalid\r\n\r\n", "HTTP/1.1 200 OK\r\nX-Large: " + strings.Repeat("x", 20<<10) + "\r\n\r\n"} {
		t.Run(response[:min(len(response), 24)], func(t *testing.T) {
			clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					_, _ = http.ReadRequest(bufio.NewReader(server))
					_, _ = io.WriteString(server, response)
				}()
				return client, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer clients.CloseIdleConnections()
			resp, err := clients.Delivery.Post("https://destination.example/inbox", MediaType, strings.NewReader("{}"))
			var pe *ProxyError
			if resp != nil || !errors.As(err, &pe) {
				t.Fatalf("proxy response escaped as destination: response=%v error=%v", resp, err)
			}
			if strings.Contains(err.Error(), "Gone") || strings.Contains(err.Error(), "proxy.example") {
				t.Fatal("unsanitized error")
			}
		})
	}
}

func TestSOCKS5NumericDestinations(t *testing.T) {
	for _, address := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		for _, auth := range []bool{false, true} {
			t.Run(address+map[bool]string{false: "/anonymous", true: "/authenticated"}[auth], func(t *testing.T) {
				cert, roots := proxyTestCertificate(t)
				key, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatal(err)
				}
				destination := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					if err := Verify(r, body, "https://source.example/actor#key", &key.PublicKey, time.Now()); err != nil {
						t.Errorf("signature invalid through SOCKS: %v", err)
					}
					if r.Header.Get("Proxy-Authorization") != "" {
						t.Error("credential header reached origin")
					}
					w.WriteHeader(202)
				}))
				destination.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
				destination.StartTLS()
				defer destination.Close()
				cfg := ProxyConfig{Enabled: true, URL: "socks5://proxy.example:1080"}
				if auth {
					cfg.Username = "test-user"
					cfg.Password = "test-password"
				}
				clients, err := newOutboundClients(cfg, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr(address)}, nil
				}, dial: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						var greeting [3]byte
						if _, err := io.ReadFull(server, greeting[:]); err != nil {
							return
						}
						want := byte(0)
						if auth {
							want = 2
						}
						if greeting != [3]byte{5, 1, want} {
							t.Error("invalid SOCKS methods")
							return
						}
						_, _ = server.Write([]byte{5, want})
						if auth {
							var h [2]byte
							_, _ = io.ReadFull(server, h[:])
							u := make([]byte, int(h[1]))
							_, _ = io.ReadFull(server, u)
							var l [1]byte
							_, _ = io.ReadFull(server, l[:])
							pw := make([]byte, int(l[0]))
							_, _ = io.ReadFull(server, pw)
							if h[0] != 1 || string(u) != "test-user" || string(pw) != "test-password" {
								t.Error("invalid SOCKS authentication")
							}
							_, _ = server.Write([]byte{1, 0})
						}
						var head [4]byte
						_, _ = io.ReadFull(server, head[:])
						size := 4
						if netip.MustParseAddr(address).Is6() {
							size = 16
						}
						wantType := byte(1)
						if size == 16 {
							wantType = 4
						}
						if head != [4]byte{5, 1, 0, wantType} {
							t.Error("SOCKS did not use numeric address")
							return
						}
						dest := make([]byte, size+2)
						_, _ = io.ReadFull(server, dest)
						if string(dest[:size]) != string(netip.MustParseAddr(address).AsSlice()) || dest[size] != 1 || dest[size+1] != 187 {
							t.Error("SOCKS address changed")
						}
						remote, err := net.Dial("tcp", destination.Listener.Addr().String())
						if err != nil {
							return
						}
						defer remote.Close()
						_, _ = server.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
						done := make(chan struct{})
						go func() { _, _ = io.Copy(remote, server); _ = remote.Close(); close(done) }()
						_, _ = io.Copy(server, remote)
						_ = server.Close()
						<-done
					}()
					return client, nil
				}})
				if err != nil {
					t.Fatal(err)
				}
				defer clients.CloseIdleConnections()
				for _, format := range []string{"legacy", "rfc9421"} {
					req, _ := http.NewRequest("POST", "https://destination.example/inbox", strings.NewReader("{}"))
					if err := SignWithFormat(req, []byte("{}"), "https://source.example/actor#key", key, time.Now(), format); err != nil {
						t.Fatal(err)
					}
					resp, err := clients.Delivery.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					if resp.StatusCode != 202 {
						t.Fatal(resp.StatusCode)
					}
				}
			})
		}
	}
}

func TestProxyCancellationClosesNegotiation(t *testing.T) {
	for _, scheme := range []string{"http", "https", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			closed := make(chan struct{})
			started := make(chan struct{})
			p := &proxyTransport{endpoint: mustProxyURL(t, scheme+"://proxy.example:3128"), deps: proxyDependencies{dial: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() { defer close(closed); defer server.Close(); close(started); _, _ = io.Copy(io.Discard, server) }()
				return client, nil
			}}}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { _, err := p.tunnel(ctx, "tcp", "1.1.1.1:443"); done <- err }()
			<-started
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("wrong cancellation: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("negotiation ignored cancellation")
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("connection leaked")
			}
		})
	}
}

func mustProxyURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestProxyScopeAndAmbientEnvironment(t *testing.T) {
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(key, "http://bypass.example:3128")
	}
	t.Setenv("NO_PROXY", "*")
	for _, scope := range []string{"all", "delivery"} {
		t.Run(scope, func(t *testing.T) {
			var count atomic.Int64
			c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Scope: scope}, proxyDependencies{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				count.Add(1)
				return nil, errors.New("test proxy offline")
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			if (c.Fetch == c.Delivery) != (scope == "all") {
				t.Fatal("wrong client scope")
			}
			if scope == "delivery" {
				if c.Fetch.Transport.(*http.Transport).Proxy != nil {
					t.Fatal("direct scope obeys environment")
				}
			}
			for range 3 {
				_, err = c.Delivery.Get("https://destination.example/actor")
				var pe *ProxyError
				if !errors.As(err, &pe) {
					t.Fatal("proxy bypassed")
				}
			}
			if count.Load() != 1 || c.Snapshot().Breaker != "open" {
				t.Fatal("shared breaker did not suppress connection attempts")
			}
		})
	}
}

func TestHTTPConnectIPv6Authority(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			cert, roots := proxyTestCertificate(t)
			clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: scheme + "://proxy.example:3128"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111")}, nil
			}, dial: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					var conn net.Conn = server
					if scheme == "https" {
						outer := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
						if err := outer.Handshake(); err != nil {
							return
						}
						conn = outer
					}
					r, err := http.ReadRequest(bufio.NewReader(conn))
					if err != nil {
						return
					}
					if r.Host != "[2606:4700:4700::1111]:443" {
						t.Error("IPv6 CONNECT authority not pinned/bracketed")
					}
					_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
					inner := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
					if err := inner.Handshake(); err != nil {
						return
					}
					r, err = http.ReadRequest(bufio.NewReader(inner))
					if err != nil {
						return
					}
					if r.Host != "destination.example" || inner.ConnectionState().ServerName != "destination.example" {
						t.Error("IPv6 tunnel altered destination identity")
					}
					_, _ = io.WriteString(inner, "HTTP/1.1 202 Accepted\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				}()
				return client, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer clients.CloseIdleConnections()
			r, err := clients.Fetch.Get("https://destination.example/actor")
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
			if r.StatusCode != 202 {
				t.Fatal(r.StatusCode)
			}
		})
	}
}

type cancelOnDeadline struct {
	net.Conn
	cancel context.CancelFunc
}

func (c cancelOnDeadline) SetDeadline(time.Time) error {
	c.cancel()
	return net.ErrClosed
}

func TestProxyCancellationDuringDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, server := net.Pipe()
	defer server.Close()
	p := &proxyTransport{endpoint: mustProxyURL(t, "http://proxy.example:3128"), deps: proxyDependencies{dial: func(context.Context, string, string) (net.Conn, error) {
		return cancelOnDeadline{client, cancel}, nil
	}}}
	if _, err := p.tunnel(ctx, "tcp", "192.0.2.1:443"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation misreported as proxy outage", err)
	}
}
