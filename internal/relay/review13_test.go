package relay

import (
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type stalledReader struct {
	started chan struct{}
	release chan struct{}
}

func (r stalledReader) Read([]byte) (int, error) {
	r.started <- struct{}{}
	<-r.release
	return 0, io.ErrUnexpectedEOF
}
func exerciseSlowBodies(t *testing.T, a *App, send func() int) {
	t.Helper()
	if cap(a.incoming) != 8 {
		t.Fatal("unexpected inbox capacity")
	}
	routes := a.Routes()
	for i := 0; i < 10; i++ {
		started, release, done := make(chan struct{}, 8), make(chan struct{}), make(chan struct{}, 8)
		for range 8 {
			go func() {
				req := httptest.NewRequest("POST", a.Base+"/inbox", stalledReader{started, release})
				req.Header.Set("Content-Type", federation.MediaType)
				routes.ServeHTTP(httptest.NewRecorder(), req)
				done <- struct{}{}
			}()
		}
		timeout := time.After(3 * time.Second)
		for range 8 {
			select {
			case <-started:
			case <-timeout:
				close(release)
				t.Fatal("body admission stalled")
			}
		}
		status := send()
		close(release)
		for range 8 {
			select {
			case <-done:
			case <-timeout:
				t.Fatal("body reader leaked")
			}
		}
		if status != 429 || len(a.incoming) != 0 {
			t.Fatal(status, len(a.incoming))
		}
	}
}

func TestReview13GoneBurst(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := t.Context()
	const n = 12
	for i := range n {
		host := fmt.Sprintf("peer-%d.example", i)
		a.Allowed[host] = true
		base := "https://" + host
		if err := a.Store.Subscribe(ctx, store.Member{Actor: base + "/actor", Host: host, Inbox: base + "/inbox", FollowID: base + "/follow", Target: a.actor()}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), n+1)
	if err != nil || len(jobs) != n {
		t.Fatal(err, len(jobs))
	}
	var calls sync.Map
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if _, duplicate := calls.LoadOrStore(r.Host, true); duplicate || r.Method != "POST" {
			t.Error("unexpected worker POST")
		}
		return &http.Response{StatusCode: http.StatusGone, Header: http.Header{}, Body: http.NoBody}, nil
	})
	var group sync.WaitGroup
	for _, job := range jobs {
		group.Go(func() { a.Deliver(ctx, job) })
	}
	group.Wait()
	for _, job := range jobs {
		d, err := a.Store.Delivery(ctx, job)
		if err != nil || d.State != "dead" {
			t.Fatal(err, d.State)
		}
	}
	members, err := a.Store.Members(ctx)
	if err != nil || len(members) != n+2 {
		t.Fatal(len(members), err)
	}
	for _, m := range members {
		_, called := calls.Load(m.Host)
		if m.Host == "source.example" || m.Host == "destination.example" {
			if called || m.State != "approved" {
				t.Fatal("unrelated membership affected")
			}
		} else if !called || m.State != "left" {
			t.Fatal("missing 410 transition")
		}
	}
}
