package relay

import (
	"sync"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

// tools/review9_fix2_compare.py instruments temporary source copies only.
// These callbacks are not compiled into the product or its normal execution.
var review9Fix2Instrumented = false

type review9Fix2Stages struct {
	at       [4]time.Time // PrepareEnqueue returned, dispatch, connection slot, HTTP body read
	object   string
	control  bool
	finished bool
}

var review9Fix2Trace struct {
	sync.Mutex
	jobs map[jobqueue.Job]*review9Fix2Stages
}

func review9Fix2Reset() {
	review9Fix2Trace.Lock()
	defer review9Fix2Trace.Unlock()
	review9Fix2Trace.jobs = map[jobqueue.Job]*review9Fix2Stages{}
}

func review9Fix2Mark(j jobqueue.Job, stage int) {
	review9Fix2Trace.Lock()
	defer review9Fix2Trace.Unlock()
	x := review9Fix2Trace.jobs[j]
	if x == nil {
		x = &review9Fix2Stages{}
		review9Fix2Trace.jobs[j] = x
	}
	if x.at[stage].IsZero() {
		x.at[stage] = time.Now()
	}
}

func review9Fix2Reservation(cs []store.EnqueueCandidate) {
	for _, c := range cs {
		review9Fix2Mark(c.Job, 0)
	}
}

func review9Fix2Finish(j jobqueue.Job, object string, control bool) {
	review9Fix2Trace.Lock()
	defer review9Fix2Trace.Unlock()
	x := review9Fix2Trace.jobs[j]
	x.object, x.control, x.finished = object, control, true
}

func review9Fix2Report(t *testing.T, ordinary, controls *sync.Map) {
	t.Helper()
	review9Fix2Trace.Lock()
	defer review9Fix2Trace.Unlock()
	for _, control := range []bool{false, true} {
		var samples [5][]time.Duration
		for _, x := range review9Fix2Trace.jobs {
			if !x.finished || x.control != control {
				continue
			}
			starts := ordinary
			if control {
				starts = controls
			}
			v, ok := starts.Load(x.object)
			if !ok {
				t.Fatal("missing admission timestamp", x.object)
			}
			previous := v.(time.Time)
			for i, at := range x.at {
				if at.IsZero() || at.Before(previous) {
					t.Fatal("missing or out-of-order stage", control, i)
				}
				samples[i] = append(samples[i], at.Sub(previous))
				previous = at
			}
			samples[4] = append(samples[4], x.at[3].Sub(v.(time.Time)))
		}
		if control && len(samples[4]) < 100 {
			t.Fatal("control p95 requires at least 100 deliveries", len(samples[4]))
		}
		t.Logf("fix2_stages control=%t n=%d request_reservation_p95_ms=%.3f reservation_dispatch_p95_ms=%.3f dispatch_slot_p95_ms=%.3f slot_http_p95_ms=%.3f total_p95_ms=%.3f", control, len(samples[4]), review9Percentile(samples[0], 95), review9Percentile(samples[1], 95), review9Percentile(samples[2], 95), review9Percentile(samples[3], 95), review9Percentile(samples[4], 95))
	}
}
