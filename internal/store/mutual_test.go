package store

import (
	"context"
	"example.com/fedispan/internal/jobqueue"
	"testing"
)

func TestMutualLifecycle(t *testing.T) {
	ctx := context.Background()
	s := lifecycleStore(t)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	m := Member{Actor: "https://peer.example/user", Host: "peer.example", Target: s.base + "/actor", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/f"}
	const mode = "mutual_account"
	check(s.SubscribeMutual(ctx, m, mode))
	if s.Approve(ctx, m.Actor) == nil {
		t.Fatal("unbound approval")
	}
	check(s.MutualAction(ctx, "approve", m, mode, ""))
	var r, a, f, u string
	check(s.db.QueryRow("SELECT id,accept_delivery_id,follow_delivery_id,undo_delivery_id FROM reverse_follows JOIN members USING(follow_id) WHERE actor=?", m.Actor).Scan(&r, &a, &f, &u))
	ready := func(want bool) {
		t.Helper()
		var ok bool
		check(s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM members r WHERE r.actor=? AND "+readyRecipientSQL+")", m.Actor).Scan(&ok))
		if ok != want {
			t.Fatal("readiness", ok)
		}
	}
	begin := func(id string, want bool) {
		t.Helper()
		j := jobqueue.Job{DeliveryID: id}
		ok, e := s.BeginAttempt(ctx, j)
		check(e)
		if ok != want {
			t.Fatal("attempt", ok)
		}
		if ok {
			s.EndAttempt(j)
		}
	}
	ready(false)
	if s.ValidateMutual(ctx, nil) == nil {
		t.Fatal("missing contract accepted")
	}
	check(s.ValidateMutual(ctx, map[string]PeerSetting{m.Host: {m.Actor, mode, m.Target}}))
	if s.Publish(ctx, "https://peer.example/a1", "https://peer.example/other", m.Host, "https://peer.example/n1") == nil {
		t.Fatal("host authority leaked")
	}
	check(s.Publish(ctx, "https://peer.example/a2", m.Actor, m.Host, "https://peer.example/n2"))
	post := func(key string) {
		t.Helper()
		check(s.Publish(ctx, "https://source.example/create/"+key, "https://source.example/person", "source.example", "https://source.example/n/"+key))
	}
	post("before")
	for _, a := range []string{m.Actor, "https://peer.example/other"} {
		if err := s.Ingest(ctx, IncomingActivity{ID: a + "/delete", Kind: "Delete", Actor: a, Host: m.Host, Object: a + "/unknown", Mode: "reference"}); err != ErrForbidden {
			t.Fatal("unknown account deletion", err)
		}
	}
	if s.RespondMutual(ctx, "https://peer.example/a", m.Actor, m.Inbox, "Accept", r) == nil {
		t.Fatal("early accept")
	}
	begin(f, false)
	begin(u, false)
	check(s.Finish(ctx, jobqueue.Job{DeliveryID: a}, "sent", ""))
	ready(false)
	begin(f, true)
	check(s.RespondMutual(ctx, "https://peer.example/a", m.Actor, m.Inbox, "Accept", r))
	ready(true)
	post("after")
	var count int
	check(s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE recipient=? AND m.kind='Announce'", m.Actor).Scan(&count))
	if count != 1 {
		t.Fatal("wrong post count", count)
	}
	check(s.RespondMutual(ctx, "https://peer.example/a", m.Actor, m.Inbox, "Accept", r))
	if s.RespondMutual(ctx, "https://peer.example/a", m.Actor, m.Inbox, "Accept", r+"other") != ErrConflict {
		t.Fatal("response id collision")
	}
	check(s.Undo(ctx, "https://peer.example/u", m.Actor, m.FollowID, m.Target))
	ready(false)
	begin(u, true)
	check(s.Finish(ctx, jobqueue.Job{DeliveryID: u}, "sent", ""))
	m.FollowID += "2"
	check(s.SubscribeMutual(ctx, m, mode))
	check(s.RespondMutual(ctx, "https://peer.example/a", m.Actor, m.Inbox, "Accept", r))
	ready(false)
}

func TestMutualDeadlinesAndRetries(t *testing.T) {
	for _, scenario := range []string{"unattempted", "timeout", "reject", "exclude", "gone", "suspend", "abandon", "delete"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s := lifecycleStore(t)
			check := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			mode := "mutual_server"
			if scenario == "delete" {
				mode = "mutual_account"
			}
			m := Member{Actor: "https://partner.example/actor", Host: "partner.example", Inbox: "https://partner.example/inbox", FollowID: "https://partner.example/f", Target: s.base + "/actor"}
			check(s.SubscribeMutual(ctx, m, mode))
			check(s.MutualAction(ctx, "approve", m, mode, ""))
			var r, a, f, u string
			check(s.db.QueryRow("SELECT id,accept_delivery_id,follow_delivery_id,undo_delivery_id FROM reverse_follows JOIN members USING(follow_id) WHERE actor=?", m.Actor).Scan(&r, &a, &f, &u))
			check(s.Finish(ctx, jobqueue.Job{DeliveryID: a}, "sent", ""))
			j := jobqueue.Job{DeliveryID: f}
			want := "closed"
			if scenario == "unattempted" {
				check(s.Finish(ctx, j, "dead", "test"))
				_, e := s.db.Exec("UPDATE messages SET created=1 WHERE id=?", r)
				check(e)
				if s.RetryMutual(ctx, f, 0, m.FollowID, r) == nil {
					t.Fatal("revived")
				}
				check(s.expireMutual(ctx, now()))
			} else {
				ok, e := s.BeginAttempt(ctx, j)
				check(e)
				if !ok {
					t.Fatal("not eligible")
				}
				s.EndAttempt(j)
				check(s.Finish(ctx, j, "dead", "test"))
				if s.RetryGeneration(ctx, f, 0) == nil || s.RetryMutual(ctx, f, 0, m.FollowID, r+"x") == nil {
					t.Fatal("unbound retry")
				}
				check(s.RetryMutual(ctx, f, 0, m.FollowID, r))
				check(s.Finish(ctx, j, "sent", ""))
				j.Generation++
				switch scenario {
				case "timeout":
					_, e := s.db.Exec("UPDATE reverse_follows SET deadline=unixepoch() WHERE id=?", r)
					check(e)
					check(s.RespondMutual(ctx, "https://partner.example/late", m.Actor, m.Inbox, "Accept", r))
					want = "closing"
				case "reject":
					check(s.RespondMutual(ctx, "https://partner.example/reject", m.Actor, m.Inbox, "Reject", r))
					check(s.RespondMutual(ctx, "https://partner.example/late", m.Actor, m.Inbox, "Accept", r))
				case "delete":
					check(s.MutualAction(ctx, "end", m, mode, r))
					check(s.Ingest(ctx, IncomingActivity{ID: m.Actor + "/delete", Kind: "Delete", Actor: m.Actor, Host: m.Host, Object: m.Actor, Mode: "reference"}))
					var state string
					check(s.db.QueryRow("SELECT state FROM deliveries WHERE id=?", u).Scan(&state))
					if state != "cancelled" {
						t.Fatal("actor deletion left reverse Undo pending")
					}
				case "abandon":
					check(s.MutualAction(ctx, "end", m, mode, r))
					check(s.Finish(ctx, jobqueue.Job{DeliveryID: u}, "dead", "test"))
					check(s.RetryMutual(ctx, u, 0, m.FollowID, r))
					check(s.Finish(ctx, jobqueue.Job{DeliveryID: u, Generation: 1}, "dead", "test"))
					if s.MutualAction(ctx, "abandon", m, mode, r, 0) == nil || s.MutualAction(ctx, "abandon", m, mode, r) == nil {
						t.Fatal("stale abandon")
					}
					check(s.MutualAction(ctx, "abandon", m, mode, r, 1))
				case "gone":
					d, e := s.Delivery(ctx, j)
					check(e)
					ok, e := s.HandleInboxGone(ctx, d)
					check(e)
					if !ok {
						t.Fatal("410 ignored")
					}
				case "suspend", "exclude":
					check(s.MutualAction(ctx, "end", m, mode, r))
					if scenario == "suspend" {
						check(s.Suspend(ctx, m.Actor))
					} else {
						allowed := map[string]bool{"source.example": true, "destination.example": true}
						tx, e := s.db.Begin()
						check(e)
						report, e := invitationReport(ctx, tx, allowed)
						check(e)
						check(tx.Rollback())
						check(s.ExcludeUninvited(ctx, allowed, report, []string{m.Host}))
					}
				}
			}
			states, e := s.MutualStates(ctx)
			check(e)
			if states[m.Actor].Phase != want {
				t.Fatal(states[m.Actor].Phase)
			}
		})
	}
}

func TestMutualConcurrentFollow(t *testing.T) {
	ctx := context.Background()
	s := lifecycleStore(t)
	m := Member{Actor: "https://peer.example/actor", Host: "peer.example", Target: s.base + "/actor", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/follow"}
	const mode = "mutual_server"
	done := make(chan error, 32)
	for range 32 {
		go func() {
			e := s.SubscribeMutual(ctx, m, mode)
			if e == nil {
				e = s.MutualAction(ctx, "approve", m, mode, "")
			}
			done <- e
		}()
	}
	for range 32 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if e := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=?", m.Actor).Scan(&n); e != nil || n != 3 {
		t.Fatal(n, e)
	}
}
