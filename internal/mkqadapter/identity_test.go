package mkqadapter

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"github.com/elythia-network/mkq"
	"testing"
)

func TestWorkerRejectsStoredIdentityMismatch(t *testing.T) {
	expected := jobqueue.Job{DeliveryID: "delivery", Generation: 2}
	for _, j := range []*mkq.Job[jobqueue.Job]{nil, {ID: expected.ID(), Data: jobqueue.Job{DeliveryID: "other", Generation: 2}}, {ID: "delivery-1", Data: expected}, {ID: "-0", Data: jobqueue.Job{}}, {ID: "delivery--1", Data: jobqueue.Job{DeliveryID: "delivery", Generation: -1}}} {
		called := false
		_, err := runJob(context.Background(), j, func(context.Context, jobqueue.Job) jobqueue.Outcome { called = true; return jobqueue.Outcome{} })
		if err == nil || called {
			t.Fatal("mismatched job reached delivery handler")
		}
	}
}
