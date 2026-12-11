package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMembershipCancellationUsesBoundedRowidPlan(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+membershipDeliveryCancelSQL, 0, 128, "https://destination.example/actor", "https://destination.example/follow", "https://destination.example/actor", "https://destination.example/follow")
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
		if strings.Contains(detail, "SEARCH deliveries USING INTEGER PRIMARY KEY") {
			bounded = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !bounded {
		t.Fatal("bounded rowid cancellation scanned the state index")
	}
}

func TestInboxGoneStagedBlocksBeforePhysicalCancellation(t *testing.T) {
	s, d, _ := goneFixture(t)
	ctx := context.Background()
	for n := 0; n < 70; n++ {
		if _, err := s.db.Exec("INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT ?,message_id,recipient,recipient_follow,inbox,created,updated FROM deliveries WHERE id=?", fmt.Sprintf("staged-gone-%d", n), d.Job.DeliveryID); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := s.HandleInboxGone(ctx, d); err != nil || !changed {
		t.Fatal(changed, err)
	}
	var pending int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND state IN ('pending','queued')", d.Recipient).Scan(&pending); err != nil || pending == 0 {
		t.Fatal("large cancellation was not staged", pending, err)
	}
	d.Job.DeliveryID = "staged-gone-0"
	if eligible, err := s.Eligible(ctx, d); err != nil || eligible {
		t.Fatal("old generation still eligible", eligible, err)
	}
	var task int
	if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed=0").Scan(&task); err != nil || task != 1 {
		t.Fatal("durable cancellation intent missing", task, err)
	}
}

func drainMembershipTasks(t *testing.T, s *Store) {
	t.Helper()
	for n := 0; n < 1000; n++ {
		var pending int
		if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed=0").Scan(&pending); err != nil {
			t.Fatal(err)
		}
		if pending == 0 {
			return
		}
		if err := s.AdvanceMembershipCancellations(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("membership cancellation did not finish")
}

func stagedGoneFixture(t *testing.T) (*Store, Delivery) {
	t.Helper()
	s, d, _ := goneFixture(t)
	for n := 0; n < 140; n++ {
		if _, err := s.db.Exec("INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT ?,message_id,recipient,recipient_follow,inbox,created,updated FROM deliveries WHERE id=?", fmt.Sprintf("staged-gone-%d", n), d.Job.DeliveryID); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := s.HandleInboxGone(context.Background(), d); err != nil || !changed {
		t.Fatal(changed, err)
	}
	return s, d
}

func TestMembershipCancellationSnapshotResumeAndAccounting(t *testing.T) {
	s, d := stagedGoneFixture(t)
	ctx := context.Background()
	// A delayed worker may cancel before the maintenance cursor reaches it.
	if _, err := s.db.Exec("UPDATE deliveries SET state='cancelled' WHERE id='staged-gone-139'"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Completed || events[0].Cancelled == 0 {
		t.Fatal("pending audit not distinguished", events, err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	drainMembershipTasks(t, restored)
	events, err = restored.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || !events[0].Completed || events[0].Cancelled < 140 {
		t.Fatal("final accounting lost", events, err)
	}
	var actual int64
	if err := restored.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND recipient_follow=? AND state='cancelled'", d.Recipient, d.RecipientFollow).Scan(&actual); err != nil || actual != events[0].Cancelled {
		t.Fatal("counter did not match cancelled rows", actual, events, err)
	}
	if changed, err := restored.HandleInboxGone(ctx, d); err != nil || changed {
		t.Fatal("replayed 410 changed history", changed, err)
	}
}

func TestMembershipCancellationProgressRollbackAndNewFollow(t *testing.T) {
	s, d := stagedGoneFixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`CREATE TRIGGER reject_membership_progress BEFORE UPDATE ON membership_cancellations BEGIN SELECT RAISE(ABORT,'fixture cancellation failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err == nil {
		t.Fatal("progress fault not applied")
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE id LIKE 'staged-gone-%' AND state='cancelled'").Scan(&n); err != nil || n != 0 {
		t.Fatal("failed progress did not rollback", n, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_membership_progress"); err != nil {
		t.Fatal(err)
	}
	m, err := scanMember(s.db.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE actor=?", d.Recipient))
	if err != nil {
		t.Fatal(err)
	}
	m.FollowID = "https://destination.example/follow-new"
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, m.Actor); err != nil {
		t.Fatal(err)
	}
	drainMembershipTasks(t, s)
	m, err = scanMember(s.db.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE actor=?", d.Recipient))
	if err != nil || m.State != "approved" || m.FollowID != "https://destination.example/follow-new" {
		t.Fatal("old task changed new enrollment", m, err)
	}
	var live int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND recipient_follow=? AND state='pending'", m.Actor, m.FollowID).Scan(&live); err != nil || live == 0 {
		t.Fatal("old task cancelled new generation", live, err)
	}
}

func TestMembershipStagingV17Migration(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	if _, err := s.db.Exec("DROP TRIGGER membership_cancellation_count; DROP TABLE membership_cancellations; PRAGMA user_version=17"); err != nil {
		t.Fatal(err)
	}
	path := s.path
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var version, n int
	if err := reopened.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatal("migration version", version, err)
	}
	if err := reopened.db.QueryRow("SELECT count(*) FROM membership_cancellations").Scan(&n); err != nil || n != 0 {
		t.Fatal("migration invented past work", n, err)
	}
	if err := reopened.CleanupOriginals(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestMembershipUndoFanoutIsBoundedAndResumable(t *testing.T) {
	s, d, _ := goneFixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<260)
 INSERT INTO members(actor,host,inbox,follow_id,target,state) SELECT 'https://peer-'||i||'.example/actor','peer-'||i||'.example','https://peer-'||i||'.example/inbox','https://peer-'||i||'.example/follow','https://relay.example/actor','approved' FROM n`); err != nil {
		t.Fatal(err)
	}
	boost := IncomingActivity{ID: "https://destination.example/boost", Actor: "https://destination.example/bot", Author: "https://source.example/alice", Host: "destination.example", Kind: "Announce", Object: "https://source.example/note", Mode: "reference", Public: true}
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.HandleInboxGone(ctx, d); err != nil || !changed {
		t.Fatal(changed, err)
	}
	for n := 0; n < 20; n++ {
		var phase string
		if err := s.db.QueryRow("SELECT phase FROM membership_cancellations").Scan(&phase); err != nil {
			t.Fatal(err)
		}
		if phase == "messages" {
			break
		}
		if err := s.AdvanceMembershipCancellations(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo'").Scan(&count); err != nil || count != 128 {
		t.Fatal("Undo fanout was not bounded", count, err)
	}
	path := filepath.Join(t.TempDir(), "fanout-snapshot.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	drainMembershipTasks(t, restored)
	if err := restored.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo'").Scan(&count); err != nil || count != 261 {
		t.Fatal("Undo fanout did not resume exactly", count, err)
	}
}

func TestMembershipPoisonTaskYieldsToSibling(t *testing.T) {
	s, d := stagedGoneFixture(t)
	ctx := context.Background()
	// Independent fault injection models a damaged saved reference body.
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created,mode,source_actor,source_follow) VALUES('poison-reference','Announce',x'7b',1,'reference',?,?);
 UPDATE membership_cancellations SET phase='messages',cursor=0,max_message=(SELECT max(rowid) FROM messages)`, d.Recipient, d.RecipientFollow); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err == nil {
		t.Fatal("poison reference was not rejected")
	}
	var retry int
	if err := s.db.QueryRow("SELECT failures FROM membership_cancellations WHERE actor=?", d.Recipient).Scan(&retry); err != nil || retry != 1 {
		t.Fatal("failed task has no durable backoff", retry, err)
	}
	if err := s.AdvanceMembershipCancellations(ctx); err != nil {
		t.Fatal("poison task blocked sibling", err)
	}
	var touched int
	if err := s.db.QueryRow("SELECT touched FROM membership_cancellations WHERE actor='https://source.example/actor'").Scan(&touched); err != nil || touched == 0 {
		t.Fatal("sibling did not advance", touched, err)
	}
}
