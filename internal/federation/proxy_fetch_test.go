package federation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
)

func TestProxyAllFetchPathsUseTunnel(t *testing.T) {
	cert, roots := proxyTestCertificate(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	actor := "https://destination.example/actor"
	keyID := actor + "#key"
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	paths := map[string]int{}
	clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Scope: "all"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}, dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			connect, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			if connect.Host != "1.1.1.1:443" {
				t.Error("fetch target not pinned")
			}
			_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
			secure := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err := secure.Handshake(); err != nil {
				return
			}
			reader := bufio.NewReader(secure)
			for {
				r, err := http.ReadRequest(reader)
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				r.Body.Close()
				mu.Lock()
				paths[r.URL.Path]++
				mu.Unlock()
				var value any
				media := "application/json"
				var body []byte
				switch r.URL.Path {
				case "/actor":
					value = map[string]any{"id": actor, "type": "Service", "inbox": "https://destination.example/inbox", "publicKey": map[string]string{"id": keyID, "owner": actor, "publicKeyPem": PublicPEM(key)}, "icon": map[string]string{"type": "Image", "url": "https://destination.example/icon"}}
				case "/note":
					value = map[string]any{"@context": AS, "id": "https://destination.example/note", "type": "Note", "attributedTo": actor, "to": []string{Public}, "content": "fixture"}
					media = MediaType
				case "/.well-known/nodeinfo":
					value = map[string]any{"links": []map[string]string{{"rel": "http://nodeinfo.diaspora.software/ns/schema/2.1", "href": "https://destination.example/nodeinfo"}}}
				case "/nodeinfo":
					value = map[string]any{"software": map[string]string{"name": "fixture", "version": "1"}, "openRegistrations": false}
				case "/icon":
					body = icon.Bytes()
					media = "image/png"
				default:
					t.Error("unexpected fetch path")
					return
				}
				if body == nil {
					body, _ = json.Marshal(value)
				}
				response := &http.Response{StatusCode: 200, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": []string{media}}, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}
				if err := response.Write(secure); err != nil {
					return
				}
			}
		}()
		return client, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer clients.CloseIdleConnections()
	ctx := context.Background()
	localKey := "https://source.example/actor#key"
	if _, _, err := FetchActorWithFormat(ctx, clients.Fetch, actor, keyID, localKey, key, "legacy"); err != nil {
		t.Fatal(err)
	}
	verifier := OriginalVerifier{HTTP: clients.Fetch, KeyID: localKey, Key: key}
	if _, err := verifier.originalKey(ctx, actor, keyID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchDocument(ctx, clients.Fetch, "https://destination.example/note", localKey, key, "legacy"); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchPublicNote(ctx, clients.Fetch, "https://destination.example/note", localKey, key, "legacy"); err != nil {
		t.Fatal(err)
	}
	metadata, err := FetchServerMetadata(ctx, clients.Fetch, actor)
	if err != nil || len(metadata.Icon) == 0 {
		t.Fatal("metadata/icon proxy fetch", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/actor", "/note", "/.well-known/nodeinfo", "/nodeinfo", "/icon"} {
		if paths[path] == 0 {
			t.Fatal("fetch path did not traverse tunnel")
		}
	}
	if clients.Snapshot().Connections != 1 {
		t.Fatal("fetches did not reuse tunnel")
	}
}

func BenchmarkOutboundProxy(b *testing.B) {
	for _, mode := range []string{"direct", "http", "https"} {
		b.Run(mode, func(b *testing.B) {
			cert, roots := proxyTestCertificate(b)
			destination := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body); w.WriteHeader(202) }))
			destination.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
			destination.StartTLS()
			defer destination.Close()
			direct := newHTTPClient(func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, destination.Listener.Addr().String())
			})
			direct.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
			client := direct
			defer direct.CloseIdleConnections()
			if mode != "direct" {
				proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					remote, err := net.Dial("tcp", destination.Listener.Addr().String())
					if err != nil {
						return
					}
					defer remote.Close()
					conn, rw, err := w.(http.Hijacker).Hijack()
					if err != nil {
						return
					}
					defer conn.Close()
					_, _ = rw.WriteString("HTTP/1.1 200 OK\r\n\r\n")
					_ = rw.Flush()
					done := make(chan struct{})
					go func() { _, _ = io.Copy(remote, rw); _ = remote.Close(); close(done) }()
					_, _ = io.Copy(conn, remote)
					_ = conn.Close()
					<-done
				}))
				proxy.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
				if mode == "https" {
					proxy.StartTLS()
				} else {
					proxy.Start()
				}
				defer proxy.Close()
				clients, err := newOutboundClients(ProxyConfig{Enabled: true, URL: mode + "://proxy.example:3128"}, proxyDependencies{roots: roots, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
				}, dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, proxy.Listener.Addr().String())
				}})
				if err != nil {
					b.Fatal(err)
				}
				defer clients.CloseIdleConnections()
				client = clients.Delivery
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				r, err := client.Post("https://destination.example/inbox", MediaType, strings.NewReader("{}"))
				if err != nil {
					b.Fatal(err)
				}
				r.Body.Close()
			}
			b.StopTimer()
		})
	}
}
