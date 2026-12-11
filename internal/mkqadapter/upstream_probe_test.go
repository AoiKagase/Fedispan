package mkqadapter

// Independent mkq fault probes: no FediSpan handler, store or job payload.
// Private Redis key operations below are fault injection on a disposable
// server ONLY. Production code must use mkq's public API.
import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elythia-network/mkq"
	"github.com/redis/go-redis/v9"
)

type markerFaultConn struct {
	net.Conn
	marker   string
	failures *atomic.Int64
}

func (c *markerFaultConn) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\r\nzadd\r\n")) && bytes.Contains(p, []byte(c.marker)) && c.failures.CompareAndSwap(0, 1) {
		_ = c.Conn.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(p)
}

func TestUpstreamProbeMarkerFailureAfterDelayPrefetch(t *testing.T) {
	// mkq documents up to 30 seconds of delay when the marker owner/marker
	// is lost. A shorter test deadline would misclassify this API contract.
	ctx, _, _, base := probeQueueTimed(t, 45*time.Second)
	var failures, calls atomic.Int64
	dialer := &net.Dialer{}
	c, err := mkq.NewClient(ctx, mkq.Config{KeyPrefix: base[:len(base)-len(":probe:")], Redis: redis.UniversalOptions{Addrs: []string{os.Getenv("FEDISPAN_TEST_REDIS_ADDR")}, MaxRetries: -1, Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &markerFaultConn{Conn: conn, marker: base + "marker", failures: &failures}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	q := mkq.Define[probePayload](c, "probe")
	for _, id := range []string{"probe-held", "probe-sibling"} {
		if _, err := q.Add(ctx, probePayload{Value: id}, mkq.WithJobID(id)); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan string, 3)
	due := time.Now().Add(100 * time.Millisecond)
	w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) {
		if j.ID == "probe-held" && calls.Add(1) == 1 {
			return nil, mkq.Delay(100 * time.Millisecond)
		}
		if j.AttemptsMade != 0 {
			t.Error("Delay consumed failure attempt")
		}
		done <- j.ID
		return nil, nil
	}, mkq.WithConcurrency(1), mkq.WithIdlePollInterval(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop(context.Background())
	seen := map[string]bool{}
	var completedAt time.Time
	for len(seen) < 2 {
		select {
		case id := <-done:
			seen[id] = true
			if id == "probe-held" {
				completedAt = time.Now()
			}
		case <-ctx.Done():
			t.Fatal("marker fault stopped healthy or delayed job", ctx.Err())
		}
	}
	if failures.Load() != 1 {
		t.Fatal("marker failure boundary was not reached")
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("marker_fault injected=%d lateness_ms=%.3f", failures.Load(), float64(completedAt.Sub(due).Microseconds())/1000)
}

type probePayload struct {
	Value string `json:"value"`
}

type replyLossConn struct {
	net.Conn
	lose *atomic.Bool
}

func (c *replyLossConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.lose.CompareAndSwap(true, false) {
		_ = c.Conn.Close()
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestUpstreamProbeBulkUnknownReplyAndPartialFailure(t *testing.T) {
	ctx, _, r, base := probeQueue(t)
	var lose atomic.Bool
	dialer := &net.Dialer{}
	c, err := mkq.NewClient(ctx, mkq.Config{KeyPrefix: base[:len(base)-len(":probe:")], Redis: redis.UniversalOptions{Addrs: []string{os.Getenv("FEDISPAN_TEST_REDIS_ADDR")}, MaxRetries: -1, Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &replyLossConn{Conn: conn, lose: &lose}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	q := mkq.Define[probePayload](c, "probe")
	// Warm script loading and the connection before injecting reply loss.
	if _, err = q.Add(ctx, probePayload{Value: "warm"}, mkq.WithJobID("warm")); err != nil {
		t.Fatal(err)
	}
	lose.Store(true)
	_, err = q.AddBulk(ctx, []mkq.BulkJob[probePayload]{{Payload: probePayload{Value: "unknown"}, Opts: []mkq.AddOption{mkq.WithJobID("unknown")}}})
	if err == nil {
		t.Fatal("lost response reported confirmed")
	}
	j, _, err := q.Get(ctx, "unknown")
	if err != nil || j.Data.Value != "unknown" {
		t.Fatal("unknown outcome did not persist", err)
	}
	// A malformed independent job HASH triggers one script failure while a
	// healthy sibling still commits in the same official AddBulk pipeline.
	if err := r.Set(ctx, base+"wrongtype", "fixture", 0).Err(); err != nil {
		t.Fatal(err)
	}
	out, err := q.AddBulk(ctx, []mkq.BulkJob[probePayload]{
		{Payload: probePayload{Value: "bad"}, Opts: []mkq.AddOption{mkq.WithJobID("wrongtype")}},
		{Payload: probePayload{Value: "good"}, Opts: []mkq.AddOption{mkq.WithJobID("healthy")}},
	})
	var bulk *mkq.BulkAddError
	if !errors.As(err, &bulk) || len(out) != 2 || len(bulk.Errs) != 2 || bulk.Errs[0] == nil || bulk.Errs[1] != nil {
		t.Fatal("partial outcome not separated", err)
	}
	if j, _, err := q.Get(ctx, "healthy"); err != nil || j.Data.Value != "good" {
		t.Fatal("healthy sibling not committed", err)
	}
}

func probeQueue(t *testing.T) (context.Context, *mkq.Queue[probePayload], *redis.Client, string) {
	return probeQueueTimed(t, 20*time.Second)
}

func probeQueueTimed(t *testing.T, timeout time.Duration) (context.Context, *mkq.Queue[probePayload], *redis.Client, string) {
	t.Helper()
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	prefix := fmt.Sprintf("fedispan-r8-probe-%d", time.Now().UnixNano())
	c, err := mkq.NewClient(ctx, mkq.Config{Redis: redis.UniversalOptions{Addrs: []string{addr}, PoolSize: 256}, KeyPrefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	r := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	t.Cleanup(func() { _ = r.Close() })
	return ctx, mkq.Define[probePayload](c, "probe"), r, prefix + ":probe:"
}

func TestUpstreamProbeBulkCollisionReturnsInputPayload(t *testing.T) {
	ctx, q, _, _ := probeQueue(t)
	for _, state := range []string{"waiting", "completed", "failed"} {
		id := "collision-" + state
		old := probePayload{Value: "saved"}
		if _, err := q.Add(ctx, old, mkq.WithJobID(id)); err != nil {
			t.Fatal(err)
		}
		if state != "waiting" {
			w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) {
				if j.ID == id && state == "failed" {
					return nil, mkq.ErrUnrecoverable
				}
				return nil, nil
			}, mkq.WithConcurrency(1))
			if err != nil {
				t.Fatal(err)
			}
			for {
				_, s, err := q.Get(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if !s.FinishedOn.IsZero() {
					if (state == "failed") != (s.FailedReason != "") {
						t.Fatal("terminal probe did not reach expected state")
					}
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := w.Drain(ctx); err != nil {
				t.Fatal(err)
			}
		}
		input := probePayload{Value: "new"}
		out, err := q.AddBulk(ctx, []mkq.BulkJob[probePayload]{{Payload: input, Opts: []mkq.AddOption{mkq.WithJobID(id)}}})
		if err != nil || len(out) != 1 || out[0].Data != input {
			t.Fatal("upstream acknowledgement contract changed", err)
		}
		saved, _, err := q.Get(ctx, id)
		if err != nil || saved.Data != old {
			t.Fatal("collision overwrote saved payload", err)
		}
	}
}

func TestUpstreamProbeHashOnlyAndIDOnly(t *testing.T) {
	ctx, q, r, base := probeQueue(t)
	if _, err := q.Add(ctx, probePayload{Value: "orphan"}, mkq.WithJobID("orphan")); err != nil {
		t.Fatal(err)
	}
	if err := r.LRem(ctx, base+"wait", 0, "orphan").Err(); err != nil {
		t.Fatal(err)
	}
	j, state, err := q.Get(ctx, "orphan")
	if err != nil || j == nil || !state.FinishedOn.IsZero() {
		t.Fatal("HASH-only snapshot changed", err)
	}
	if _, err := q.Add(ctx, probePayload{Value: "orphan"}, mkq.WithJobID("orphan")); err != nil {
		t.Fatal(err)
	}
	if n, err := r.LLen(ctx, base+"wait").Result(); err != nil || n != 0 {
		t.Fatal("HASH-only re-add unexpectedly repaired membership", n, err)
	}
	if _, err := q.Add(ctx, probePayload{Value: "missing"}, mkq.WithJobID("missing")); err != nil {
		t.Fatal(err)
	}
	if err := r.Del(ctx, base+"missing").Err(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := q.Get(ctx, "missing"); !errors.Is(err, mkq.ErrJobNotFound) {
		t.Fatal("ID-only job was not missing", err)
	}
	if _, err := q.Add(ctx, probePayload{Value: "sibling"}, mkq.WithJobID("sibling")); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 4)
	w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) { done <- j.ID; return nil, nil }, mkq.WithConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop(context.Background())
	for {
		select {
		case id := <-done:
			if id == "orphan" {
				t.Fatal("unreachable HASH dispatched")
			}
			if id == "sibling" {
				return
			}
		case <-ctx.Done():
			t.Fatal("ID-only fault stopped healthy sibling")
		}
	}
}

func TestUpstreamProbePausedDelayedAndScriptFlush(t *testing.T) {
	ctx, q, r, _ := probeQueue(t)
	if err := q.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Add(ctx, probePayload{Value: "paused"}, mkq.WithJobID("probe-paused")); err != nil {
		t.Fatal(err)
	}
	if j, s, err := q.Get(ctx, "probe-paused"); err != nil || j == nil || !s.FinishedOn.IsZero() {
		t.Fatal("paused snapshot", err)
	}
	if err := r.ScriptFlush(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Add(ctx, probePayload{Value: "delayed"}, mkq.WithJobID("probe-delayed"), mkq.WithDelay(100*time.Millisecond)); err != nil {
		t.Fatal("NOSCRIPT fallback", err)
	}
	if err := q.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 2)
	w, err := mkq.Process(q, func(_ context.Context, j *mkq.Job[probePayload]) (any, error) { done <- j.ID; return nil, nil }, mkq.WithConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop(context.Background())
	seen := map[string]bool{}
	for n := 0; n < 2; n++ {
		select {
		case id := <-done:
			if seen[id] {
				t.Fatal("duplicate dispatch before both jobs completed")
			}
			seen[id] = true
		case <-ctx.Done():
			t.Fatal("paused/delayed did not resume")
		}
	}
	if !seen["probe-paused"] || !seen["probe-delayed"] {
		t.Fatal("missing resumed job")
	}
	if err := w.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}
