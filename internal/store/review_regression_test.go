package store

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestReviewAnnounceBeforeCreate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	boost := incoming("boost-first", "Announce")
	boost.Actor = "https://destination.example/booster"
	boost.Host = "destination.example"
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	create := incoming("create-after-boost", "Create")
	create.Mode = "original"
	create.Signature = "rsa2017"
	create.Body = []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, create); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", create.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("real Create suppressed: %d %v", count, err)
	}
}

func TestReviewV8SuppressedCreateCanBeReplayedAfterMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v8.db")
	s, err := Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	dropReview9FixtureSchema(t, s)
	// The fixture below constructs a pre-v15 schema, including its trigger set.
	if _, err := s.db.Exec("DROP TRIGGER IF EXISTS actor_cancellation_count; DROP TRIGGER membership_cancellation_count; DROP TABLE membership_cancellations; DROP INDEX messages_member_enrollment"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"source.example", "destination.example"} {
		if err = s.Subscribe(ctx, Member{Actor: "https://" + h + "/actor", Host: h, Inbox: "https://" + h + "/inbox", FollowID: "https://" + h + "/follow", Target: "https://relay.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	boost := incoming("boost-first", "Announce")
	boost.Actor = "https://destination.example/booster"
	boost.Host = "destination.example"
	if err = s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	c := incoming("create-suppressed-by-v8", "Create")
	// Model the precise v8 failure: accepted Create metadata, no Create message,
	// object source remains B. Remove all v9 schema objects before reopening.
	if _, err = s.db.Exec("INSERT INTO receipts VALUES(?,?,?,1)", c.ID, c.Actor, c.Kind); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created) VALUES(?,?,'Create',?,?,'','reference','','active',0,1)", c.ID, c.Actor, c.Object, c.Author); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`
 ALTER TABLE objects DROP COLUMN create_version; ALTER TABLE objects DROP COLUMN update_version; DROP INDEX IF EXISTS objects_author_atom; ALTER TABLE objects DROP COLUMN atom_uri; ALTER TABLE messages DROP COLUMN activity_version; ALTER TABLE messages DROP COLUMN activity_author; DROP TABLE delivery_versions; DROP TABLE membership_events;
 UPDATE objects SET source_actor='https://destination.example/actor',source_follow='https://destination.example/follow';
 DROP TRIGGER message_sequence; DROP INDEX messages_object_sequence; DROP INDEX messages_sequence; ALTER TABLE messages DROP COLUMN sequence; DROP TABLE communication_blocks;
 DROP INDEX activity_sources_member; ALTER TABLE activity_sources DROP COLUMN source_actor; ALTER TABLE activity_sources DROP COLUMN source_follow; ALTER TABLE objects DROP COLUMN create_seen; PRAGMA user_version=8;`)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path, "https://relay.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var seen int
	var source string
	if err = s.db.QueryRow("SELECT create_seen,source_actor FROM objects WHERE id=?", c.Object).Scan(&seen, &source); err != nil || seen != 0 || source != "" {
		t.Fatalf("suppressed v8 Create treated as admitted: %d %q %v", seen, source, err)
	}
	if err = s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", c.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("v8 lost Create not recovered on authenticated replay: %d %v", count, err)
	}
	if err = s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", c.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("replay duplicated Create", count, err)
	}
}

func TestReviewBoosterDepartureDoesNotWithdrawAuthor(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	boost := incoming("boost-first", "Announce")
	boost.Actor = "https://destination.example/booster"
	boost.Host = "destination.example"
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, "https://destination.example/actor"); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", boost.Object).Scan(&state); err != nil || state != "public" {
		t.Fatalf("booster withdrew another author's object: %s %v", state, err)
	}
	create := incoming("create-after-departure", "Create")
	if err := s.Ingest(ctx, create); err != nil {
		t.Fatal("author Create rejected after booster left", err)
	}
}

func TestReviewWithdrawalPreservesQueuedControlOriginal(t *testing.T) {
	for _, kind := range []string{"Delete", "Undo"} {
		t.Run(kind, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			create := incoming("create", "Create")
			if err := s.Ingest(ctx, create); err != nil {
				t.Fatal(err)
			}
			control := incoming("control", kind)
			control.Mode = "original"
			control.Signature = "rsa2017"
			control.Body = []byte(`{"type":"` + kind + `"}`)
			if kind == "Undo" {
				boost := incoming("boost", "Announce")
				if err := s.Ingest(ctx, boost); err != nil {
					t.Fatal(err)
				}
				control.Target = boost.ID
			}
			if err := s.Ingest(ctx, control); err != nil {
				t.Fatal(err)
			}
			next := incoming("next-delete", "Delete")
			if err := s.Ingest(ctx, next); err != nil {
				t.Fatal(err)
			}
			var body []byte
			if err := s.db.QueryRow("SELECT body FROM messages WHERE id=?", control.ID).Scan(&body); err != nil || !bytes.Equal(body, control.Body) {
				t.Fatalf("pending control erased: %q %v", body, err)
			}
		})
	}
}

func TestReviewOptOutAllowsHistoricalDeleteAndUndo(t *testing.T) {
	for _, kind := range []string{"Delete", "Undo"} {
		t.Run(kind, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			first := incoming("first", "Create")
			if kind == "Undo" {
				first.Kind = "Announce"
			}
			if err := s.Ingest(ctx, first); err != nil {
				t.Fatal(err)
			}
			if err := s.Block(ctx, "https://source.example/block", first.Actor); err != nil {
				t.Fatal(err)
			}
			c := incoming("control", kind)
			c.Target = first.ID
			c.Mode = "original"
			c.Signature = "rsa2017"
			c.Body = []byte(`{"type":"` + kind + `"}`)
			if err := s.Ingest(ctx, c); err != nil {
				t.Fatal("historical owner control refused", err)
			}
			jobs, err := s.Batch(ctx, "pending", now(), 20)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, j := range jobs {
				d, err := s.Delivery(ctx, j)
				if err != nil {
					t.Fatal(err)
				}
				if d.Mode == "original" && d.Kind == kind {
					found = true
					ok, err := s.Eligible(ctx, d)
					if err != nil || !ok {
						t.Fatal("accepted control cannot deliver", err)
					}
					if err = s.Finish(ctx, j, "dead", "temporary"); err != nil {
						t.Fatal(err)
					}
					if err = s.Retry(ctx, j.DeliveryID); err != nil {
						t.Fatal("control retry refused", err)
					}
				}
			}
			if !found {
				t.Fatal("no historical control queued")
			}
			bad := incoming("new", "Create")
			bad.Object += "-new"
			if err := s.Ingest(ctx, bad); err == nil {
				t.Fatal("opted-out new publication accepted")
			}
			bad = incoming("impostor", "Delete")
			bad.Actor = "https://source.example/other"
			bad.Author = bad.Actor
			if err := s.Ingest(ctx, bad); err == nil {
				t.Fatal("another owner's control accepted")
			}
			if err := s.CleanupOriginals(ctx, time.Now().Add(8*24*time.Hour)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReviewDepartedSourceHistoricalControlAndHardBlock(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://source.example/leave", "https://source.example/actor", "https://source.example/follow", "https://relay.example/actor"); err != nil {
		t.Fatal(err)
	}
	d := incoming("after-leave-delete", "Delete")
	d.Mode = "original"
	d.Signature = "rsa2017"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal("left member historical Delete", err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		delivery, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if delivery.Mode == "original" {
			found = true
			if ok, err := s.Eligible(ctx, delivery); err != nil || !ok {
				t.Fatal("left-member control ineligible", err)
			}
		}
	}
	if !found {
		t.Fatal("no historical delivery")
	}
	if err := s.Suspend(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	d.ID += "-blocked"
	if err := s.Ingest(ctx, d); err == nil {
		t.Fatal("administrator hard block bypassed")
	}
	for _, j := range jobs {
		delivery, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if delivery.Mode == "original" {
			if ok, err := s.Eligible(ctx, delivery); err != nil || ok {
				t.Fatal("hard-blocked control eligible", err)
			}
		}
	}
}

func TestReviewUpdateWaitsForCreate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	u := incoming("update", "Update")
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	counts, err := s.AggregateLifecycle(ctx)
	if err != nil || counts["ordering_wait"] != 1 {
		t.Fatal("ordering wait gauge missing", counts, err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		var source string
		if err := s.db.QueryRow("SELECT m.source_activity FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE d.id=?", j.DeliveryID).Scan(&source); err != nil {
			t.Fatal(err)
		}
		if source == u.ID {
			if waiting, err := s.WaitingForPredecessor(ctx, j); err != nil || !waiting {
				t.Fatal("Update can overtake Create", err)
			}
		}
	}
	for _, j := range jobs {
		var source string
		if err := s.db.QueryRow("SELECT m.source_activity FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE d.id=?", j.DeliveryID).Scan(&source); err != nil {
			t.Fatal(err)
		}
		if source == c.ID {
			if err := s.Finish(ctx, j, "dead", "terminal"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, j := range jobs {
		if waiting, err := s.WaitingForPredecessor(ctx, j); err != nil || waiting {
			t.Fatal("terminal predecessor blocks forever", err)
		}
	}
}

func TestReviewDepartureRetractsLegacyPublicationWithNewUpdate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("legacy-create", "Create")
	if err := s.Publish(ctx, c.ID, c.Actor, c.Host, c.Object); err != nil {
		t.Fatal(err)
	}
	u := incoming("new-update", "Update")
	u.Version = time.Now().Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := s.Undo(ctx, "https://source.example/leave", "https://source.example/actor", "https://source.example/follow", "https://relay.example/actor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Announcement(ctx, s.base+"/activities/"+Hash("announce", c.Object)); err == nil {
		t.Fatal("legacy publication remains public after source departure")
	}
}

func TestReviewOperationalLifecycleGauges(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	a := incoming("boost", "Announce")
	if err := s.Ingest(ctx, a); err != nil {
		t.Fatal(err)
	}
	counts, err := s.AggregateLifecycle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts["announce_discovered_objects"] != 1 || counts["database_bytes"] <= 0 {
		t.Fatalf("discovery/storage gauges missing: %v", counts)
	}
	d := incoming("delete", "Delete")
	d.Mode = "original"
	d.Signature = "rsa2017"
	d.Body = []byte(`{"type":"Delete"}`)
	if err = s.Ingest(ctx, d); err != nil {
		t.Fatal(err)
	}
	counts, err = s.AggregateLifecycle(ctx)
	if err != nil || counts["pending_delete"] != 1 {
		t.Fatalf("control pending gauge missing: %v %v", counts, err)
	}
}

func TestReviewReenrolledSourceAllowsNewEditButRejectsOldJob(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("Create job", err)
	}
	old := jobs[0]
	if err = s.Finish(ctx, old, "dead", "failure"); err != nil {
		t.Fatal(err)
	}
	if err = s.Undo(ctx, "https://source.example/leave", "https://source.example/actor", "https://source.example/follow", "https://relay.example/actor"); err != nil {
		t.Fatal(err)
	}
	if err = s.Subscribe(ctx, Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/new-follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Retry(ctx, old.DeliveryID); err == nil {
		t.Fatal("old participation job revived")
	}
	u := incoming("new-update", "Update")
	u.Version = c.Version.Add(time.Second)
	if err = s.Ingest(ctx, u); err != nil {
		t.Fatal("new authorized Update bound to old Create generation", err)
	}
	var follow string
	if err = s.db.QueryRow("SELECT source_follow FROM messages WHERE source_activity=?", u.ID).Scan(&follow); err != nil || follow != "https://source.example/new-follow" {
		t.Fatal("new edit used old source generation", follow, err)
	}
}

func TestReviewHardBlockedAuthorCannotUseForwarder(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Subscribe(ctx, Member{Actor: "https://receiver.example/actor", Host: "receiver.example", Inbox: "https://receiver.example/inbox", FollowID: "https://receiver.example/follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	c := incoming("delegated", "Create")
	c.Actor = "https://destination.example/alice"
	c.Author = c.Actor
	c.Object = "https://destination.example/note"
	c.Mode = "original"
	c.Signature = "rsa2017"
	c.Body = []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, "https://destination.example/actor"); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Create" && d.Recipient == "https://receiver.example/actor" {
			found = true
			if ok, err := s.Eligible(ctx, d); err != nil || ok {
				t.Fatal("blocked author's original still eligible via forwarder", err)
			}
			if err = s.Finish(ctx, j, "dead", "failure"); err != nil {
				t.Fatal(err)
			}
			if err = s.Retry(ctx, j.DeliveryID); err == nil {
				t.Fatal("blocked author retried via forwarder")
			}
		}
	}
	if !found {
		t.Fatal("delegated delivery fixture missing")
	}
	c.ID += "-after-block"
	c.Object += "-other"
	if err = s.Ingest(ctx, c); err == nil {
		t.Fatal("blocked author accepted via forwarder")
	}
}

func TestReviewHardBlockAllowsRelayCleanupToOtherRecipients(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Undo" {
			found = true
			if ok, err := s.Eligible(ctx, d); err != nil || !ok {
				t.Fatal("relay's own historical cleanup blocked", err)
			}
			if err = s.Finish(ctx, j, "dead", "failure"); err != nil {
				t.Fatal(err)
			}
			if err = s.Retry(ctx, j.DeliveryID); err != nil {
				t.Fatal("relay cleanup retry blocked", err)
			}
		}
	}
	if !found {
		t.Fatal("relay cleanup missing")
	}
}
