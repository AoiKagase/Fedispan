package mkqadapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"github.com/redis/go-redis/v9"
)

func TestRedisDecodeCorruptionIsQuarantined(t *testing.T) {
	addr := os.Getenv("FEDISPAN_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prefix := fmt.Sprintf("fedispan-r8-decode-%d", time.Now().UnixNano())
	a, err := Open(ctx, addr, "", prefix, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer r.Close()
	j := jobqueue.Job{DeliveryID: "fixture", Generation: 0}
	if out := a.EnqueueBatch(ctx, []jobqueue.Job{j}); out[0].Err != nil {
		t.Fatal(out[0].Err)
	}
	// Fault injection only: production never touches this internal HASH.
	for _, data := range []string{`{`, `{"generation":"broken"}`, `{}`, `{"delivery_id":"fixture"}`, `{"delivery_id":"other","generation":0}`, `{"delivery_id":"fixture","generation":1}`} {
		if err := r.HSet(ctx, prefix+":deliver:"+j.ID(), "data", data).Err(); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Inspect(ctx, j); !errors.Is(err, jobqueue.ErrStoredIdentity) {
			t.Fatal("saved corruption not quarantined", err)
		}
	}
	c, cancelled := context.WithCancel(ctx)
	cancelled()
	if _, err := a.Inspect(c, j); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel classified as corruption", err)
	}
	if _, err := a.Inspect(ctx, jobqueue.Job{DeliveryID: "absent"}); err != nil {
		t.Fatal("missing treated as failure", err)
	}
}
