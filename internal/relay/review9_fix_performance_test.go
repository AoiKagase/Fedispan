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
)

// A synthetic persisted backlog feeds the real outbox/mkq/HTTP worker, while
// new admissions use verified signed inbox requests. This is a local pressure
// experiment, not remote ActivityPub interoperability or a production SLO.
func TestReview9FixMixedBacklogHTTP(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" || addr == "" {
		t.Skip("explicit performance run and disposable Redis required")
	}
	a, key := lifecycleApp(t)
	var stopped atomic.Bool
	stopped.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	for n := 0; n < 16; n++ {
		host := fmt.Sprintf("stopped-%02d.example", n)
		a.Allowed[host] = true
		if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: a.actor()}, true); err != nil {
			t.Fatal(err)
		}
		a.circuits[host] = &circuit{failures: 5, until: time.Now().Add(2 * time.Second)}
	}
	path := filepath.Join(t.TempDir(), "pressure.db")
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
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE deliveries SET state='sent'"); err != nil {
		t.Fatal(err)
	}
	anchor := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/old-create", Actor: "https://source.example/old-author", Author: "https://source.example/old-author", Host: "source.example", Kind: "Create", Object: "https://source.example/old-note", Mode: "reference", Public: true, Version: time.Now()}
	if err := s.Ingest(ctx, anchor); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE deliveries SET state='sent';
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<50000)
 INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,activity_author,original_expires)
 SELECT 'pressure-normal-'||x,m.kind,m.body,m.source_actor,m.source_follow,m.object_ref,unixepoch(),'original',m.source_activity,m.activity_author,unixepoch()+86400 FROM n CROSS JOIN messages m WHERE m.source_activity=?;
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<50000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'pressure-normal-'||x,'pressure-normal-'||x,'https://stopped-'||printf('%02d',(x-1)%16)||'.example/actor','https://stopped-'||printf('%02d',(x-1)%16)||'.example/follow','https://stopped-'||printf('%02d',(x-1)%16)||'.example/inbox',unixepoch(),0 FROM n;`, anchor.ID); err != nil {
		t.Fatal(err)
	}
	undoBody, _ := json.Marshal(map[string]any{"@context": federation.AS, "id": a.Base + "/activities/pressure-undo", "type": "Undo", "actor": a.actor(), "object": map[string]any{"id": a.Base + "/activities/pressure-history", "type": "Announce", "actor": a.actor(), "object": "https://origin.example/pressure-history"}, "to": []string{federation.Public}})
	if _, err := db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('pressure-undo','Undo',?,unixepoch());
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<20000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'pressure-undo-'||x,'pressure-undo','https://stopped-'||printf('%02d',(x-1)%16)||'.example/actor','https://stopped-'||printf('%02d',(x-1)%16)||'.example/follow','https://stopped-'||printf('%02d',(x-1)%16)||'.example/inbox',unixepoch(),0 FROM n;
 INSERT INTO messages(id,kind,body,created) VALUES('gc-marker','Accept',x'',unixepoch()-40*86400);
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated) VALUES('gc-marker','gc-marker','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox','cancelled',unixepoch()-40*86400,unixepoch()-40*86400);`, undoBody); err != nil {
		t.Fatal(err)
	}
	if err := s.RecountCapacity(ctx); err != nil {
		t.Fatal(err)
	}
	s.EnableEnqueueWindows()
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if strings.HasPrefix(r.URL.String(), "https://origin.example/pressure-") {
			body, _ = json.Marshal(map[string]any{"id": r.URL.String(), "type": "Note", "attributedTo": "https://origin.example/author", "to": []string{federation.Public}, "content": "fictitious pressure fixture"})
		} else {
			id := r.URL.String()
			body, _ = json.Marshal(map[string]any{"id": id, "type": "Person", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": id + "#key", "owner": id, "publicKeyPem": federation.PublicPEM(key)}})
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})}
	var invalid, posts, dispatches, delays atomic.Int64
	sink := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || federation.Verify(r, body, a.keyID(), &key.PublicKey, time.Now()) != nil {
			invalid.Add(1)
			w.WriteHeader(400)
			return
		}
		posts.Add(1)
		w.WriteHeader(202)
	}))
	names := []string{"destination.example"}
	for n := 0; n < 16; n++ {
		names = append(names, fmt.Sprintf("stopped-%02d.example", n))
	}
	cert := x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: names, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, &key.PublicKey, key)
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
	a.DeliveryHTTP = &http.Client{Transport: transport, Timeout: 10 * time.Second}
	adapter, err := mkqadapter.Open(ctx, addr, "", fmt.Sprintf("fedispan-r9-mixed-%d", time.Now().UnixNano()), 32)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	var accepted sync.Map
	var seen sync.Map
	var sampleMu sync.Mutex
	var admission, delivery []time.Duration
	worker, err := adapter.Start(32, func(c context.Context, j jobqueue.Job) jobqueue.Outcome {
		dispatches.Add(1)
		d, err := s.Delivery(c, j)
		if err != nil {
			return jobqueue.Outcome{Err: err}
		}
		if stopped.Load() && strings.HasPrefix(federation.Host(d.Inbox), "stopped-") {
			a.mu.Lock()
			a.circuits[federation.Host(d.Inbox)] = &circuit{failures: 5, until: time.Now().Add(2 * time.Second)}
			a.mu.Unlock()
		}
		out := a.Deliver(c, j)
		if out.Delay > 0 {
			delays.Add(1)
		}
		if d.Recipient == "https://destination.example/actor" && out.Err == nil && out.Delay == 0 {
			if at, ok := accepted.Load(d.ObjectRef); ok {
				if _, duplicate := seen.LoadOrStore(j, true); !duplicate {
					final, err := s.Delivery(c, j)
					if err == nil && final.State == "sent" {
						sampleMu.Lock()
						delivery = append(delivery, time.Since(at.(time.Time)))
						sampleMu.Unlock()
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
	go func() { defer close(pumpDone); RunOutbox(ctx, s, adapter, adapter, 64) }()
	go func() { defer close(maintenanceDone); RunMaintenance(ctx, s, 7, 7) }()
	defer func() { cancel(); <-pumpDone; <-maintenanceDone }()
	started := time.Now()
	actorDelete := store.IncomingActivity{ID: "https://source.example/old-author#delete", Actor: anchor.Actor, Author: anchor.Actor, Host: anchor.Host, Kind: "Delete", Object: anchor.Actor, Mode: "reference", CanonicalVerified: true}
	if err := s.Ingest(ctx, actorDelete); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://stopped-00.example/undo-follow", "https://stopped-00.example/actor", "https://stopped-00.example/follow", a.actor()); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 50; n++ {
		object := fmt.Sprintf("https://origin.example/pressure-%d", n)
		body, _ := json.Marshal(map[string]any{"@context": federation.AS, "id": fmt.Sprintf("https://source.example/healthy-%d", n), "type": "Announce", "actor": "https://source.example/healthy-author", "object": object, "to": []string{federation.Public}})
		at := time.Now()
		accepted.Store(object, at)
		if code := signedInbox(t, a, key, string(body), "https://source.example/healthy-author"); code != 202 {
			t.Fatal("pressure admission", code)
		}
		admission = append(admission, time.Since(at))
	}
	var cancelTime, gcTime time.Duration
	checkCancellation := func() {
		var tasks int
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM actor_cancellations WHERE completed=0)+(SELECT count(*) FROM membership_cancellations WHERE completed=0)`).Scan(&tasks); err != nil {
			t.Fatal(err)
		}
		if tasks == 0 && cancelTime == 0 {
			cancelTime = time.Since(started)
			if err := s.Cleanup(ctx, time.Now(), 7, 7, 1000); err != nil {
				t.Fatal(err)
			}
			var marker int
			if err := db.QueryRow("SELECT count(*) FROM deliveries WHERE id='gc-marker'").Scan(&marker); err != nil {
				t.Fatal(err)
			}
			if marker == 0 {
				gcTime = time.Since(started)
			}
		}
	}
	recoveryAt := time.Now().Add(60 * time.Second)
	for time.Now().Before(recoveryAt) && ctx.Err() == nil {
		checkCancellation()
		sampleMu.Lock()
		delivered := len(delivery)
		sampleMu.Unlock()
		if delivered == 50 && cancelTime > 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	sampleMu.Lock()
	beforeRecovery := len(delivery)
	p95 := review9Percentile(delivery, 95)
	sampleMu.Unlock()
	t.Logf("mixed_before_recovery admission_p95_ms=%.3f healthy_delivered=%d healthy_delivery_p95_ms=%.3f cancellation_ms=%.3f gc_ms=%.3f elapsed_ms=%.3f", review9Percentile(admission, 95), beforeRecovery, p95, float64(cancelTime.Microseconds())/1000, float64(gcTime.Microseconds())/1000, float64(time.Since(started).Microseconds())/1000)
	stopped.Store(false)
	a.mu.Lock()
	for n := 0; n < 16; n++ {
		delete(a.circuits, fmt.Sprintf("stopped-%02d.example", n))
	}
	a.mu.Unlock()
	recovery := time.Now()
	nextLog := time.Now()
	var outstanding int
	for ctx.Err() == nil {
		checkCancellation()
		if err := db.QueryRow("SELECT count(*) FROM deliveries WHERE state IN ('pending','queued')").Scan(&outstanding); err != nil {
			t.Fatal(err)
		}
		if outstanding == 0 && cancelTime > 0 && gcTime > 0 {
			break
		}
		if time.Now().After(nextLog) {
			t.Logf("mixed_recovery outstanding=%d elapsed_s=%.1f posts=%d", outstanding, time.Since(recovery).Seconds(), posts.Load())
			nextLog = time.Now().Add(10 * time.Second)
		}
		time.Sleep(200 * time.Millisecond)
	}
	sampleMu.Lock()
	finalDelivered := len(delivery)
	finalP95 := review9Percentile(delivery, 95)
	sampleMu.Unlock()
	t.Logf("mixed_final outstanding=%d healthy_delivered=%d healthy_delivery_p95_ms=%.3f recovery_ms=%.3f cancellation_ms=%.3f gc_ms=%.3f dispatches=%d delays=%d invalid_signatures=%d", outstanding, finalDelivered, finalP95, float64(time.Since(recovery).Microseconds())/1000, float64(cancelTime.Microseconds())/1000, float64(gcTime.Microseconds())/1000, dispatches.Load(), delays.Load(), invalid.Load())
	if ctx.Err() != nil || outstanding != 0 || finalDelivered != 50 || invalid.Load() != 0 || cancelTime == 0 || gcTime == 0 {
		t.Error("mixed backlog failed completion/GC/recovery criteria")
	}
}
