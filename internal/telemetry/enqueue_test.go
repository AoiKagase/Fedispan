package telemetry

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEnqueueMetricsSizeBoundariesAndOutcomes(t *testing.T) {
	for _, tc := range []struct {
		size, failed           int
		label                  string
		confirmed, unconfirmed string
	}{
		{0, 0, "0", "0", "0"},
		{1, 0, "1", "1", "0"},
		{2, 1, "2_64", "1", "1"},
		{64, 2, "2_64", "62", "2"},
		{65, 0, "65_256", "65", "0"},
		{256, 256, "65_256", "0", "256"},
		{257, 2, "257_1000", "255", "2"},
		{1000, 1, "257_1000", "999", "1"},
		{1001, 4, "over_1000", "997", "4"},
	} {
		t.Run(fmt.Sprint(tc.size), func(t *testing.T) {
			var m EnqueueMetrics
			m.Observe(tc.size, tc.failed, 25*time.Millisecond)
			var out bytes.Buffer
			m.Write(&out)
			for _, want := range []string{
				`fedispan_enqueue_batch_size_seconds_count{size="` + tc.label + `"} 1`,
				`fedispan_enqueue_batch_size_seconds_bucket{size="` + tc.label + `",le="0.02"} 0`,
				`fedispan_enqueue_batch_size_seconds_bucket{size="` + tc.label + `",le="0.1"} 1`,
				`fedispan_enqueue_batch_size_seconds_sum{size="` + tc.label + `"} 0.025`,
				`fedispan_enqueue_items_total{size="` + tc.label + `",result="confirmed"} ` + tc.confirmed,
				`fedispan_enqueue_items_total{size="` + tc.label + `",result="unconfirmed"} ` + tc.unconfirmed,
			} {
				if !strings.Contains(out.String(), want+"\n") {
					t.Errorf("missing sample %s", want)
				}
			}
		})
	}
}

func TestEnqueueMetricsConcurrentObservation(t *testing.T) {
	var m EnqueueMetrics
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				m.Observe(64, 1, time.Millisecond)
			}
		})
	}
	wg.Wait()
	var out bytes.Buffer
	m.Write(&out)
	for _, want := range []string{
		`fedispan_enqueue_batch_size_seconds_count{size="2_64"} 800`,
		`fedispan_enqueue_items_total{size="2_64",result="confirmed"} 50400`,
		`fedispan_enqueue_items_total{size="2_64",result="unconfirmed"} 800`,
	} {
		if !strings.Contains(out.String(), want+"\n") {
			t.Errorf("lost concurrent observation: %s", want)
		}
	}
}
