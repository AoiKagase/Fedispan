package relay

import (
	"context"
	"example.com/fedispan/internal/federation"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProxyFailureDoesNotLeaveOrConsumeRecipientRetry(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	if err := a.Store.Publish(ctx, "https://source.example/a/proxy", "https://source.example/alice", "source.example", "https://source.example/n/proxy"); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) { return nil, &federation.ProxyError{Category: "connect"} })
	out := a.Deliver(ctx, jobs[0])
	if out.Delay <= 0 || out.Err != nil || out.Permanent {
		t.Fatalf("proxy outage consumed recipient retry: %+v", out)
	}
	members, err := a.Store.Members(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.State != "approved" {
			t.Fatal("proxy failure changed membership")
		}
	}
	d, err := a.Store.Delivery(ctx, jobs[0])
	if err != nil || d.State != "pending" {
		t.Fatal("proxy failure made delivery terminal", err)
	}
	if len(a.circuits) != 0 {
		t.Fatal("proxy failure poisoned recipient circuit")
	}
	a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 202, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	a.Deliver(ctx, jobs[0])
	d, err = a.Store.Delivery(ctx, jobs[0])
	if err != nil || d.State != "sent" {
		t.Fatal("same durable job did not recover after proxy failure", err)
	}
}

func TestProxyWaitingCountUsesLedgerPolicy(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	if err := a.Store.Publish(ctx, "https://source.example/a/waiting", "https://source.example/alice", "source.example", "https://source.example/n/waiting"); err != nil {
		t.Fatal(err)
	}
	count, err := a.Store.CountEligibleOutstanding(ctx, []string{"source.example", "destination.example"})
	if err != nil || count != 1 {
		t.Fatal("eligible waiting count", count, err)
	}
	count, err = a.Store.CountEligibleOutstanding(ctx, []string{"source.example"})
	if err != nil || count != 0 {
		t.Fatal("uninvited recipient counted", count, err)
	}
	if err := a.Store.Suspend(ctx, "https://destination.example/actor"); err != nil {
		t.Fatal(err)
	}
	count, err = a.Store.CountEligibleOutstanding(ctx, []string{"source.example", "destination.example"})
	if err != nil || count != 0 {
		t.Fatal("blocked recipient counted", count, err)
	}
}

func TestDestinationNetworkFailuresHaveSanitizedCategories(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	if err := a.Store.Publish(ctx, "https://source.example/a/categories", "https://source.example/alice", "source.example", "https://source.example/n/categories"); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) { return nil, federation.ErrDestinationTLS })
	out := a.Deliver(ctx, jobs[0])
	if out.Err == nil || out.Err.Error() != "delivery destination_tls error" {
		t.Fatalf("missing sanitized destination category: %+v", out)
	}
}
