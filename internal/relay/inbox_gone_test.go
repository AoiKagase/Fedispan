package relay

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

// Removing the worker's Gone transition must leave this test red, even though
// generic permanent HTTP failure still records a dead delivery.
func TestInboxGoneWorker(t *testing.T) {
	for _, code := range []int{200, 201, 202, 204, 301, 302, 307, 308, 400, 401, 403, 404, 408, 409, 410, 413, 415, 422, 429, 500, 502, 503, 504, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			a, _ := lifecycleApp(t)
			ctx := context.Background()
			for i := 0; i < 2; i++ {
				if err := a.Store.Publish(ctx, fmt.Sprintf("https://source.example/a/%d", i), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/n/%d", i)); err != nil {
					t.Fatal(err)
				}
			}
			jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
			if err != nil || len(jobs) != 2 {
				t.Fatal(jobs, err)
			}
			if code == 410 {
				if err := a.Store.Transition(ctx, jobs[1], "pending", "queued", ""); err != nil {
					t.Fatal(err)
				}
			}
			a.HTTP = federation.NewHTTPClient()
			calls := 0
			a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "POST" || r.URL.String() != "https://destination.example/inbox" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				if code == 0 {
					return nil, context.DeadlineExceeded
				}
				headers := http.Header{"Retry-After": []string{"60"}}
				if code >= 300 && code < 400 {
					headers.Set("Location", "https://other.example/inbox")
				}
				return &http.Response{StatusCode: code, Header: headers, Body: io.NopCloser(strings.NewReader(`{"actor":"https://source.example/actor"}`))}, nil
			})
			out := a.Deliver(ctx, jobs[0])
			if calls != 1 {
				t.Fatal("unexpected HTTP requests", calls)
			}
			ms, err := a.Store.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				want := "approved"
				if code == 410 && m.Host == "destination.example" {
					want = "left"
				}
				if m.State != want {
					t.Errorf("%s state=%s want=%s", m.Actor, m.State, want)
				}
			}
			d, err := a.Store.Delivery(ctx, jobs[0])
			if err != nil {
				t.Fatal(err)
			}
			want := "dead"
			if code >= 200 && code < 300 {
				want = "sent"
			}
			if code == 0 || code == 408 || code == 429 || code >= 500 {
				want = "pending"
			}
			if d.State != want {
				t.Errorf("delivery=%s want=%s", d.State, want)
			}
			if code == 429 && out.RetryAfter != time.Minute {
				t.Errorf("RetryAfter=%s", out.RetryAfter)
			}
			if code == 410 {
				remaining, _ := a.Store.Delivery(ctx, jobs[1])
				if remaining.State != "cancelled" {
					t.Errorf("remaining=%s", remaining.State)
				}
				if err := a.Store.Retry(ctx, jobs[0].DeliveryID); err == nil {
					t.Error("old delivery retry allowed")
				}
				if ok, err := a.Store.CommunicationAllowed(ctx, "destination.example"); err != nil || !ok {
					t.Fatal("410 blocked communication", err)
				}
				m := store.Member{Actor: "https://destination.example/actor", Host: "destination.example", Inbox: "https://destination.example/new-inbox", FollowID: "https://destination.example/follow/new", Target: "https://relay.example/actor"}
				if err := a.Store.Subscribe(ctx, m, true); err != nil {
					t.Fatal(err)
				}
				ms, _ = a.Store.Members(ctx)
				for _, m := range ms {
					if m.Host == "destination.example" && m.State != "pending" {
						t.Error("410 rejoin bypassed administrator approval")
					}
				}
				if pending, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10); err != nil || len(pending) != 0 {
					t.Fatal("delivery before rejoin approval", pending, err)
				}
				if err := a.Store.Approve(ctx, m.Actor); err != nil {
					t.Fatal(err)
				}
				if err := a.Store.Retry(ctx, jobs[0].DeliveryID); err == nil {
					t.Error("new approval revived old enrollment delivery")
				}
				fresh, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
				if err != nil || len(fresh) != 1 {
					t.Fatal("missing new Follow delivery", fresh, err)
				}
				freshDelivery, err := a.Store.Delivery(ctx, fresh[0])
				if err != nil || freshDelivery.RecipientFollow != m.FollowID || freshDelivery.Inbox != m.Inbox {
					t.Fatal("incorrect rejoin generation or Inbox", freshDelivery, err)
				}
				a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
					if r.Method != "POST" || r.URL.String() != m.Inbox {
						t.Errorf("rejoin endpoint: %s %s", r.Method, r.URL)
					}
					return &http.Response{StatusCode: 202, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
				})
				if out := a.Deliver(ctx, fresh[0]); out.Err != nil {
					t.Fatal("new generation delivery failed", out)
				}
				a.Deliver(ctx, jobs[0]) // A Redis replay must not send or undo re-enrollment.
				ms, _ = a.Store.Members(ctx)
				for _, m := range ms {
					if m.State != "approved" {
						t.Error("old job terminated new enrollment")
					}
				}
			}
		})
	}
}

func TestInboxGoneWorkerRetriesFailedTransaction(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "copy.db")
	if err := a.Store.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, path, "https://relay.example")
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
	if _, err = db.Exec(`CREATE TRIGGER fail_gone BEFORE INSERT ON membership_events BEGIN SELECT RAISE(ABORT,'injected transaction failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(ctx, "https://source.example/tx", "https://source.example/alice", "source.example", "https://source.example/tx/n"); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	out := a.Deliver(ctx, jobs[0])
	if out.Err == nil || out.Permanent {
		t.Fatal("failed commit was acknowledged as terminal", out)
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil || d.State != "pending" {
		t.Fatal(d.State, err)
	}
	if ok, err := s.ApprovedHost(ctx, "destination.example"); err != nil || !ok {
		t.Fatal("membership partially committed", err)
	}
	if _, err = db.Exec("DROP TRIGGER fail_gone"); err != nil {
		t.Fatal(err)
	}
	if out = a.Deliver(ctx, jobs[0]); !out.Permanent {
		t.Fatal("retry did not commit", out)
	}
	if ok, err := s.ApprovedHost(ctx, "destination.example"); err != nil || ok {
		t.Fatal("successful retry retained membership", err)
	}
}

func TestInboxGoneLateResponseAfterRejoinOrSuspend(t *testing.T) {
	for _, action := range []string{"rejoin", "suspend", "remote block"} {
		t.Run(action, func(t *testing.T) {
			a, _ := lifecycleApp(t)
			ctx := context.Background()
			if err := a.Store.Publish(ctx, "https://source.example/a", "https://source.example/alice", "source.example", "https://source.example/n"); err != nil {
				t.Fatal(err)
			}
			jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
				actor := "https://destination.example/actor"
				switch action {
				case "suspend":
					err = a.Store.Suspend(ctx, actor)
				case "remote block":
					err = a.Store.Block(ctx, "https://destination.example/block", actor)
				case "rejoin":
					err = a.Store.Undo(ctx, "https://destination.example/undo", actor, "https://destination.example/follow", "https://relay.example/actor")
					if err == nil {
						err = a.Store.Subscribe(ctx, store.Member{Actor: actor, Host: "destination.example", Inbox: "https://destination.example/inbox", FollowID: "https://destination.example/follow/new", Target: "https://relay.example/actor"}, false)
					}
					if err == nil {
						err = a.Store.Approve(ctx, actor)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			a.Deliver(ctx, jobs[0])
			ms, err := a.Store.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				if m.Host == "destination.example" {
					want := "suspended"
					if action == "rejoin" {
						want = "approved"
					}
					if m.State != want {
						t.Fatal(m.State, want)
					}
				}
			}
			events, err := a.Store.MembershipEvents(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range events {
				if e.Reason == "inbox_gone" {
					t.Fatal("late 410 overwrote termination cause")
				}
			}
		})
	}
}

func TestInboxGoneConcurrentWorkers(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for i := 0; i < 2; i++ {
		if err := a.Store.Publish(ctx, fmt.Sprintf("https://source.example/a/%d", i), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/n/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func() { defer wg.Done(); a.Deliver(ctx, job) }()
	}
	for range 2 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("workers did not reach HTTP", ctx.Err())
		}
	}
	close(release)
	wg.Wait()
	events, err := a.Store.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Cancelled != 1 {
		t.Fatal("duplicate transition or cancellation count", events, err)
	}
}

func TestInboxGoneRegisteredPathsAndUnrelatedGets(t *testing.T) {
	// Different path and Actor types have no special authority. Only the stored
	// endpoint/Actor/Follow tuple matters, even for an explicitly enrolled bot.
	for _, path := range []string{"/actor/inbox", "/inbox", "/any/software/endpoint", "/users/bot/inbox", "/ap/users/12345/inbox"} {
		t.Run(path, func(t *testing.T) {
			a, _ := lifecycleApp(t)
			ctx := context.Background()
			actor := "https://destination.example/actor"
			if err := a.Store.Undo(ctx, "https://destination.example/undo", actor, "https://destination.example/follow", "https://relay.example/actor"); err != nil {
				t.Fatal(err)
			}
			if err := a.Store.Subscribe(ctx, store.Member{Actor: actor, Host: "destination.example", Inbox: "https://destination.example" + path, FollowID: "https://destination.example/new-follow", Target: "https://relay.example/actor"}, true); err != nil {
				t.Fatal(err)
			}
			jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			a.Deliver(ctx, jobs[0])
			ms, err := a.Store.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				if m.Actor == actor && m.State != "left" {
					t.Fatal("path incorrectly classified", m)
				}
			}
		})
	}
	for _, target := range []string{"https://source.example/alice", "https://origin.example/n"} {
		t.Run(target, func(t *testing.T) {
			a, key := lifecycleApp(t)
			ctx := context.Background()
			original := a.HTTP.Transport
			a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" && r.URL.String() == target {
					return &http.Response{StatusCode: 410, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				return original.RoundTrip(r)
			})
			body := `{"id":"https://source.example/boost/gone","type":"Announce","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":"https://origin.example/n"}`
			signedInbox(t, a, key, body, "https://source.example/alice")
			members, err := a.Store.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range members {
				if m.State != "approved" {
					t.Fatal("GET 410 terminated enrollment", m)
				}
			}
			events, err := a.Store.MembershipEvents(ctx)
			if err != nil || len(events) != 0 {
				t.Fatal(events, err)
			}
		})
	}
}
