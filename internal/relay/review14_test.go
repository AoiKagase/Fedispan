package relay

import (
	"example.com/fedispan/internal/federation"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReview14SignedRecovery(t *testing.T) {
	a, key := lifecycleApp(t)
	base := a.HTTP.Transport
	gets := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatal("unexpected outbound request")
		}
		gets++
		if r.URL.String() == "https://source.example/n" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {federation.MediaType}}, Body: io.NopCloser(strings.NewReader(`{"id":"https://source.example/n","type":"Note","updated":"2025-01-01T00:00:00Z","attributedTo":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"]}`))}, nil
		}
		return base.RoundTrip(r)
	})
	const actor = "https://source.example/one"
	check := func(kind, body string, want int) {
		t.Helper()
		before := gets
		code := signedInbox(t, a, key, body, actor)
		t.Log(kind, code, "GET", gets-before)
		if code != 202 || gets-before != want {
			t.Errorf("%s status %d gets %d", kind, code, gets-before)
		}
	}
	const boost = `{"id":"https://source.example/boost","type":"Announce","actor":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"],"object":"https://origin.example/n"}`
	check("Announce", boost, 2)
	const undo = `{"id":"https://source.example/undo","type":"Undo","actor":"https://source.example/one","object":"https://source.example/boost"}`
	before := gets
	sample := func() (int, int64) {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return runtime.NumGoroutine(), int64(m.HeapAlloc)
	}
	flood := func() { exerciseSlowBodies(t, a, func() int { return signedInbox(t, a, key, undo, actor) }) }
	flood()
	g, h := sample()
	for range 10 {
		flood()
	}
	g2, h2 := sample()
	t.Log("goroutine delta", g2-g, "heap delta", h2-h)
	if g2-g > 8 || h2-h > 4<<20 || gets != before {
		t.Fatal("retained resources or GET during overload")
	}
	start := time.Now()
	check("Undo", undo, 1)
	t.Log("retry", time.Since(start))
	stats, err := a.Store.Stats(t.Context())
	if err != nil || stats["cancelled"] != 1 {
		t.Fatal("missing cancellation", err)
	}
	for i, kind := range []string{"Create", "Update"} {
		body := fmt.Sprintf(`{"id":"https://source.example/activity/%d","type":"%s","actor":"%s","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","updated":"2025-01-0%dT00:00:00Z","attributedTo":"%s","to":["https://www.w3.org/ns/activitystreams#Public"]}}`, i, kind, actor, i+1, actor)
		check(kind, body, 2-i)
	}
	check("Delete", `{"id":"https://source.example/delete","type":"Delete","actor":"https://source.example/one","object":"https://source.example/n"}`, 1)
}
