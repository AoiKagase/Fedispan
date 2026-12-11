package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReview9DeleteAddsCapacityWithoutRefusal(t *testing.T) {
	for _, atLimit := range []bool{false, true} {
		t.Run(map[bool]string{false: "near_limit", true: "at_limit"}[atLimit], func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			c := incoming("capacity-create", "Create")
			if err := s.Ingest(ctx, c); err != nil {
				t.Fatal(err)
			}
			before := MaxOutstanding - 1
			if atLimit {
				before++
			}
			s.ordinaryCapacity = before
			d := incoming("capacity-delete", "Delete")
			d.Mode, d.Signature, d.Body = "original", "fixture-signature", []byte(`{"type":"Delete"}`)
			if err := s.Ingest(ctx, d); err != nil {
				t.Fatal("Delete must bypass admission refusal", err)
			}
			var added int
			if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&added); err != nil || added != 1 {
				t.Fatal("Delete delivery missing", added, err)
			}
			if s.ordinaryCapacity != before+added {
				t.Fatalf("Delete not estimated: got %d want %d", s.ordinaryCapacity, before+added)
			}
			if _, err := s.db.Exec("UPDATE deliveries SET state='dead' WHERE message_id=?", d.ID); err != nil {
				t.Fatal(err)
			}
			s.ordinaryCapacity = MaxOutstanding
			var delivery string
			if err := s.db.QueryRow("SELECT id FROM deliveries WHERE message_id=?", d.ID).Scan(&delivery); err != nil {
				t.Fatal(err)
			}
			if err := s.Retry(ctx, delivery); err != nil {
				t.Fatal("Delete Retry must bypass admission refusal", err)
			}
			if s.ordinaryCapacity != MaxOutstanding+1 {
				t.Fatal("Delete Retry not estimated", s.ordinaryCapacity)
			}
			next := incoming("capacity-next", "Create")
			next.Object += "-next"
			// Refusal is now confirmed against real capacity, not only an
			// injected stale estimate. Keep this fixture genuinely full.
			if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('capacity-padding','Announce',x'',0);
WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100000)
INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
SELECT 'capacity-padding-'||x,'capacity-padding','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',0,0 FROM n;`); err != nil {
				t.Fatal(err)
			}
			s.capacityChecked = time.Time{}
			if err := s.Ingest(ctx, next); !errors.Is(err, ErrCapacity) {
				t.Fatal("normal admission ignored newly added Delete", err)
			}
		})
	}
}

func TestReview9ActorNotificationAddsCapacityWithoutRefusal(t *testing.T) {
	s, c := stagedActorFixture(t)
	ctx := context.Background()
	d := stagedDelete(t, s, c)
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	s.ordinaryCapacity = MaxOutstanding
	drainActorDeletions(t, s)
	var added int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&added); err != nil || added != 1 {
		t.Fatal("Actor notification refused at capacity", added, err)
	}
	if s.ordinaryCapacity < MaxOutstanding+added {
		t.Fatalf("Actor notification not estimated: %d", s.ordinaryCapacity)
	}
}
