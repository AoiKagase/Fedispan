package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestReview5TombstonePrecedesStaleCreate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	d := incoming("delete", "Delete")
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	c := incoming("stale-create", "Create")
	c.ObservedVersion = c.Version.Add(time.Hour)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM objects WHERE id=? AND state='public'", c.Object).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deleted object registered public: %d %v", n, err)
	}
	u := incoming("unknown-update", "Update")
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM tentative_objects WHERE object_ref=?", c.Object).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tombstoned provisional metadata: %d %v", n, err)
	}
}

func TestReview5ActorDeleteIsolationAndReplay(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for _, id := range []string{"one", "two"} {
		c := incoming(id, "Create")
		c.Object += "/" + id
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	other := incoming("other", "Create")
	other.Actor = "https://source.example/other"
	other.Author = other.Actor
	other.Object += "/other"
	if err := s.Ingest(ctx, other); err != nil {
		t.Fatal(err)
	}
	boost := other
	boost.ID += "-boost"
	boost.Kind = "Announce"
	boost.Actor = "https://source.example/alice"
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	d := incoming("actor-delete", "Delete")
	d.Object = d.Actor
	for _, id := range []string{d.ID, d.ID, d.ID + "-again"} {
		d.ID = id
		if err := s.Ingest(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM objects WHERE author=? AND state='public'", d.Actor).Scan(&n); err != nil || n != 0 {
		t.Fatalf("actor objects still public: %d %v", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE actor=? AND kind IN ('Create','Update','Announce') AND state='active'", d.Actor).Scan(&n); err != nil || n != 0 {
		t.Fatalf("actor sources still active: %d %v", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM objects WHERE id=? AND state='public'", other.Object).Scan(&n); err != nil || n != 1 {
		t.Fatalf("third party object changed: %d %v", n, err)
	}
	if ok, err := s.ApprovedHost(ctx, "source.example"); err != nil || !ok {
		t.Fatal("user deletion left instance", ok, err)
	}
	for _, kind := range []string{"Create", "Update", "Announce"} {
		c := incoming("late-"+kind, kind)
		if err := s.Ingest(ctx, c); !errors.Is(err, ErrForbidden) {
			t.Fatalf("deleted actor revived via %s: %v", kind, err)
		}
	}
}

func TestReview5LegacyOwnershipQuarantinedOnMigration(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	ctx := context.Background()
	c := incoming("legacy", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if _, err = s.db.Exec("DELETE FROM verified_objects; PRAGMA user_version=12"); err != nil {
		t.Fatal(err)
	}
	path, base := s.path, s.base
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	d, err := restored.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := restored.Eligible(ctx, d); err != nil || ok {
		t.Fatal("unverified legacy delivery eligible", ok, err)
	}
	if ok, err := restored.BeginAttempt(ctx, jobs[0]); err != nil || ok {
		t.Fatal("unverified legacy HTTP allowed", ok, err)
	}
	if _, err := restored.Announcement(ctx, base+"/activities/"+Hash("reference", c.ID)); err == nil {
		t.Fatal("legacy public GET allowed")
	}
	for _, kind := range []string{"Update", "Delete"} {
		x := c
		x.Kind = kind
		x.ID += "-" + kind
		if err := restored.Ingest(ctx, x); !errors.Is(err, ErrForbidden) {
			t.Fatalf("legacy owner authorized %s: %v", kind, err)
		}
	}
}

func TestReview5PendingFairnessAndRetryCleanup(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("normal", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	normal, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(normal) != 1 {
		t.Fatal(normal, err)
	}
	for n := 0; n < 8; n++ {
		if _, err := s.db.Exec("INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'control-'||?,id,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',1,1 FROM messages WHERE kind='Accept' LIMIT 1", n); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", now(), 4)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		if j == normal[0] {
			found = true
		}
	}
	if !found {
		t.Fatal("controls starved normal delivery")
	}
	// Current unknown results survive cleanup, successful acknowledgements do not.
	if err = s.DeferEnqueue(ctx, normal[0], errors.New("unknown")); err != nil {
		t.Fatal(err)
	}
	if err = s.Cleanup(ctx, time.Now(), 30, 90, 1); err != nil {
		t.Fatal(err)
	}
	if u, e := s.EnqueueUncertain(ctx, normal[0]); e != nil || !u {
		t.Fatal("current uncertainty removed", u, e)
	}
	if err = s.Transition(ctx, normal[0], "pending", "queued", ""); err != nil {
		t.Fatal(err)
	}
	if u, e := s.EnqueueUncertain(ctx, normal[0]); e != nil || u {
		t.Fatal("successful ack left retry metadata", u, e)
	}
}

func TestReview5EnrolledActorDelete(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	d := incoming("delete-participant", "Delete")
	d.Actor = "https://source.example/actor"
	d.Author = d.Actor
	d.Object = d.Actor
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	ms, err := s.Members(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Actor == d.Actor && m.State != "left" {
			t.Fatal("deleted participant still active")
		}
	}
	es, err := s.MembershipEvents(ctx)
	if err != nil || len(es) != 1 || es[0].Reason != "actor_deleted" {
		t.Fatal("wrong membership history", es, err)
	}
	if err = s.Subscribe(ctx, Member{Actor: d.Actor, Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/new-follow", Target: s.base + "/actor"}, true); !errors.Is(err, ErrForbidden) {
		t.Fatal("deleted participant reenrolled", err)
	}
}

func TestReview5TentativeActorFairness(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<100)
 INSERT INTO tentative_objects(object_ref,author,version,created) SELECT 'https://source.example/n/'||v,'https://source.example/greedy',100,unixepoch() FROM n`); err != nil {
		t.Fatal(err)
	}
	u := incoming("overflow", "Update")
	u.Actor = "https://source.example/greedy"
	u.Author = u.Actor
	if err := s.Ingest(ctx, u); !errors.Is(err, ErrCapacity) {
		t.Fatal("single actor exhausted shared budget", err)
	}
	u.Actor = "https://source.example/normal"
	u.Author = u.Actor
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal("other actor starved", err)
	}
}

func TestReview5OwnershipAuditIsReadOnly(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("legacy-audit", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM verified_objects; DROP TABLE object_quarantine; PRAGMA user_version=12"); err != nil {
		t.Fatal(err)
	}
	audit, err := AuditOwnershipFile(ctx, s.path, s.base)
	if err != nil || audit.Schema != 12 || audit.Unverified != 1 || audit.Verified != 0 {
		t.Fatal(audit, err)
	}
	var version, count int
	if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 12 {
		t.Fatal("audit migrated DB", version, err)
	}
	if err = s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='object_quarantine'").Scan(&count); err != nil || count != 0 {
		t.Fatal("audit wrote schema", count, err)
	}
}

func TestReview5TentativeHostIncludesDefaultPort(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<1000)
 INSERT INTO tentative_objects(object_ref,author,version,created) SELECT 'https://source.example/n/'||v,'https://source.example:443/user-'||v,100,unixepoch() FROM n`); err != nil {
		t.Fatal(err)
	}
	u := incoming("host-overflow", "Update")
	if err := s.Ingest(ctx, u); !errors.Is(err, ErrCapacity) {
		t.Fatal("default-port actors bypassed host quota", err)
	}
}

func TestReview5UnknownControlsBoundedButKnownWithdrawalAllowed(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("known", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<1000)
 INSERT INTO lifecycle_tombstones SELECT 'https://source.example/unknown/'||v,'https://source.example/alice','Delete',unixepoch() FROM n`); err != nil {
		t.Fatal(err)
	}
	d := incoming("overflow-control", "Delete")
	d.Object = "https://source.example/unseen"
	if err := s.Ingest(ctx, d); !errors.Is(err, ErrCapacity) {
		t.Fatal("unbounded unknown control metadata", err)
	}
	d.ID += "-known"
	d.Object = c.Object
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal("known withdrawal blocked by metadata quota", err)
	}
}

func TestReview5SQLiteFullRollsBackAndRecovers(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	var pages int
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA max_page_count=%d", pages)); err != nil {
		t.Fatal(err)
	}
	c := incoming("sqlite-full", "Create")
	c.Mode = "original"
	c.Signature = "fixture"
	c.Body = bytes.Repeat([]byte("x"), 256<<10)
	if err := s.Ingest(ctx, c); err == nil {
		t.Fatal("SQLite FULL not injected")
	}
	var receipts int
	if err := s.db.QueryRow("SELECT count(*) FROM receipts WHERE id=?", c.ID).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatal("failed transaction acknowledged receipt", receipts, err)
	}
	if _, err := s.db.Exec("PRAGMA max_page_count=2147483646"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal("capacity recovery did not resume ingestion", err)
	}
}

func TestReview5RepeatedKnownControlHasBoundedMetadata(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("known-repeat", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 20; n++ {
		d := incoming(fmt.Sprintf("repeat-delete-%d", n), "Delete")
		if err := s.Ingest(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Delete'").Scan(&count); err != nil || count != 1 {
		t.Fatal("known repeated Delete grows metadata", count, err)
	}
	// A prior unsigned cancellation must not prevent its first verified original.
	d := incoming("signed-after-local", "Delete")
	d.Mode = "original"
	d.Signature = "fixture"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	forwarded := 0
	for _, j := range jobs {
		x, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if x.Kind == "Delete" {
			forwarded++
		}
	}
	if forwarded != 1 {
		t.Fatal("first signed original suppressed", forwarded)
	}
	d.ID += "-again"
	// Retention must not erase the durable proof of the first original transfer.
	if _, err := s.db.Exec("DELETE FROM deliveries WHERE message_id='https://source.example/signed-after-local'; DELETE FROM messages WHERE id='https://source.example/signed-after-local'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Delete'").Scan(&count); err != nil || count != 2 {
		t.Fatal("signed Delete replay amplified metadata", count, err)
	}
}

func TestReview5ExpiredControlCannotAllocateSources(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("expiry-create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	d := incoming("local-delete", "Delete")
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Mode = "original"
	d.Signature = "fixture"
	d.Body = []byte(`{"type":"Delete"}`)
	d.Expires = time.Now().Add(-time.Second)
	for n := 0; n < 5; n++ {
		d.ID = fmt.Sprintf("https://source.example/expired-%d", n)
		if err := s.Ingest(ctx, d); !errors.Is(err, ErrForbidden) {
			t.Fatal("expired control admitted", err)
		}
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Delete'").Scan(&count); err != nil || count != 1 {
		t.Fatal("expired controls grew metadata", count, err)
	}
}

func TestReview5ActorDeleteCanUpgradeLocalCancellationOnce(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("actor-upgrade-create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	d := incoming("actor-upgrade-delete", "Delete")
	d.Object = d.Actor
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	d.Mode = "original"
	d.Signature = "fixture"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	originals := 0
	for _, j := range jobs {
		x, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if x.Kind == "Delete" && x.Mode == "original" {
			originals++
		}
	}
	if originals != 1 {
		t.Fatal("first signed account deletion suppressed", originals)
	}
	d.ID += "-again"
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Delete'").Scan(&count); err != nil || count != 1 {
		t.Fatal("actor deletion upgrade amplified metadata", count, err)
	}
}

func TestReview5ParticipantDeletePreservesThirdPartyLegacyObject(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	author := "https://source.example/alice"
	object := "https://source.example/legacy-shared"
	if err := s.Publish(ctx, "https://source.example/legacy-create", author, "source.example", object); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO verified_objects VALUES(?,?)", object, author); err != nil {
		t.Fatal(err)
	}
	boost := incoming("other-source-boost", "Announce")
	boost.Host = "destination.example"
	boost.Actor = "https://destination.example/booster"
	boost.Author = author
	boost.Object = object
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	d := incoming("participant-legacy-delete", "Delete")
	d.Actor = "https://source.example/actor"
	d.Author = d.Actor
	d.Object = d.Actor
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", object).Scan(&state); err != nil || state != "public" {
		t.Fatal("participant delete withdrew another author's object", state, err)
	}
	if err := s.db.QueryRow("SELECT state FROM activity_sources WHERE id=?", boost.ID).Scan(&state); err != nil || state != "active" {
		t.Fatal("participant delete revoked another source", state, err)
	}
}
