package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReview3BlockedFollowRequiresExplicitUnblock(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	actor := "https://source.example/actor"
	if err := s.Suspend(ctx, actor); err != nil {
		t.Fatal(err)
	}
	m := Member{Actor: actor, Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/new-follow", Target: "https://relay.example/actor"}
	if err := s.Subscribe(ctx, m, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("blocked follow: %v", err)
	}
	u, ok := any(s).(interface {
		Unblock(context.Context, string) error
	})
	if !ok {
		t.Fatal("administrator unblock unavailable")
	}
	if err := u.Unblock(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, actor); err == nil {
		t.Fatal("unblock approved old enrollment")
	}
	if err := s.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	if yes, err := s.ApprovedHost(ctx, m.Host); err != nil || yes {
		t.Fatal("follow bypassed approval", err)
	}
	if err := s.Approve(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if err := u.Unblock(ctx, "https://unknown.example/actor"); err == nil {
		t.Fatal("unknown actor unblocked")
	}
}

func TestReview3RemoteBlockRequiresRemoteUndoBeforeRejoin(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	actor := "https://source.example/actor"
	if err := s.Block(ctx, "https://source.example/block", actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Unblock(ctx, actor); err != nil {
		t.Fatal(err)
	}
	m := Member{Actor: actor, Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/new-follow", Target: s.base + "/actor"}
	if err := s.Subscribe(ctx, m, false); !errors.Is(err, ErrForbidden) {
		t.Fatal("remote block bypassed by Follow", err)
	}
	if err := s.UndoBlock(ctx, "https://source.example/undo-block", actor, "https://source.example/block"); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, m, false); err != nil {
		t.Fatal(err)
	}
}

func TestReview3ObservedVersionDoesNotMeanDelivered(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	b := incoming("boost-v2", "Announce")
	b.Actor = "https://destination.example/booster"
	b.Host = "destination.example"
	b.Version = time.Date(2026, 1, 1, 0, 0, 2, 0, time.UTC)
	if err := s.Ingest(ctx, b); err != nil {
		t.Fatal(err)
	}
	c := incoming("late-create-v1", "Create")
	c.Version = b.Version.Add(-time.Second)
	c.Mode = "original"
	c.Signature = "rsa2017"
	c.Body = []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", c.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale original queued: %d, %v", count, err)
	}
	u := c
	u.ID = "https://source.example/update-v2"
	u.Kind = "Update"
	u.Version = b.Version
	u.Body = []byte(`{"type":"Update"}`)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", u.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("observed update lost: %d, %v", count, err)
	}
}

func TestReview3RetryCannotRegressRecipientVersion(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create-v1", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	old := jobs[0]
	if err := s.Finish(ctx, old, "dead", "failed"); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update-v2"
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := s.Finish(ctx, jobs[0], "sent", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(ctx, old.DeliveryID); err == nil {
		t.Fatal("old version resurrected after newer HTTP success")
	}
}

func TestReview3UnblockPreservesRemoteBlock(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	actor := "https://source.example/actor"
	if err := s.Block(ctx, "https://source.example/block", actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, actor); err != nil {
		t.Fatal(err)
	}
	u := any(s).(interface {
		Unblock(context.Context, string) error
	})
	if err := u.Unblock(ctx, actor); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM optouts WHERE actor=?", actor).Scan(&count); err != nil || count != 1 {
		t.Fatal("remote block cleared", count, err)
	}
}

func TestReview3LegacyPublicationOrdersUpdate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("legacy-create", "Create")
	if err := s.Publish(ctx, c.ID, c.Actor, c.Host, c.Object); err != nil {
		t.Fatal(err)
	}
	// migrateLifecycle imports these recipients from pre-v8 publications.
	if _, err := s.db.Exec("INSERT OR IGNORE INTO lifecycle_recipients SELECT m.object_ref,d.recipient,d.recipient_follow FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.object_ref<>''"); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update"
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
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
		if d.SourceActor != "" && d.ObjectRef == c.Object {
			var source string
			if err := s.db.QueryRow("SELECT source_activity FROM messages WHERE id=(SELECT message_id FROM deliveries WHERE id=?)", j.DeliveryID).Scan(&source); err != nil {
				t.Fatal(err)
			}
			if source == u.ID {
				found = true
				wait, err := s.WaitingForPredecessor(ctx, j)
				if err != nil || !wait {
					t.Fatal("legacy predecessor ignored", wait, err)
				}
			}
		}
	}
	if !found {
		t.Fatal("no update")
	}
}

func TestReview3PublicGetAppliesAuthorBlock(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("third-party-boost", "Announce")
	c.Actor = "https://destination.example/booster"
	c.Host = "destination.example"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	id := s.base + "/activities/" + Hash("reference", c.ID)
	if _, err := s.Announcement(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Suspend(ctx, "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Announcement(ctx, id); err == nil {
		t.Fatal("blocked author publicly retrievable")
	}
}

func TestReview3DeleteAliasBinding(t *testing.T) {
	for _, alias := range []string{"tag:source.example,2026-01-01:one", "tag:source.example,2026-01-01:other", "tag:other.example,2026-01-01:one", ""} {
		t.Run(alias, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			c := incoming("create", "Create")
			c.Mode = "original"
			c.Signature = "rsa2017"
			c.Body = []byte(`{"type":"Create"}`)
			c.AtomURI = "tag:source.example,2026-01-01:one"
			if err := s.Ingest(ctx, c); err != nil {
				t.Fatal(err)
			}
			d := c
			d.Kind = "Delete"
			d.ID = "https://source.example/delete"
			d.Body = []byte(`{"type":"Delete"}`)
			d.AtomURI = alias
			if err := s.Ingest(ctx, d); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", d.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			expected := 1
			if alias != "" && alias != c.AtomURI {
				expected = 0
			}
			if n != expected {
				t.Fatalf("alias binding: %d, want %d", n, expected)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM objects WHERE id=? AND state='withdrawn'", c.Object).Scan(&n); err != nil || n != 1 {
				t.Fatal("local withdrawal lost", err)
			}
		})
	}
}

func TestReview3UpdateBeforeCreateSuppressesOldOriginal(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := incoming("early-update", "Update")
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	c := u
	c.Kind = "Create"
	c.ID = "https://source.example/late-create"
	c.Version = u.Version.Add(-time.Second)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 0 {
		t.Fatal("older create forwarded", jobs, err)
	}
}

func TestReview3SameVersionReachesUnservedDestination(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE members SET state='left' WHERE host='destination.example'"); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update-a"
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE members SET state='approved' WHERE host='destination.example'"); err != nil {
		t.Fatal(err)
	}
	u.ID = "https://source.example/update-b"
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=?", u.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("unserved equal version lost", n, err)
	}
}

func TestReview3UnknownHTTPResultPreventsOldRetry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	old := jobs[0]
	if err = s.Finish(ctx, old, "dead", "failed"); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update"
	u.Version = c.Version.Add(time.Second)
	if err = s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal(ok, err)
	}
	// Simulate a crash/timeout after committing intent but before recording HTTP.
	if err = s.Retry(ctx, old.DeliveryID); err == nil {
		t.Fatal("unknown newer outcome allowed stale retry")
	}
}

func TestReview3V9MigrationPreservesVersionBarrier(t *testing.T) {
	for _, state := range []string{"sent", "dead", "queued", "pending"} {
		t.Run(state, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			c := incoming("create", "Create")
			if err := s.Ingest(ctx, c); err != nil {
				t.Fatal(err)
			}
			jobs, err := s.Batch(ctx, "pending", now(), 20)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			old := jobs[0]
			if err = s.Finish(ctx, old, "dead", "failed"); err != nil {
				t.Fatal(err)
			}
			u := c
			u.ID = "https://source.example/update"
			u.Kind = "Update"
			u.Version = c.Version.Add(time.Second)
			if err = s.Ingest(ctx, u); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE deliveries SET state=? WHERE message_id=(SELECT id FROM messages WHERE source_activity=?)", state, u.ID); err != nil {
				t.Fatal(err)
			}
			dropReview9FixtureSchema(t, s)
			if _, err = s.db.Exec(`ALTER TABLE objects DROP COLUMN create_version; ALTER TABLE objects DROP COLUMN update_version; DROP INDEX IF EXISTS objects_author_atom; ALTER TABLE objects DROP COLUMN atom_uri; DROP TRIGGER IF EXISTS actor_cancellation_count; ALTER TABLE messages DROP COLUMN activity_version; ALTER TABLE messages DROP COLUMN activity_author; DROP TABLE delivery_versions; DROP TABLE membership_events; PRAGMA user_version=9;`); err != nil {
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
			if err = restored.Retry(ctx, old.DeliveryID); err == nil {
				t.Fatal("migration lost newer delivery barrier")
			}
			if state != "sent" {
				var n int
				if err = restored.db.QueryRow("SELECT count(*) FROM delivery_versions WHERE attempted<>0 OR http_success<>0").Scan(&n); err != nil || n != 0 {
					t.Fatal("invented old HTTP evidence", n, err)
				}
			}
		})
	}
}

func TestReview3AliasCannotIdentifyTwoObjects(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create-one", "Create")
	c.AtomURI = "tag:source.example,2026-01-01:one"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	other := c
	other.ID = "https://source.example/create-two"
	other.Object = "https://source.example/other-note"
	if err := s.Ingest(ctx, other); !errors.Is(err, ErrForbidden) {
		t.Fatal("same alias bound to different objects", err)
	}
}

func TestReview3AliasCannotBelongToAnotherAuthor(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create-one", "Create")
	c.AtomURI = "tag:source.example,2026-01-01:one"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ID = "https://destination.example/create-two"
	c.Object = "https://destination.example/other-note"
	c.Actor = "https://destination.example/other-author"
	c.Author = c.Actor
	c.Host = "destination.example"
	if err := s.Ingest(ctx, c); !errors.Is(err, ErrForbidden) {
		t.Fatal("known alias assigned to another author", err)
	}
}

func TestReview3PrivateUpdateAliasCannotPreventWithdrawal(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	c.AtomURI = "tag:source.example,2026-01-01:one"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.ID = "https://source.example/private"
	c.Kind = "Update"
	c.Public = false
	c.AtomURI = "tag:source.example,2026-01-01:other"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal("private withdrawal rejected by metadata", err)
	}
	var state string
	if err := s.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal(state, err)
	}
}

func TestReview3SameVersionReachesReenrolledUnattemptedPeer(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update-a"
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	actor := "https://destination.example/actor"
	if err := s.Undo(ctx, "https://destination.example/undo", actor, "https://destination.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(ctx, Member{Actor: actor, Host: "destination.example", Inbox: "https://destination.example/inbox", FollowID: "https://destination.example/follow-new", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	u.ID = "https://source.example/update-b"
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.source_activity=? AND d.recipient_follow='https://destination.example/follow-new'", u.ID).Scan(&n); err != nil || n != 1 {
		t.Fatal("new enrollment skipped by cancelled old delivery", n, err)
	}
}

func TestReview3V7BackupQuarantinesLegacyOwnership(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	if _, err := s.db.Exec("DROP TRIGGER membership_cancellation_count; DROP TABLE membership_cancellations; DROP INDEX messages_member_enrollment"); err != nil {
		t.Fatal(err)
	}
	// The fixture below constructs a pre-v15 schema, including its trigger set.
	if _, err := s.db.Exec("DROP TRIGGER IF EXISTS actor_cancellation_count; DROP TRIGGER IF EXISTS actor_notification_result_insert; DROP TRIGGER IF EXISTS actor_notification_result_state; DROP TABLE IF EXISTS actor_notification_results; DROP TRIGGER IF EXISTS original_cleanup_insert; DROP TRIGGER IF EXISTS original_cleanup_state; DROP TRIGGER IF EXISTS original_cleanup_expiry_change; DROP TABLE IF EXISTS original_cleanup_due; DROP INDEX IF EXISTS messages_original_expiry; DROP INDEX IF EXISTS messages_original_due"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := incoming("legacy-create", "Create")
	if err := s.Publish(ctx, c.ID, c.Actor, c.Host, c.Object); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(`DROP TABLE delivery_versions; DROP TABLE membership_events; DROP INDEX IF EXISTS objects_author_atom;
 ALTER TABLE objects DROP COLUMN create_version; ALTER TABLE objects DROP COLUMN update_version; ALTER TABLE objects DROP COLUMN atom_uri;
 DROP TRIGGER IF EXISTS actor_cancellation_count; ALTER TABLE messages DROP COLUMN activity_version; ALTER TABLE messages DROP COLUMN activity_author;
 DROP TRIGGER message_sequence; DROP INDEX messages_object_sequence; DROP INDEX messages_sequence; ALTER TABLE messages DROP COLUMN sequence;
 DROP TABLE communication_blocks; ALTER TABLE objects DROP COLUMN create_seen;
 DROP TRIGGER lifecycle_delivery_count; DROP TABLE lifecycle_delivery_counts; DROP TABLE activity_recipients; DROP TABLE lifecycle_recipients; DROP TABLE lifecycle_tombstones; DROP TABLE activity_sources;
 DROP INDEX messages_source_activity; ALTER TABLE messages DROP COLUMN mode; ALTER TABLE messages DROP COLUMN source_activity; ALTER TABLE messages DROP COLUMN original_expires; ALTER TABLE objects DROP COLUMN version;
 PRAGMA user_version=7;`)
	if err != nil {
		t.Fatal(err)
	}
	backup := s.path + ".snapshot"
	if err = s.Snapshot(ctx, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, backup, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if version, err := SnapshotSchema(ctx, s.path); err != nil || version != 7 {
		t.Fatal("source snapshot was migrated", version, err)
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/new-update"
	u.Version = c.Version.Add(time.Second)
	if err = restored.Ingest(ctx, u); !errors.Is(err, ErrForbidden) {
		t.Fatal("legacy ownership authorized update", err)
	}
	jobs, err := restored.Batch(ctx, "pending", now(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if ok, err := restored.BeginAttempt(ctx, j); err != nil || ok {
			t.Fatal("legacy ownership allowed HTTP", ok, err)
		}
	}
}
