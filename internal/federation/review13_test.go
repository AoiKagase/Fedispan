package federation

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestDirectDialBudget(t *testing.T) {
	start := time.Now()
	var deadline time.Time
	calls := 0
	lookup := func(ctx context.Context, _, _ string) ([]netip.Addr, error) {
		var ok bool
		deadline, ok = ctx.Deadline()
		if !ok || deadline.Sub(start) > 5100*time.Millisecond {
			t.Fatal("DNS resolution lacks shared dial deadline")
		}
		return []netip.Addr{netip.AddrFrom16([16]byte{0x30, 0, 0, 1}), netip.AddrFrom16([16]byte{0x30, 0, 0, 2})}, nil
	}
	connect := func(ctx context.Context, _, _ string) (net.Conn, error) {
		if d, ok := ctx.Deadline(); !ok || d.After(deadline) || calls == 0 && d.Sub(start) > 3*time.Second {
			t.Fatal("renewed budget")
		}
		calls++
		return nil, context.DeadlineExceeded
	}
	_, err := dialDirect(t.Context(), "tcp", "peer.example:443", lookup, connect)
	if !errors.Is(err, context.DeadlineExceeded) || calls != 2 {
		t.Fatal(calls, err)
	}
}

// Use real deadlines only on explicit runs. The test dialer never leaves the fixture.
func TestReview13Transport(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW13_TRANSPORT") != "1" {
		t.Skip("real HTTP timers")
	}
	for _, phase := range []string{"dns", "tls", "headers", "body", "idle"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			check := func(want time.Duration, err error) {
				elapsed := time.Since(start)
				t.Logf("phase=%s elapsed=%s", phase, elapsed)
				var timeout net.Error
				if !errors.As(err, &timeout) || !timeout.Timeout() || elapsed < want-200*time.Millisecond || elapsed > want+3*time.Second {
					t.Fatal("unexpected timeout", phase, elapsed)
				}
			}
			if phase == "dns" {
				_, err := dialDirect(t.Context(), "tcp", "peer.example:443", func(ctx context.Context, _, _ string) ([]netip.Addr, error) { <-ctx.Done(); return nil, ctx.Err() }, nil)
				check(5*time.Second, err)
				return
			}
			stop := make(chan struct{})
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if phase == "idle" {
					w.WriteHeader(204)
					return
				}
				if phase == "body" {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				select {
				case <-stop:
				case <-r.Context().Done():
				}
			}))
			server.StartTLS()
			defer server.Close()
			defer close(stop)
			var calls atomic.Int32
			client := newHTTPClient(func(ctx context.Context, network, addr string) (net.Conn, error) {
				calls.Add(1)
				if phase == "tls" {
					a, b := net.Pipe()
					go func() { <-stop; b.Close() }()
					return a, nil
				}
				return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
			})
			defer client.CloseIdleConnections()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com"}
			get := func() error {
				resp, err := client.Get("https://peer.example/")
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				_, err = io.Copy(io.Discard, resp.Body)
				return err
			}
			start = time.Now()
			if phase == "idle" {
				for i := 0; i < 100; i++ {
					if err := get(); err != nil {
						t.Fatal(err)
					}
				}
				if calls.Load() != 1 {
					t.Fatal(calls.Load())
				}
				time.Sleep(61 * time.Second)
				if err := get(); err != nil || calls.Load() != 2 {
					t.Fatal(calls.Load(), err)
				}
				return
			}
			checkDelay := map[string]time.Duration{"tls": 5, "headers": 10, "body": 20}
			check(checkDelay[phase]*time.Second, get())
		})
	}
}
