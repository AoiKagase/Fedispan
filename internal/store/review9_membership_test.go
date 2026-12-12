package store

import (
	"context"
	"strings"
	"testing"
)

func TestReview9MembershipSkipsTerminalHistory(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<5000)
INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated)
SELECT 'history-'||v,(SELECT id FROM messages WHERE kind='Accept' LIMIT 1),'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox','sent',1,1 FROM n`); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, incoming("after-history", "Create")); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(len(jobs), err)
	}
	if err := s.Undo(ctx, "https://destination.example/unfollow", "https://destination.example/actor", "https://destination.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil || d.State != "cancelled" {
		t.Fatal("terminal history consumed cancellation page", d.State, err)
	}
}

func TestReview9MembershipUpdateUsesSelectedRowids(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+membershipCancelSelectedSQL, "[1,2]")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	bounded := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		bounded = bounded || strings.Contains(detail, "INTEGER PRIMARY KEY (rowid=?)")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !bounded {
		t.Fatal("bounded candidate selection became a full pending-state update scan")
	}
}

func TestReview9MembershipPendingPageBoundAndNewFollow(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<2000)
INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
SELECT 'bounded-'||v,message_id,recipient,recipient_follow,inbox,created,updated FROM n CROSS JOIN deliveries WHERE id=?`, j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://destination.example/bounded-unfollow", "https://destination.example/actor", "https://destination.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Cancelled != membershipDeliveryPage || events[0].Completed {
		t.Fatal("pending page exceeded its budget", events, err)
	}
	member := Member{Actor: "https://destination.example/actor", Host: "destination.example", Inbox: "https://destination.example/new-inbox", FollowID: "https://destination.example/new-follow", Target: s.base + "/actor"}
	if err := s.Subscribe(ctx, member, true); err != nil {
		t.Fatal(err)
	}
	finishFixtureAccepts(t, s)
	c := incoming("bounded-new-create", "Create")
	c.Object = "https://source.example/bounded-new-note"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	drainMembershipTasks(t, s)
	events, err = s.MembershipEvents(ctx)
	if err != nil || !events[0].Completed || events[0].Cancelled != 2001 {
		t.Fatal("page resume recounted or lost cancellations", events, err)
	}
	var live int
	if err := s.db.QueryRow(`SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=? AND d.recipient_follow=? AND d.state='pending'`, c.ID, member.FollowID).Scan(&live); err != nil || live != 1 {
		t.Fatal("old cancellation reached new Follow", live, err)
	}
}

func TestReview9MembershipSourcePageUsesPendingIndex(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+membershipSourceDeliveryPageSQL, "fixture-message", 0, 100000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		found = found || strings.Contains(detail, "deliveries_pending_message") && strings.Contains(detail, "message_id=?") && strings.Contains(detail, "rowid>?")
	}
	if err := rows.Err(); err != nil || !found {
		t.Fatal("source cancellation did not seek bounded pending messages", found, err)
	}
}
