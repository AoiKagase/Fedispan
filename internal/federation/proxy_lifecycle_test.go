package federation_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/relay"
	"example.com/fedispan/internal/store"
	_ "modernc.org/sqlite"
)

func TestProxyTunnelInboxGoneLedgerIntegration(t *testing.T) {
	for _, format := range []string{"legacy", "rfc9421"} {
		for _, tc := range []struct {
			name                       string
			proxyCode, destinationCode int
		}{{"proxy-gone", 410, 0}, {"destination-gone", 200, 410}, {"accepted", 200, 202}} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				ctx := context.Background()
				key, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatal(err)
				}
				s, err := store.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), "https://relay.example")
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				for _, host := range []string{"source.example", "destination.example"} {
					if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
						t.Fatal(err)
					}
				}
				acceptJobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
				if err != nil {
					t.Fatal(err)
				}
				for _, j := range acceptJobs {
					if err := s.Finish(ctx, j, "sent", ""); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Publish(ctx, "https://source.example/a/proxy-integration", "https://source.example/alice", "source.example", "https://source.example/n/proxy-integration"); err != nil {
					t.Fatal(err)
				}
				jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
				if err != nil || len(jobs) != 1 {
					t.Fatal(jobs, err)
				}
				cert, roots := federation.ProxyCertificateForTest(t)
				clients, err := federation.ProxyClientsForTest(federation.ProxyConfig{Enabled: true, URL: "http://proxy.example:3128"}, roots, func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						r, err := http.ReadRequest(bufio.NewReader(server))
						if err != nil {
							return
						}
						if r.Host != "1.1.1.1:443" {
							t.Error("CONNECT destination not pinned")
						}
						if tc.proxyCode != 200 {
							_, _ = fmt.Fprintf(server, "HTTP/1.1 %d Proxy failure\r\n\r\n", tc.proxyCode)
							return
						}
						_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
						secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
						if err := secure.Handshake(); err != nil {
							return
						}
						r, err = http.ReadRequest(bufio.NewReader(secure))
						if err != nil {
							return
						}
						body, _ := io.ReadAll(r.Body)
						r.Body.Close()
						if r.Method != "POST" || r.Host != "destination.example" || r.URL.Path != "/inbox" {
							t.Error("unexpected destination request")
						}
						if err := federation.Verify(r, body, "https://relay.example/actor#main-key", &key.PublicKey, time.Now()); err != nil {
							t.Errorf("worker signature over tunnel: %v", err)
						}
						response := &http.Response{StatusCode: tc.destinationCode, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), ContentLength: 0, Close: true}
						_ = response.Write(secure)
					}()
					return client, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				defer clients.CloseIdleConnections()
				app := relay.New(s, "https://relay.example", key, map[string]bool{"source.example": true, "destination.example": true}, false)
				app.HTTP = clients.Fetch
				app.DeliveryHTTP = clients.Delivery
				app.Outbound = clients
				app.SignatureFormat = format
				out := app.Deliver(ctx, jobs[0])
				wantState, wantMember := "sent", "approved"
				if tc.proxyCode == 410 {
					wantState = "pending"
					if out.Delay <= 0 || out.Err != nil {
						t.Fatal("proxy outage consumed retry")
					}
				}
				if tc.destinationCode == 410 {
					wantState, wantMember = "dead", "left"
				}
				d, err := s.Delivery(ctx, jobs[0])
				if err != nil || d.State != wantState {
					t.Fatalf("delivery state=%s want=%s error=%v", d.State, wantState, err)
				}
				members, err := s.Members(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, m := range members {
					if m.Host == "destination.example" && m.State != wantMember {
						t.Fatalf("member state=%s want=%s", m.State, wantMember)
					}
				}
			})
		}
	}
}
