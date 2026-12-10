package store

import (
	"context"
	"testing"
)

func TestActorDeleteConsecutiveActorsKeepIndependentObjects(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	first := incoming("first-create", "Create")
	second := incoming("second-create", "Create")
	second.Actor, second.Author = "https://source.example/second", "https://source.example/second"
	second.Object = "https://source.example/second-note"
	for _, c := range []IncomingActivity{first, second} {
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	for n, c := range []IncomingActivity{first, second} {
		d := incoming("delete-first", "Delete")
		d.ID = c.ID + "#delete-actor"
		d.Actor, d.Author, d.Object = c.Actor, c.Author, c.Actor
		if err := s.Ingest(ctx, d); err != nil {
			t.Fatal("consecutive actor deletion failed", n, err)
		}
		if _, err := s.Announcement(ctx, s.base+"/activities/"+Hash("reference", c.ID)); err == nil {
			t.Fatal("deleted author's reference remained public", n)
		}
		if n == 0 {
			if _, err := s.Announcement(ctx, s.base+"/activities/"+Hash("reference", second.ID)); err != nil {
				t.Fatal("first deletion withdrew the second author", err)
			}
		}
	}
}

func TestActorDeleteRollbackCanRetrySameActivity(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_actor_cancel BEFORE UPDATE OF state ON deliveries
 WHEN NEW.state='cancelled' BEGIN SELECT RAISE(ABORT,'fixture cancellation failure'); END`); err != nil {
		t.Fatal(err)
	}
	d := incoming("delete-actor", "Delete")
	d.Object = d.Actor
	if err := s.Ingest(ctx, d); err == nil {
		t.Fatal("injected cancellation failure was ignored")
	}
	var markers, receipts int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_deletions WHERE actor=?", c.Actor).Scan(&markers); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM receipts WHERE id=?", d.ID).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if markers != 0 || receipts != 0 {
		t.Fatal("failed deletion partially committed", markers, receipts)
	}
	if _, err := s.Announcement(ctx, s.base+"/activities/"+Hash("reference", c.ID)); err != nil {
		t.Fatal("failed deletion changed the public reference", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_actor_cancel"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal("rolled-back deletion could not retry the same ID", err)
	}
	if _, err := s.Announcement(ctx, s.base+"/activities/"+Hash("reference", c.ID)); err == nil {
		t.Fatal("retried deletion did not withdraw the object")
	}
}
