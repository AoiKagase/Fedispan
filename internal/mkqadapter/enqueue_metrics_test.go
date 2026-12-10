package mkqadapter

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/telemetry"
)

// A cancelled batch must count every unconfirmed item without touching Redis.
// Omitting the adapter's instrumentation makes these exported metrics absent.
func TestCancelledBatchRecordsSizeAndUnconfirmedItems(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	jobs := []jobqueue.Job{{DeliveryID: "private-activity-one"}, {DeliveryID: "private-activity-two", Generation: 2}, {DeliveryID: "private-activity-three"}}
	a := &Adapter{}
	var before bytes.Buffer
	telemetry.Write(&before)
	results := a.EnqueueBatch(ctx, jobs)
	if len(results) != len(jobs) {
		t.Fatal("result length mismatch")
	}
	for i, result := range results {
		if result.Job != jobs[i] || !errors.Is(result.Err, context.Canceled) {
			t.Fatalf("item %d lost its identity or cancellation: %+v", i, result)
		}
	}
	var out bytes.Buffer
	telemetry.Write(&out)
	for _, sample := range []struct {
		key   string
		delta uint64
	}{
		{`fedispan_enqueue_batch_size_seconds_count{size="2_64"}`, 1},
		{`fedispan_enqueue_items_total{size="2_64",result="unconfirmed"}`, 3},
		{`fedispan_enqueue_items_total{size="2_64",result="confirmed"}`, 0},
	} {
		if got := enqueueMetricValue(t, out.String(), sample.key) - enqueueMetricValue(t, before.String(), sample.key); got != sample.delta {
			t.Errorf("%s increased by %d, want %d", sample.key, got, sample.delta)
		}
	}
	if strings.Contains(out.String(), "private-activity") {
		t.Fatal("delivery identity leaked into metrics")
	}
}

func enqueueMetricValue(t *testing.T, output, key string) uint64 {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(line, key+" "); ok {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("missing metric %s", key)
	return 0
}
