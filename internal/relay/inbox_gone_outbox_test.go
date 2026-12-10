package relay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"example.com/fedispan/internal/jobqueue"
)

// Model a worker that receives Gone before AddBulk's successful reply reaches
// Pump. Late producer acknowledgements must preserve the committed termination.
func TestInboxGoneBeforeBatchAcknowledgement(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	for i := range 2 {
		if err := a.Store.Publish(ctx, fmt.Sprintf("https://source.example/a/%d", i), "https://source.example/alice", "source.example", fmt.Sprintf("https://source.example/n/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	requests := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != http.MethodPost || r.URL.String() != "https://destination.example/inbox" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: http.StatusGone, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	var submitted []jobqueue.Job
	p := resultProducer(func(jobs []jobqueue.Job) []jobqueue.Result {
		submitted = append([]jobqueue.Job(nil), jobs...)
		if len(jobs) != 2 {
			t.Fatal("batch length", len(jobs))
		}
		if outcome := a.Deliver(ctx, jobs[0]); !outcome.Permanent {
			t.Fatal("410 did not terminate delivery", outcome)
		}
		return []jobqueue.Result{{Job: jobs[0]}, {Job: jobs[1]}}
	})
	if err := Pump(ctx, a.Store, p, 10); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"dead", "cancelled"} {
		d, err := a.Store.Delivery(ctx, submitted[i])
		if err != nil || d.State != want {
			t.Fatalf("item %d: state=%s want=%s err=%v", i, d.State, want, err)
		}
		a.Deliver(ctx, submitted[i]) // A stale queued job must not send again.
	}
	if requests != 1 {
		t.Fatal("terminated enrollment sent again", requests)
	}
	events, err := a.Store.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Reason != "inbox_gone" {
		t.Fatal("termination history", events, err)
	}
}
