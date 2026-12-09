package telemetry

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestHistogramCumulativeBuckets(t *testing.T) {
	var h Histogram
	h.Observe(time.Millisecond)
	h.Observe(25 * time.Millisecond)
	h.Observe(30 * time.Second)
	var out bytes.Buffer
	h.Write(&out, "test_seconds")
	for _, want := range []string{`test_seconds_bucket{le="0.005"} 1`, `test_seconds_bucket{le="0.1"} 2`, `test_seconds_bucket{le="+Inf"} 3`, `test_seconds_count 3`} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("incorrect histogram", out.String())
		}
	}
}
