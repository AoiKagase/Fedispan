package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestReview9FixCapacityRecoversAfterRecountFailure(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for n := 0; n < 3; n++ {
		c, cancel := context.WithCancel(ctx)
		cancel()
		if err := s.RecountCapacity(c); err == nil {
			t.Fatal("recount unexpectedly succeeded")
		}
	}
	s.capacityMu.Lock()
	s.ordinaryCapacity = MaxOutstanding
	s.capacityChecked = time.Time{}
	s.capacityMu.Unlock()
	if err := s.Ingest(ctx, incoming("capacity-recovered", "Create")); err != nil {
		t.Fatal("empty capacity refused after failed recount", err)
	}
}
func TestReview9FixCapacityFullAndFailedCountReject(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	fillOutstandingLimit(t, s)
	s.ordinaryCapacity = MaxOutstanding
	s.capacityChecked = time.Time{}
	err := s.tx(ctx, func(tx *sql.Tx) error { return s.capacity(ctx, tx, 1) })
	if !errors.Is(err, ErrCapacity) {
		t.Fatal("full capacity admitted", err)
	}
	if _, err := s.db.Exec("DELETE FROM deliveries WHERE id='capacity-full-1'"); err != nil {
		t.Fatal(err)
	}
	// Reuse a fresh full result rather than performing another whole-ledger count.
	err = s.tx(ctx, func(tx *sql.Tx) error { return s.capacity(ctx, tx, 1) })
	if !errors.Is(err, ErrCapacity) {
		t.Fatal("full sample not reused", err)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := s.tx(ctx, func(tx *sql.Tx) error { return s.capacity(ctx, tx, 1) }); err != nil {
		t.Fatal("capacity did not recover after sample TTL", err)
	}
	s.ordinaryCapacity = MaxOutstanding
	c, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.tx(ctx, func(tx *sql.Tx) error { return s.capacity(c, tx, 1) }); err == nil {
		t.Fatal("count failure admitted request")
	}
}

func fillOutstandingLimit(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('capacity-full','Announce',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<?)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'capacity-full-'||x,'capacity-full','https://destination.example/actor','old-follow','https://destination.example/inbox',0,0 FROM n;`, MaxOutstanding); err != nil {
		t.Fatal(err)
	}
}
