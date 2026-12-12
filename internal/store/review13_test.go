package store

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestReview13SameVersion(t *testing.T) {
	ctx := t.Context()
	s := lifecycleStore(t)
	c := incoming("original", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	if err := s.Finish(ctx, jobs[0], "sent", ""); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.Version = c.Version.Add(time.Second)
	u.Fingerprint = "first"
	u.ID = "https://source.example/update"
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	for _, generation := range []string{"current", "rejoined"} {
		if generation == "rejoined" {
			const actor = "https://destination.example/actor"
			if err := s.Undo(ctx, "https://destination.example/undo", actor, "https://destination.example/follow", s.base+"/actor"); err != nil {
				t.Fatal(err)
			}
			if err := s.Subscribe(ctx, Member{Actor: actor, Host: "destination.example", Inbox: "https://destination.example/inbox", Target: s.base + "/actor", FollowID: "https://destination.example/rejoin"}, true); err != nil {
				t.Fatal(err)
			}
			if err := s.Approve(ctx, actor); err != nil {
				t.Fatal(err)
			}
		}
		altered := u
		altered.Fingerprint = "different"
		for _, suffix := range []string{"", "-" + generation} {
			altered.ID = u.ID + suffix
			if err := s.Ingest(ctx, altered); !errors.Is(err, ErrConflict) {
				t.Fatal(generation, suffix, err)
			}
		}
	}
}
func TestReview13ConcurrentGone(t *testing.T) {
	ctx := t.Context()
	s := lifecycleStore(t)
	const n = 12
	for i := range n {
		host := fmt.Sprintf("peer%d.example", i)
		base := "https://" + host
		if err := s.Subscribe(ctx, Member{Actor: base + "/actor", Host: host, Inbox: base + "/inbox", FollowID: base + "/follow", Target: s.base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", now(), n+1)
	if err != nil || len(jobs) != n {
		t.Fatal(len(jobs), err)
	}
	results := make(chan error, n)
	start := make(chan struct{})
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			changed, err := s.HandleInboxGone(ctx, d)
			if err == nil && !changed {
				err = errors.New("gone ignored")
			}
			results <- err
		}()
	}
	close(start)
	for range n {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	var left, approved, dead int
	if err := s.db.QueryRow("SELECT sum(state='left'),sum(state='approved'),(SELECT count(*) FROM deliveries WHERE state='dead') FROM members").Scan(&left, &approved, &dead); err != nil || left != n || approved != 2 || dead != n {
		t.Fatal(left, approved, dead, err)
	}
}

func TestReview13ExclusionOrder(t *testing.T) {
	for _, first := range []bool{true, false} {
		ctx := t.Context()
		s := lifecycleStore(t)
		const actor = "https://destination.example/actor"
		allowed := map[string]bool{"source.example": true}
		report := reviewTargets(t, s, allowed)
		exclude := func() error { return s.ExcludeUninvited(ctx, allowed, report, []string{"destination.example"}) }
		if first {
			if err := exclude(); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Suspend(ctx, actor); err != nil {
			t.Fatal(err)
		}
		if !first && exclude() == nil {
			t.Fatal("accepted stale exclusion")
		}
		if err := s.Unblock(ctx, actor); err != nil {
			t.Fatal(err)
		}
		if err := s.Approve(ctx, actor); err == nil {
			t.Fatal("stale approval")
		}
		if ok, err := s.ApprovedHost(ctx, "destination.example"); err != nil || ok {
			t.Fatal(ok, err)
		}
	}
}

func TestReview13ResumeMembership(t *testing.T) {
	s, _ := stagedGoneFixture(t)
	ctx := t.Context()
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Completed {
		t.Fatal("missing partial cancellation", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, s.path, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	drainMembershipTasks(t, reopened)
	after, err := reopened.MembershipEvents(ctx)
	if err != nil || len(after) != 1 || !after[0].Completed || after[0].Cancelled < 140 {
		t.Fatal("incomplete cancellation after restart", err)
	}
}
