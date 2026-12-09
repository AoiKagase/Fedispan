package jobqueue

import (
	"context"
	"errors"
	"testing"
)

func TestSequentialPartial(t *testing.T) {
	jobs := []Job{{"a", 0}, {"b", 0}, {"c", 0}}
	calls := 0
	r := Sequential(context.Background(), jobs, func(_ context.Context, j Job) error {
		calls++
		if j.DeliveryID == "b" {
			return errors.New("connection lost")
		}
		return nil
	})
	if calls != 2 || len(r) != 3 || r[0].Err != nil || r[1].Err == nil || r[2].Err == nil || r[2].Job != jobs[2] {
		t.Fatalf("%+v calls=%d", r, calls)
	}
}
func TestStableID(t *testing.T) {
	if (Job{"abc", 1}).ID() != (Job{"abc", 1}).ID() || (Job{"abc", 1}).ID() == (Job{"abc", 2}).ID() {
		t.Fatal("unstable IDs")
	}
}
func TestCancelledBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Sequential(ctx, []Job{{"a", 0}}, func(context.Context, Job) error { t.Fatal("unexpected add"); return nil })
	if !errors.Is(r[0].Err, context.Canceled) {
		t.Fatal(r)
	}
}
