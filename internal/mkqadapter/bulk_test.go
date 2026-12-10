package mkqadapter

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"example.com/fedispan/internal/jobqueue"
	"github.com/elythia-network/mkq"
)

// Real mkq result types are mapped at the Redis boundary. In particular,
// errors.Is on a mixed BulkAddError must never make the whole batch succeed.
func TestBulkMapsIndividualResults(t *testing.T) {
	lost := errors.New("reply lost")
	for _, tc := range []struct {
		name    string
		err     error
		missing int
		want    []bool
	}{
		{"success", nil, -1, []bool{true, true, true}},
		{"mixed-duplicate-and-failure", &mkq.BulkAddError{Errs: []error{mkq.ErrDuplicateJob, lost, nil}}, 1, []bool{true, false, true}},
		{"only-duplicates", &mkq.BulkAddError{Errs: []error{mkq.ErrDuplicateJob, nil, mkq.ErrDuplicateJob}}, -1, []bool{true, true, true}},
		{"transport-unknown-despite-jobs", lost, -1, []bool{false, false, false}},
		{"missing-job", nil, 1, []bool{true, false, true}},
		{"duplicate-without-job", &mkq.BulkAddError{Errs: []error{nil, mkq.ErrDuplicateJob, nil}}, 1, []bool{true, false, true}},
		{"short-errors", &mkq.BulkAddError{Errs: []error{nil}}, -1, []bool{false, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs := []jobqueue.Job{{DeliveryID: "a", Generation: 2}, {DeliveryID: "b", Generation: 3}, {DeliveryID: "c", Generation: 4}}
			a := &Adapter{}
			results := a.enqueueBulk(context.Background(), jobs, func(_ context.Context, entries []mkq.BulkJob[jobqueue.Job]) ([]*mkq.Job[jobqueue.Job], error) {
				returned := make([]*mkq.Job[jobqueue.Job], len(entries))
				for i, entry := range entries {
					if entry.Payload != jobs[i] {
						t.Fatal("payload changed")
					}
					returned[i] = &mkq.Job[jobqueue.Job]{ID: entry.Payload.ID(), Data: entry.Payload}
				}
				if tc.missing >= 0 {
					returned[tc.missing] = nil
				}
				return returned, tc.err
			})
			if len(results) != 3 {
				t.Fatal("result length", len(results))
			}
			for i, r := range results {
				if r.Job != jobs[i] || (r.Err == nil) != tc.want[i] {
					t.Errorf("item %d: %+v, want confirmed=%v", i, r, tc.want[i])
				}
			}
			if tc.name == "mixed-duplicate-and-failure" && !errors.Is(results[1].Err, lost) {
				t.Fatal("per-item cause lost")
			}
		})
	}
}

func TestBulkRejectsMissingExtraOrMismatchedResults(t *testing.T) {
	for _, shape := range []string{"short", "long", "wrong-id", "wrong-payload", "reordered"} {
		t.Run(shape, func(t *testing.T) {
			jobs := []jobqueue.Job{{DeliveryID: "a", Generation: 2}, {DeliveryID: "b", Generation: 3}}
			a := &Adapter{}
			r := a.enqueueBulk(context.Background(), jobs, func(context.Context, []mkq.BulkJob[jobqueue.Job]) ([]*mkq.Job[jobqueue.Job], error) {
				out := []*mkq.Job[jobqueue.Job]{{ID: "a-2", Data: jobs[0]}, {ID: "b-3", Data: jobs[1]}}
				switch shape {
				case "short":
					out = out[:1]
				case "long":
					out = append(out, out[0])
				case "wrong-id":
					out[0].ID = "a-1"
				case "wrong-payload":
					out[0].Data.Generation = 1
				case "reordered":
					out[0], out[1] = out[1], out[0]
				}
				return out, nil
			})
			if len(r) != 2 || r[0].Err == nil {
				t.Fatalf("malformed result confirmed: %+v", r)
			}
			if (shape == "short" || shape == "long" || shape == "reordered") && r[1].Err == nil {
				t.Fatal("unmatched item confirmed")
			}
		})
	}
}

func TestBulkSkipsEmptyAndCancelledInput(t *testing.T) {
	a := &Adapter{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	add := func(context.Context, []mkq.BulkJob[jobqueue.Job]) ([]*mkq.Job[jobqueue.Job], error) {
		t.Fatal("unexpected Redis call")
		return nil, nil
	}
	if r := a.enqueueBulk(ctx, nil, add); len(r) != 0 {
		t.Fatal(r)
	}
	jobs := []jobqueue.Job{{DeliveryID: "a"}, {DeliveryID: "b"}}
	for _, r := range a.enqueueBulk(ctx, jobs, add) {
		if !errors.Is(r.Err, context.Canceled) {
			t.Fatal(r)
		}
	}
}

func TestBulkSubmitsOneCallAndKeepsDuplicateInputPositions(t *testing.T) {
	jobs := make([]jobqueue.Job, 64)
	for i := range jobs {
		jobs[i] = jobqueue.Job{DeliveryID: fmt.Sprint(i), Generation: 2}
	}
	jobs[63] = jobs[0]
	calls := 0
	a := &Adapter{}
	r := a.enqueueBulk(context.Background(), jobs, func(_ context.Context, entries []mkq.BulkJob[jobqueue.Job]) ([]*mkq.Job[jobqueue.Job], error) {
		calls++
		if len(entries) != 64 {
			t.Fatal("batch split into individual calls")
		}
		out := make([]*mkq.Job[jobqueue.Job], len(entries))
		for i, e := range entries {
			out[i] = &mkq.Job[jobqueue.Job]{ID: e.Payload.ID(), Data: e.Payload}
		}
		return out, nil
	})
	if calls != 1 || len(r) != 64 {
		t.Fatal(calls, len(r))
	}
	for i, result := range r {
		if result.Job != jobs[i] || result.Err != nil {
			t.Fatal(i, result)
		}
	}
}
