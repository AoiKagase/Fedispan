package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

func TestMutualEnqueueGatesAndLifetime(t *testing.T) {
	ctx := context.Background()
	s := lifecycleStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m := Member{Actor: "https://peer.example/user", Host: "peer.example", Target: s.base + "/actor", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/f"}
	check(s.SubscribeMutual(ctx, m, "mutual_account"))
	// Model a fresh sample with two free slots, then exactly three.
	fill := func(free int) {
		s.capacityMu.Lock()
		defer s.capacityMu.Unlock()
		s.ordinaryCapacity, s.capacityActual = MaxOutstanding-free, MaxOutstanding-free
		s.capacityChecked = time.Now()
	}
	fill(2)
	if err := s.MutualAction(ctx, "approve", m, "mutual_account", ""); !errors.Is(err, ErrCapacity) {
		t.Fatal("partial approval", err)
	}
	fill(3)
	check(s.MutualAction(ctx, "approve", m, "mutual_account", ""))
	if s.ordinaryCapacity != MaxOutstanding {
		t.Fatal("wrong reservation count")
	}
	var accept, follow, undo jobqueue.Job
	check(s.db.QueryRow(`SELECT accept_delivery_id,follow_delivery_id,undo_delivery_id
 FROM reverse_follows JOIN members USING(follow_id) WHERE actor=?`, m.Actor).Scan(&accept.DeliveryID, &follow.DeliveryID, &undo.DeliveryID))
	pending := func(want ...jobqueue.Job) {
		t.Helper()
		jobs, err := s.Batch(ctx, "pending", now(), 8)
		check(err)
		if len(jobs) != len(want) || len(want) > 0 && jobs[0] != want[0] {
			t.Fatalf("pending %v, want %v", jobs, want)
		}
	}
	reserve := func(j jobqueue.Job, want bool) {
		t.Helper()
		_, ok, err := s.ReserveEnqueue(ctx, j)
		check(err)
		if ok != want {
			t.Fatalf("reserve %v, want %v", ok, want)
		}
	}
	pending(accept)
	// Simulate stale recovery rows. Neither control may bypass the phase gate.
	_, err := s.db.Exec("UPDATE deliveries SET state='queued' WHERE id IN (?,?)", follow.DeliveryID, undo.DeliveryID)
	check(err)
	recovered, err := s.Batch(ctx, "queued", now(), 8)
	check(err)
	if len(recovered) != 0 {
		t.Fatal("sleeping control in recovery", recovered)
	}
	_, err = s.db.Exec("UPDATE deliveries SET state='pending' WHERE id IN (?,?)", follow.DeliveryID, undo.DeliveryID)
	check(err)
	reserve(follow, false)
	s.EnableEnqueueWindows()
	reserve(undo, false)
	reserve(follow, false)
	_, err = s.db.Exec("UPDATE deliveries SET created=1 WHERE id=?", undo.DeliveryID)
	check(err)
	_, err = s.CleanupExpiredDeliveriesBatch(ctx, time.Now(), 100)
	check(err)
	check(s.Finish(ctx, accept, "sent", ""))
	pending(follow)
	reserve(follow, true)
	candidates, err := s.PrepareEnqueue(ctx, now(), 8)
	check(err)
	if len(candidates) != 1 || candidates[0].Job != follow || !candidates[0].control {
		t.Fatal(candidates)
	}
	ok, err := s.BeginAttempt(ctx, follow)
	check(err)
	if !ok {
		t.Fatal("follow not started")
	}
	_, err = s.db.Exec("UPDATE reverse_follows SET deadline=unixepoch() WHERE follow_id=?", m.FollowID)
	check(err)
	pending()
	reserve(follow, false)
	_, err = s.db.Exec("UPDATE reverse_follows SET deadline=unixepoch()+60 WHERE follow_id=?", m.FollowID)
	check(err)
	pending(follow)
	// Force bounded cancellation instead of the small synchronous path.
	_, err = s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<65)
 INSERT INTO messages(id,kind,body,created) SELECT 'history-'||v,'Accept',x'',1 FROM n`)
	check(err)
	check(s.Undo(ctx, "https://peer.example/u", m.Actor, m.FollowID, m.Target))
	drainMembershipTasks(t, s)
	pending()
	reserve(undo, false)
	other := follow
	other.Generation++
	s.holdAttempt(other)
	s.EndAttempt(follow)
	pending()
	s.EndAttempt(other)
	pending(undo)
	reserve(undo, true)
	var control bool
	check(s.db.QueryRow("SELECT control FROM enqueue_reservations WHERE delivery_id=?", undo.DeliveryID).Scan(&control))
	if !control {
		t.Fatal("undo missed control window")
	}
	_, err = s.CleanupExpiredDeliveriesBatch(ctx, time.Now(), 100)
	check(err)
	pending(undo)
	_, err = s.CleanupExpiredDeliveriesBatch(ctx, time.Now().Add(DeliveryLifetime+2*DeliveryExpiryGrace), 100)
	check(err)
	var state string
	check(s.db.QueryRow("SELECT state FROM deliveries WHERE id=?", undo.DeliveryID).Scan(&state))
	if state != "dead" {
		t.Fatal(state)
	}
}
