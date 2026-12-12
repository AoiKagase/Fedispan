package store

import (
	"encoding/json"
	"testing"
)

// The invitation authorizes an instance actor, never an arbitrary local user.
// Both supported Follow targets must survive rollback and replay unchanged.
func TestReview12ApprovalRollback(t *testing.T) {
	for name, target := range map[string]string{"actor": "https://relay.example/actor", "public": "https://www.w3.org/ns/activitystreams#Public"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s := lifecycleStore(t)
			m := Member{Actor: "https://new.example/actor", Host: "new.example", Inbox: "https://new.example/inbox", FollowID: "https://new.example/follow", Target: target}
			if err := s.Subscribe(ctx, m, false); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`CREATE TRIGGER fail_accept BEFORE INSERT ON deliveries WHEN NEW.recipient='https://new.example/actor' BEGIN SELECT RAISE(ABORT,'simulated failure'); END`); err != nil {
				t.Fatal(err)
			}
			if err := s.Approve(ctx, m.Actor); err == nil {
				t.Fatal("approval unexpectedly succeeded")
			}
			var state string
			var messages, deliveries int
			if err := s.db.QueryRow(`SELECT state,(SELECT count(*) FROM messages WHERE id=?),(SELECT count(*) FROM deliveries WHERE recipient=?) FROM members WHERE actor=?`, s.base+"/activities/"+Hash("accept", m.FollowID), m.Actor, m.Actor).Scan(&state, &messages, &deliveries); err != nil || state != "pending" || messages != 0 || deliveries != 0 {
				t.Fatal("partial commit", err, state, messages, deliveries)
			}
			if _, err := s.db.Exec("DROP TRIGGER fail_accept"); err != nil {
				t.Fatal(err)
			}
			errs := make(chan error, 4)
			for i := 0; i < cap(errs); i++ {
				go func() { errs <- s.Approve(ctx, m.Actor) }()
			}
			for i := 0; i < cap(errs); i++ {
				if err := <-errs; err != nil {
					t.Error(err)
				}
			}
			jobs, err := s.Batch(ctx, "pending", now(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal(err, len(jobs))
			}
			d, err := s.Delivery(ctx, jobs[0])
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Type, Actor string
				Object      struct{ ID, Actor, Object, Type string }
			}
			if err = json.Unmarshal(d.Body, &doc); err != nil || doc.Type != "Accept" || doc.Actor != s.base+"/actor" || doc.Object.ID != m.FollowID || doc.Object.Actor != m.Actor || doc.Object.Object != target || doc.Object.Type != "Follow" {
				t.Fatal("Accept mismatch", err)
			}
			if err = s.Finish(ctx, jobs[0], "dead", "fixture"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < cap(errs); i++ {
				go func() { errs <- s.RetryGeneration(ctx, jobs[0].DeliveryID, jobs[0].Generation) }()
			}
			successes := 0
			for i := 0; i < cap(errs); i++ {
				if <-errs == nil {
					successes++
				}
			}
			if successes != 1 {
				t.Fatalf("Retry succeeded %d times", successes)
			}
		})
	}
}

func TestReview12ConcurrentAdmission(t *testing.T) {
	s := lifecycleStore(t)
	ctx := t.Context()
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		go func() { errs <- s.Ingest(ctx, incoming("repeated", "Create")) }()
	}
	for i := 0; i < cap(errs); i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
}

func TestReview12ChangedInbox(t *testing.T) {
	s := lifecycleStore(t)
	ctx := t.Context()
	if err := s.Ingest(ctx, incoming("before", "Create")); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE members SET inbox=inbox||'/changed' WHERE actor=?", d.Recipient); err != nil {
		t.Fatal(err)
	}
	if ok, e := s.Eligible(ctx, d); e != nil || ok {
		t.Fatal("inbox drift", e)
	}
	if ok, e := s.BeginAttempt(ctx, jobs[0]); e != nil || ok {
		t.Fatal("stale attempt", e)
	}
}

func TestReview12WithdrawalOrder(t *testing.T) {
	for _, approveFirst := range []bool{false, true} {
		s := lifecycleStore(t)
		ctx := t.Context()
		m := Member{Actor: "https://new.example/actor", Host: "new.example", Inbox: "https://new.example/inbox", FollowID: "https://new.example/follow", Target: s.base + "/actor"}
		if err := s.Subscribe(ctx, m, false); err != nil {
			t.Fatal(err)
		}
		if approveFirst {
			if err := s.Approve(ctx, m.Actor); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Undo(ctx, "https://new.example/undo", m.Actor, m.FollowID, m.Target); err != nil {
			t.Fatal(err)
		}
		if !approveFirst {
			_ = s.Approve(ctx, m.Actor)
		}
		if ok, err := s.ApprovedHost(ctx, m.Host); err != nil || ok {
			t.Fatal("withdrawal lost", err)
		}
		if jobs, err := s.Batch(ctx, "pending", now(), 10); err != nil || len(jobs) != 0 {
			t.Fatal("stale delivery", err, len(jobs))
		}
	}
}
