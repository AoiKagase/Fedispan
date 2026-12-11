package relay

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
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

func review9Percentile(samples []time.Duration, p int) float64 {
	if len(samples) == 0 {
		return 0
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return float64(samples[(len(samples)-1)*p/100].Microseconds()) / 1000
}

func TestReview9QueueHTTPE2EPerformance(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" || addr == "" {
		t.Skip("explicit performance run and disposable Redis required")
	}
	for _, size := range []int{10000, 100000} {
		for _, windows := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/windows_%t", size, windows), func(t *testing.T) {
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
				initial, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, j := range initial {
					if err := a.Store.Finish(ctx, j, "sent", ""); err != nil {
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
				var invalid, deliveryErrors, completed, controlDone, firstPost atomic.Int64
				sink := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || federation.Verify(r, body, a.keyID(), &key.PublicKey, time.Now()) != nil {
						invalid.Add(1)
						w.WriteHeader(400)
						return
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
				commandsBefore, _ := rdb.Info(ctx, "stats").Result()
				var accepted sync.Map
				var seen sync.Map
				var sampleMu sync.Mutex
				var deliverySamples, admissionSamples, controlSamples []time.Duration
				var controlStart atomic.Int64
				worker, err := adapter.Start(16, func(c context.Context, j jobqueue.Job) jobqueue.Outcome {
					d, err := a.Store.Delivery(c, j)
					if err != nil {
						return jobqueue.Outcome{Err: err}
					}
					out := a.Deliver(c, j)
					if out.Err != nil {
						deliveryErrors.Add(1)
					}
					if out.Err == nil && out.Delay == 0 {
						final, err := a.Store.Delivery(c, j)
						if err == nil && final.State == "sent" {
							if _, duplicate := seen.LoadOrStore(j, true); !duplicate {
								sampleMu.Lock()
								if d.Kind == "Undo" {
									controlDone.Add(1)
									controlSamples = append(controlSamples, time.Since(time.Unix(0, controlStart.Load())))
								} else {
									completed.Add(1)
									if d.ObjectRef == "https://origin.example/notes/0" {
										firstPost.Add(1)
									}
									if start, ok := accepted.Load(d.ObjectRef); ok {
										deliverySamples = append(deliverySamples, time.Since(start.(time.Time)))
									}
								}
								sampleMu.Unlock()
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
					accepted.Store(object, time.Now())
					at := time.Now()
					if code := signedInbox(t, a, key, string(body), actor); code != 202 {
						t.Fatal("E2E admission", code)
					}
					admissionSamples = append(admissionSamples, time.Since(at))
					if n == size/40 {
						for firstPost.Load() < 20 {
							if deliveryErrors.Load() != 0 {
								t.Fatal("E2E delivery failed before first audience completed", deliveryErrors.Load())
							}
							select {
							case <-ctx.Done():
								t.Fatal("first audience not delivered", ctx.Err())
							case <-time.After(10 * time.Millisecond):
							}
						}
						controlStart.Store(time.Now().UnixNano())
						undo, _ := json.Marshal(map[string]any{"@context": federation.AS, "id": "https://source.example/e2e-undo", "type": "Undo", "actor": actor, "object": "https://source.example/e2e-announce-0"})
						if code := signedInbox(t, a, key, string(undo), actor); code != 202 {
							t.Fatal("E2E Undo admission", code)
						}
					}
				}
				nextLog := time.Now()
				for completed.Load() < int64(size) || controlDone.Load() < 20 {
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
				commandsAfter, _ := rdb.Info(ctx, "stats").Result()
				parseCommands := func(info string) int64 {
					for _, line := range strings.Split(info, "\n") {
						var value int64
						if _, err := fmt.Sscanf(strings.TrimSpace(line), "total_commands_processed:%d", &value); err == nil {
							return value
						}
					}
					return 0
				}
				sampleMu.Lock()
				t.Logf("review9_e2e jobs=%d windows=%t elapsed_ms=%.3f throughput=%.3f admission_p95_ms=%.3f admission_p99_ms=%.3f delivery_p95_ms=%.3f delivery_p99_ms=%.3f control_p95_ms=%.3f control_p99_ms=%.3f redis_commands=%d production_slo=false", size, windows, float64(elapsed.Microseconds())/1000, float64(size)/elapsed.Seconds(), review9Percentile(admissionSamples, 95), review9Percentile(admissionSamples, 99), review9Percentile(deliverySamples, 95), review9Percentile(deliverySamples, 99), review9Percentile(controlSamples, 95), review9Percentile(controlSamples, 99), parseCommands(commandsAfter)-parseCommands(commandsBefore))
				sampleMu.Unlock()
			})
		}
	}
}
