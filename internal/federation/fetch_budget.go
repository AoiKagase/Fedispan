package federation

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"example.com/fedispan/internal/telemetry"
)

var ErrFetchLimited = errors.New("outbound fetch rate limited")

const (
	fetchHostRate   = 2.0
	fetchHostBurst  = 4.0
	fetchTotalRate  = 8.0
	fetchTotalBurst = 16.0
	fetchHostLimit  = 100
)

type fetchBucket struct {
	tokens float64
	at     time.Time
}

func (b fetchBucket) refill(at time.Time, rate, burst float64) fetchBucket {
	b.tokens = min(burst, b.tokens+max(0, at.Sub(b.at).Seconds())*rate)
	b.at = at
	return b
}

type fetchBudgetTransport struct {
	base  http.RoundTripper
	mu    sync.Mutex
	hosts map[string]fetchBucket
	total fetchBucket
	now   func() time.Time
}

// WithFetchLimits clones the client, leaving delivery POST transport untouched.
// URL, headers, signing, redirect and SSRF/proxy policies remain on that client.
func WithFetchLimits(client *http.Client) *http.Client {
	copy := *client
	base := client.Transport
	if base == nil {
		base = NewHTTPClient().Transport
	}
	copy.Transport = &fetchBudgetTransport{base: base, hosts: make(map[string]fetchBucket), total: fetchBucket{tokens: fetchTotalBurst, at: time.Now()}, now: time.Now}
	return &copy
}

func (t *fetchBudgetTransport) allow(host string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.now()
	t.total = t.total.refill(at, fetchTotalRate, fetchTotalBurst)
	b, exists := t.hosts[host]
	if !exists {
		if len(t.hosts) >= fetchHostLimit {
			// Only a fully replenished bucket may be forgotten. Recreating it
			// cannot grant tokens earlier than its existing refill schedule.
			for h, old := range t.hosts {
				if old.refill(at, fetchHostRate, fetchHostBurst).tokens >= fetchHostBurst {
					delete(t.hosts, h)
					break
				}
			}
			if len(t.hosts) >= fetchHostLimit {
				return false
			}
		}
		b = fetchBucket{tokens: fetchHostBurst, at: at}
	}
	b = b.refill(at, fetchHostRate, fetchHostBurst)
	if b.tokens < 1 || t.total.tokens < 1 {
		return false
	}
	b.tokens--
	t.total.tokens--
	t.hosts[host] = b
	return true
}

func (t *fetchBudgetTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	host := Host(r.URL.String())
	if host == "" {
		return nil, ErrUnsafeDestination
	}
	if !t.allow(host) {
		telemetry.FetchLimited.Add(1)
		return nil, ErrFetchLimited
	}
	telemetry.FetchRequests.Add(1)
	resp, err := t.base.RoundTrip(r)
	if err != nil || resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		telemetry.FetchFailures.Add(1)
	}
	return resp, err
}

func (t *fetchBudgetTransport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
