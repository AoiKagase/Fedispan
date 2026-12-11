package relay

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/mkqadapter"
	"example.com/fedispan/internal/store"
	"github.com/redis/go-redis/v9"
)

func TestReview9Fix2StageE2E(t *testing.T) {
	if !review9Fix2Instrumented {
		t.Skip("temporary-copy instrumentation required; use comparison script")
	}
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" || addr == "" {
		t.Skip("explicit performance run and disposable Redis required")
	}
	for _, size := range []int{10000} {
		for _, mixed := range []bool{false, true} {
			windows := true
			t.Run(fmt.Sprintf("%d/mixed_%t", size, mixed), func(t *testing.T) {
				a, key := lifecycleApp(t)
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
				defer cancel()
				for n := 1; n < 20; n++ {
					host := fmt.Sprintf("destination-%02d.example", n)
					a.Allowed[host] = true
					if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: a.Base + "/actor"}, true); err != nil {
						t.Fatal(err)
					}
				}
				if mixed {
					for n := 0; n < 16; n++ {
						host := fmt.Sprintf("stopped-%02d.example", n)
						a.Allowed[host] = true
						if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: a.actor()}, true); err != nil {
							t.Fatal(err)
						}
					}
				}
				initial, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, j := range initial {
					if err := a.Store.Finish(ctx, j, "sent", ""); err != nil {
						t.Fatal(err)
					}
				}
				if mixed {
					path := filepath.Join(t.TempDir(), "mixed.db")
					if err := a.Store.Snapshot(ctx, path); err != nil {
						t.Fatal(err)
					}
					if err := a.Store.Close(); err != nil {
						t.Fatal(err)
					}
					s, err := store.Open(ctx, path, a.Base)
					if err != nil {
						t.Fatal(err)
					}
					defer s.Close()
					a.Store = s
					db, err := sql.Open("sqlite", path)
					if err != nil {
						t.Fatal(err)
					}
					_, err = db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('stopped-normal','Announce',x'7b7d',unixepoch()),('stopped-control','Undo',x'7b7d',unixepoch());
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<70000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'stopped-'||x,CASE WHEN x<=50000 THEN 'stopped-normal' ELSE 'stopped-control' END,'https://stopped-'||printf('%02d',(x-1)%16)||'.example/actor','https://stopped-'||printf('%02d',(x-1)%16)||'.example/follow','https://stopped-'||printf('%02d',(x-1)%16)||'.example/inbox',unixepoch(),0 FROM n;`)
					db.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := a.Store.RecountCapacity(ctx); err != nil {
					t.Fatal(err)
				}
				if windows {
					a.Store.EnableEnqueueWindows()
				}
				// Resolver fixtures are confined to this test. Actual deliveries
				// use a TLS server and verify the relay HTTP signature and Digest.
				a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
					var body []byte
					if strings.HasPrefix(r.URL.String(), "https://origin.example/notes/") {
						body, _ = json.Marshal(map[string]any{"id": r.URL.String(), "type": "Note", "attributedTo": "https://origin.example/author", "to": []string{federation.Public}, "content": "fictitious performance fixture"})
					} else {
						id := r.URL.String()
						body, _ = json.Marshal(map[string]any{"id": id, "type": "Person", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": id + "#key", "owner": id, "publicKeyPem": federation.PublicPEM(key)}})
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
				})}
				var invalid, deliveryErrors, completed, controlDone, firstPost, stoppedPosts atomic.Int64
				review9Fix2Reset()
				sink := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || federation.Verify(r, body, a.keyID(), &key.PublicKey, time.Now()) != nil {
						invalid.Add(1)
						w.WriteHeader(400)
						return
					}
					if strings.HasPrefix(r.Host, "stopped-") {
						stoppedPosts.Add(1)
					}
					w.WriteHeader(202)
				}))
				names := []string{"destination.example"}
				for n := 1; n < 20; n++ {
					names = append(names, fmt.Sprintf("destination-%02d.example", n))
				}
				certificate := x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: names, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
				der, err := x509.CreateCertificate(rand.Reader, &certificate, &certificate, &key.PublicKey, key)
				if err != nil {
					t.Fatal(err)
				}
				sink.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
				sink.StartTLS()
				defer sink.Close()
				transport := sink.Client().Transport.(*http.Transport).Clone()
				transport.DialContext = func(c context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(c, "tcp", sink.Listener.Addr().String())
				}
				defer transport.CloseIdleConnections()
				a.DeliveryHTTP = &http.Client{Transport: transport, Timeout: 20 * time.Second}
				prefix := fmt.Sprintf("fedispan-r9-e2e-%d", time.Now().UnixNano())
				adapter, err := mkqadapter.Open(ctx, addr, "", prefix, 16)
				if err != nil {
					t.Fatal(err)
				}
				defer adapter.Close()
				rdb := redis.NewClient(&redis.Options{Addr: addr})
				defer rdb.Close()
				commandsBefore, err := rdb.Info(ctx, "stats").Result()
				if err != nil {
					t.Fatal("Redis measurement unavailable", err)
				}
				var accepted, acceptedControl sync.Map
				var seen sync.Map

				var admissionSamples []time.Duration

				worker, err := adapter.Start(16, func(c context.Context, j jobqueue.Job) jobqueue.Outcome {
					review9Fix2Mark(j, 1)
					d, err := a.Store.Delivery(c, j)
					if err != nil {
						return jobqueue.Outcome{Err: err}
					}
					stopped := strings.HasPrefix(federation.Host(d.Inbox), "stopped-")
					if mixed && stopped {
						a.mu.Lock()
						a.circuits[federation.Host(d.Inbox)] = &circuit{failures: 5, until: time.Now().Add(2 * time.Second)}
						a.mu.Unlock()
					}
					out := a.Deliver(c, j)
					if out.Err != nil {
						deliveryErrors.Add(1)
					}
					if !stopped && out.Err == nil && out.Delay == 0 {
						final, err := a.Store.Delivery(c, j)
						if err == nil && final.State == "sent" {
							if _, duplicate := seen.LoadOrStore(j, true); !duplicate {
								review9Fix2Finish(j, d.ObjectRef, d.Kind == "Undo")
								if d.Kind == "Undo" {
									controlDone.Add(1)
								} else {
									completed.Add(1)
									var index int
									if _, err := fmt.Sscanf(d.ObjectRef, "https://origin.example/notes/%d", &index); err == nil && index < 5 {
										firstPost.Add(1)
									}
								}
							}
						}
					}
					return out
				})
				if err != nil {
					t.Fatal(err)
				}
				defer worker.Stop(context.Background())
				pumpDone, maintenanceDone := make(chan struct{}), make(chan struct{})
				go func() { defer close(pumpDone); RunOutbox(ctx, a.Store, adapter, adapter, 64) }()
				go func() { defer close(maintenanceDone); RunMaintenance(ctx, a.Store, 30, 90) }()
				defer func() { cancel(); <-pumpDone; <-maintenanceDone }()
				actor := "https://source.example/author"
				start := time.Now()
				for n := 0; n < size/20; n++ {
					object := fmt.Sprintf("https://origin.example/notes/%d", n)
					body, _ := json.Marshal(map[string]any{"@context": federation.AS, "id": fmt.Sprintf("https://source.example/e2e-announce-%d", n), "type": "Announce", "actor": actor, "object": object, "to": []string{federation.Public}})
					at := time.Now()
					accepted.Store(object, at)
					if code := signedInbox(t, a, key, string(body), actor); code != 202 {
						t.Fatal("E2E admission", code)
					}
					admissionSamples = append(admissionSamples, time.Since(at))
					if n == size/40 {
						for firstPost.Load() < 100 {
							if deliveryErrors.Load() != 0 {
								t.Fatal("E2E delivery failed before first audience completed", deliveryErrors.Load())
							}
							select {
							case <-ctx.Done():
								t.Fatal("first audience not delivered", ctx.Err())
							case <-time.After(10 * time.Millisecond):
							}
						}
						for x := 0; x < 5; x++ {
							object := fmt.Sprintf("https://origin.example/notes/%d", x)
							acceptedControl.Store(object, time.Now())
							undo, _ := json.Marshal(map[string]any{"@context": federation.AS, "id": fmt.Sprintf("https://source.example/e2e-undo-%d", x), "type": "Undo", "actor": actor, "object": fmt.Sprintf("https://source.example/e2e-announce-%d", x)})
							if code := signedInbox(t, a, key, string(undo), actor); code != 202 {
								t.Fatal("E2E Undo admission", code)
							}
						}

					}
				}
				nextLog := time.Now()
				for completed.Load() < int64(size) || controlDone.Load() < 100 {
					if invalid.Load() != 0 || deliveryErrors.Load() != 0 {
						t.Fatal("E2E delivery/signature failures", deliveryErrors.Load(), invalid.Load())
					}
					if time.Now().After(nextLog) {
						t.Logf("e2e_progress jobs=%d windows=%t sent=%d control=%d elapsed_s=%.1f", size, windows, completed.Load(), controlDone.Load(), time.Since(start).Seconds())
						nextLog = time.Now().Add(10 * time.Second)
					}
					select {
					case <-ctx.Done():
						t.Fatal("E2E did not drain", ctx.Err())
					case <-time.After(100 * time.Millisecond):
					}
				}
				elapsed := time.Since(start)
				commandsAfter, err := rdb.Info(ctx, "stats").Result()
				if err != nil {
					t.Fatal("Redis measurement unavailable", err)
				}
				parseCommands := func(info string) int64 {
					for _, line := range strings.Split(info, "\n") {
						var value int64
						if _, err := fmt.Sscanf(strings.TrimSpace(line), "total_commands_processed:%d", &value); err == nil {
							return value
						}
					}
					return 0
				}
				if parseCommands(commandsBefore) == 0 || parseCommands(commandsAfter) == 0 {
					t.Fatal("Redis command counter missing")
				}
				if stoppedPosts.Load() != 0 {
					t.Fatal("stopped destinations recovered unexpectedly", stoppedPosts.Load())
				}
				t.Logf("fix2_e2e mixed=%t normal=%d control=%d elapsed_ms=%.3f throughput=%.3f admission_p95_ms=%.3f redis_commands=%d", mixed, completed.Load(), controlDone.Load(), float64(elapsed.Microseconds())/1000, float64(size)/elapsed.Seconds(), review9Percentile(admissionSamples, 95), parseCommands(commandsAfter)-parseCommands(commandsBefore))
				review9Fix2Report(t, &accepted, &acceptedControl)

			})
		}
	}
}
