package telemetry

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

var bounds = [...]time.Duration{5 * time.Millisecond, 20 * time.Millisecond, 100 * time.Millisecond, 500 * time.Millisecond, time.Second, 5 * time.Second, 20 * time.Second}

type Histogram struct {
	buckets     [8]atomic.Uint64
	nanoseconds atomic.Uint64
}

func (h *Histogram) Observe(d time.Duration) {
	d = max(d, 0)
	h.nanoseconds.Add(uint64(d))
	i := 0
	for i < len(bounds) && d > bounds[i] {
		i++
	}
	h.buckets[i].Add(1)
}
func (h *Histogram) Write(w io.Writer, name string) {
	fmt.Fprintf(w, "# TYPE %s histogram\n", name)
	h.writeSamples(w, name, "")
}

func (h *Histogram) writeSamples(w io.Writer, name, labels string) {
	bucketLabels, suffix := "", ""
	if labels != "" {
		bucketLabels, suffix = labels+",", "{"+labels+"}"
	}
	var count uint64
	for i := range h.buckets {
		count += h.buckets[i].Load()
		label := "+Inf"
		if i < len(bounds) {
			label = fmt.Sprintf("%g", bounds[i].Seconds())
		}
		fmt.Fprintf(w, "%s_bucket{%sle=%q} %d\n", name, bucketLabels, label, count)
	}
	fmt.Fprintf(w, "%s_count%s %d\n%s_sum%s %g\n", name, suffix, count, name, suffix, float64(h.nanoseconds.Load())/float64(time.Second))
}

var EnqueueDuration Histogram
var DeliveryDuration Histogram
var EnqueueErrors atomic.Uint64

func Write(w io.Writer) {
	fmt.Fprintf(w, "# TYPE fedispan_fetch_requests_total counter\nfedispan_fetch_requests_total %d\n", FetchRequests.Load())
	fmt.Fprintf(w, "# TYPE fedispan_fetch_limited_total counter\nfedispan_fetch_limited_total %d\n", FetchLimited.Load())
	fmt.Fprintf(w, "# TYPE fedispan_fetch_failures_total counter\nfedispan_fetch_failures_total %d\n", FetchFailures.Load())
	writeMaintenance(w)
	EnqueueDuration.Write(w, "fedispan_enqueue_batch_seconds")
	EnqueueBatches.Write(w)
	DeliveryDuration.Write(w, "fedispan_delivery_attempt_seconds")
	fmt.Fprintln(w, "# TYPE fedispan_enqueue_item_errors_total counter")
	fmt.Fprintf(w, "fedispan_enqueue_item_errors_total %d\n", EnqueueErrors.Load())
	fmt.Fprintf(w, "fedispan_original_verification_total{result=\"verified\"} %d\n", OriginalVerified.Load())
	fmt.Fprintf(w, "fedispan_original_verification_total{result=\"invalid\"} %d\n", OriginalInvalid.Load())
	fmt.Fprintf(w, "fedispan_original_verification_total{result=\"unsupported\"} %d\n", OriginalUnsupported.Load())
	fmt.Fprintf(w, "fedispan_relay_loop_rejected_total %d\n", LifecycleLoop.Load())
	fmt.Fprintf(w, "fedispan_note_fetch_errors_total{result=\"temporary\"} %d\n", FetchTemporary.Load())
	fmt.Fprintf(w, "fedispan_note_fetch_errors_total{result=\"permanent\"} %d\n", FetchPermanent.Load())
	fmt.Fprintf(w, "fedispan_normalization_limit_rejected_total %d\n", NormalizationLimited.Load())
}
