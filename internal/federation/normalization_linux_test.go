package federation

import (
	"syscall"
	"testing"
	"time"
)

func TestReview13Normalization(t *testing.T) {
	cpu := func() time.Duration {
		var r syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
			t.Fatal(err)
		}
		return time.Duration(r.Utime.Nano() + r.Stime.Nano())
	}
	for _, nodes := range []int{4, 5} {
		objects := []any{}
		for i := 1; i < nodes; i++ {
			objects = append(objects, map[string]any{"type": "Note", "content": "sample"})
		}
		doc := map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "type": "Create", "object": objects}
		start, used := time.Now(), cpu()
		for range 50 {
			_, err := originalRDF(t.Context(), doc)
			if (err == nil) != (nodes == 4) {
				t.Fatal(nodes, err)
			}
		}
		t.Logf("normalization nodes=%d runs=50 cpu=%s elapsed=%s", nodes, cpu()-used, time.Since(start))
	}
}
