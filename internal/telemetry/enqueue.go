package telemetry

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// Batch size classes are fixed, so arbitrary caller input cannot create new
// time series. These process-local counters describe producer acknowledgements,
// not SQLite commits, new unique jobs, or successful HTTP deliveries.
var enqueueSizeLabels = [...]string{"0", "1", "2_64", "65_256", "257_1000", "over_1000"}

type enqueueSizeMetrics struct {
	duration    Histogram
	confirmed   atomic.Uint64
	unconfirmed atomic.Uint64
}

type EnqueueMetrics struct {
	sizes [6]enqueueSizeMetrics
}

var EnqueueBatches EnqueueMetrics

func (m *EnqueueMetrics) Observe(size, unconfirmed int, elapsed time.Duration) {
	size = max(size, 0)
	unconfirmed = min(max(unconfirmed, 0), size)
	index := 0
	switch {
	case size == 0:
	case size == 1:
		index = 1
	case size <= 64:
		index = 2
	case size <= 256:
		index = 3
	case size <= 1000:
		index = 4
	default:
		index = 5
	}
	s := &m.sizes[index]
	s.duration.Observe(elapsed)
	s.confirmed.Add(uint64(size - unconfirmed))
	s.unconfirmed.Add(uint64(unconfirmed))
}

func (m *EnqueueMetrics) Write(w io.Writer) {
	fmt.Fprintln(w, "# TYPE fedispan_enqueue_batch_size_seconds histogram")
	fmt.Fprintln(w, "# TYPE fedispan_enqueue_items_total counter")
	for i, label := range enqueueSizeLabels {
		s := &m.sizes[i]
		s.duration.writeSamples(w, "fedispan_enqueue_batch_size_seconds", fmt.Sprintf("size=%q", label))
		fmt.Fprintf(w, "fedispan_enqueue_items_total{size=%q,result=\"confirmed\"} %d\n", label, s.confirmed.Load())
		fmt.Fprintf(w, "fedispan_enqueue_items_total{size=%q,result=\"unconfirmed\"} %d\n", label, s.unconfirmed.Load())
	}
}
