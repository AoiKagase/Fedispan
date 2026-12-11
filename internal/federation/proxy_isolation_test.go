package federation

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"testing"
)

func TestCONNECTResponseDoesNotStopHealthyDelivery(t *testing.T) {
	for _, code := range []int{403, 404, 410, 429, 502, 503, 504} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			cert, roots := proxyTestCertificate(t)
			c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{
				roots: roots,
				lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
					ip := "1.1.1.1"
					if host == "unavailable.example" {
						ip = "8.8.8.8"
					}
					return []netip.Addr{netip.MustParseAddr(ip)}, nil
				},
				dial: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						r, err := http.ReadRequest(bufio.NewReader(server))
						if err != nil {
							return
						}
						if r.Host == "8.8.8.8:443" {
							_, _ = fmt.Fprintf(server, "HTTP/1.1 %d Unspecified\r\n\r\n", code)
							return
						}
						_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
						secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
						defer secure.Close()
						if _, err := http.ReadRequest(bufio.NewReader(secure)); err != nil {
							return
						}
						_, _ = io.WriteString(secure, "HTTP/1.1 202 Accepted\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
					}()
					return client, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			_, err = c.Fetch.Get("https://unavailable.example/actor")
			var pe *ProxyError
			if !errors.As(err, &pe) {
				t.Fatal("CONNECT failure must remain distinct from recipient HTTP")
			}
			if c.Snapshot().Breaker != "closed" || c.ProxyDelay() != 0 {
				t.Fatal("unclassified CONNECT response opened shared breaker")
			}
			if c.Snapshot().AmbiguousFailures != 1 {
				t.Fatal("ambiguous failure was not observed separately")
			}
			resp, err := c.Delivery.Post("https://destination.example/inbox", "application/activity+json", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != 202 {
				t.Fatal("healthy recipient stopped")
			}
		})
	}
}

func TestSOCKSPolicyReplyDoesNotOpenSharedBreaker(t *testing.T) {
	for _, code := range []byte{1, 2, 7, 8} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "socks5://proxy.example:1080"}, proxyDependencies{
				lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
				},
				dial: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						greeting := make([]byte, 3)
						_, _ = io.ReadFull(server, greeting)
						_, _ = server.Write([]byte{5, 0})
						_, _ = io.ReadFull(server, make([]byte, 10))
						_, _ = server.Write([]byte{5, code, 0, 1})
					}()
					return client, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			_, err = c.Fetch.Get("https://destination.example/actor")
			var pe *ProxyError
			if !errors.As(err, &pe) || pe.Category != "connect_response" {
				t.Fatal("policy reply was not classified as ambiguous")
			}
			if c.Snapshot().Breaker != "closed" {
				t.Fatal("target policy refusal stopped all targets")
			}
		})
	}
}

func TestCONNECTTriesNextValidatedAddress(t *testing.T) {
	cert, roots := proxyTestCertificate(t)
	c, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, proxyDependencies{
		roots: roots,
		lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}, nil
		},
		dial: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				r, err := http.ReadRequest(bufio.NewReader(server))
				if err != nil {
					return
				}
				if r.Host == "8.8.8.8:443" {
					_, _ = io.WriteString(server, "HTTP/1.1 502 Unspecified\r\n\r\n")
					return
				}
				_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
				secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
				defer secure.Close()
				if _, err := http.ReadRequest(bufio.NewReader(secure)); err != nil {
					return
				}
				_, _ = io.WriteString(secure, "HTTP/1.1 202 Accepted\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			}()
			return client, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	r, err := c.Delivery.Post("https://destination.example/inbox", "application/activity+json", nil)
	if err != nil {
		t.Fatal("second validated address was not attempted", err)
	}
	r.Body.Close()
	if r.StatusCode != 202 || c.Snapshot().Breaker != "closed" {
		t.Fatal("destination did not recover")
	}
}
