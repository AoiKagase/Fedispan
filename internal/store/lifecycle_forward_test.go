package store

import (
	"bytes"
	"context"
	"database/sql"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func lifecycleStore(t testing.TB) *Store {
	t.Helper()
	ctx := context.Background()
	s, e := Open(ctx, filepath.Join(t.TempDir(), "relay.db"), "https://relay.example")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	for _, h := range []string{"source.example", "destination.example"} {
		if e = s.Subscribe(ctx, Member{Actor: "https://" + h + "/actor", Host: h, Inbox: "https://" + h + "/inbox", FollowID: "https://" + h + "/follow", Target: "https://relay.example/actor"}, true); e != nil {
			t.Fatal(e)
		}
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	for _, j := range jobs {
		s.Finish(ctx, j, "sent", "")
	}
	return s
}
func incoming(id, kind string) IncomingActivity {
	return IncomingActivity{CanonicalVerified: true, ID: "https://source.example/" + id, Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: kind, Object: "https://source.example/note", Mode: "reference", Public: true, Version: time.Now()}
}
func TestLifecycleDeleteBeforeCreateIsActorScoped(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	d := incoming("delete", "Delete")
	d.Actor = "https://source.example/impostor"
	if e := s.Ingest(ctx, d); e != nil {
		t.Fatal(e)
	}
	if e := s.Ingest(ctx, incoming("create", "Create")); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 1 {
		t.Fatalf("legitimate create suppressed: %d", len(jobs))
	}
}
func TestLifecycleOriginalBytesAndPrivateErasure(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	c.Mode = "original"
	c.Signature = "rsa2017"
	c.Body = []byte(" {\"type\":\"Create\", \"signature\":{}} ")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 1 {
		t.Fatal(len(jobs))
	}
	d, e := s.Delivery(ctx, jobs[0])
	if e != nil || !bytes.Equal(c.Body, d.Body) || d.Mode != "original" {
		t.Fatal("original changed", e)
	}
	if _, e = s.Announcement(ctx, c.ID); e == nil {
		t.Fatal("raw body publicly accessible")
	}
	u := incoming("private", "Update")
	u.Public = false
	u.Version = c.Version.Add(time.Second)
	if e = s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	d, _ = s.Delivery(ctx, jobs[0])
	if len(d.Body) != 0 || d.State != "cancelled" {
		t.Fatal("private update retained raw", d.State)
	}
}
func TestLifecycleStaleUpdateAndUndoBoostIsolation(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	u := incoming("stale", "Update")
	u.Version = c.Version.Add(-time.Hour)
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"boost1", "boost2"} {
		a := incoming(id, "Announce")
		a.Actor = "https://source.example/booster"
		if e := s.Ingest(ctx, a); e != nil {
			t.Fatal(e)
		}
	}
	undo := incoming("undo", "Undo")
	undo.Actor = "https://source.example/booster"
	undo.Target = "https://source.example/boost1"
	if e := s.Ingest(ctx, undo); e != nil {
		t.Fatal(e)
	}
	var state string
	if e := s.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); e != nil || state != "public" {
		t.Fatal("undo removed original", e)
	}
	var active int
	s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Announce' AND state='active'").Scan(&active)
	if active != 1 {
		t.Fatal("boost isolation", active)
	}
	var edits int
	s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", u.ID).Scan(&edits)
	if edits != 0 {
		t.Fatal("stale update forwarded")
	}
}
func TestLifecycleUndoBeforeAnnounce(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := incoming("undo", "Undo")
	u.Target = "https://source.example/boost"
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	a := incoming("boost", "Announce")
	if e := s.Ingest(ctx, a); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 0 {
		t.Fatal("undone announce resurrected")
	}
}

func TestLifecycleOriginalExpiryRejectsRetry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("original", "Create")
	c.Mode = "original"
	c.Body = []byte(`{"type":"Create"}`)
	c.Signature = "rsa2017"
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	j := jobs[0]
	s.Finish(ctx, j, "dead", "failed")
	if _, e := s.db.Exec("UPDATE messages SET original_expires=? WHERE id=?", now()-1, c.ID); e != nil {
		t.Fatal(e)
	}
	if e := s.Retry(ctx, j.DeliveryID); e == nil {
		t.Fatal("expired original retried")
	}
	if e := s.CleanupOriginals(ctx, time.Now()); e != nil {
		t.Fatal(e)
	}
	d, _ := s.Delivery(ctx, j)
	if len(d.Body) != 0 {
		t.Fatal("expired bytes retained")
	}
}
func TestLifecycleDuplicateIDCannotChangeObject(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	c.Object = "https://source.example/other"
	if e := s.Ingest(ctx, c); e == nil {
		t.Fatal("id collision accepted")
	}
}
func TestLifecyclePreviousRecipientsAndOriginalCompletion(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	c.Mode = "original"
	c.Body = []byte(`{"type":"Create"}`)
	c.Signature = "rsa2017"
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	for _, j := range jobs {
		if e := s.Finish(ctx, j, "sent", ""); e != nil {
			t.Fatal(e)
		}
	}
	var n int
	s.db.QueryRow("SELECT length(body) FROM messages WHERE id=?", c.ID).Scan(&n)
	if n != 0 {
		t.Fatal("completed raw bytes retained")
	}
	s.db.Exec("DELETE FROM deliveries WHERE message_id=?", c.ID)
	u := incoming("update", "Update")
	u.Version = c.Version.Add(time.Second)
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	jobs, _ = s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 1 {
		t.Fatal("previous recipient lost", len(jobs))
	}
}

func TestLifecycleLegacyMigrationKeepsIdentityAndDelivery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(schema + `;INSERT INTO metadata VALUES('base_url','https://relay.example');INSERT INTO metadata VALUES('actor_key_sha256','example-fingerprint');INSERT INTO members VALUES('https://source.example/actor','source.example','https://source.example/inbox','https://source.example/follow','https://relay.example/actor','approved');INSERT INTO messages(id,kind,body,created) VALUES('https://relay.example/control','Accept',x'7b7d',1);INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES('delivery','https://relay.example/control','https://source.example/actor','https://source.example/follow','https://source.example/inbox',1,1);PRAGMA user_version=1;`)
	db.Close()
	if e != nil {
		t.Fatal(e)
	}
	s, e := Open(ctx, path, "https://relay.example")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var fingerprint string
	if e = s.db.QueryRow("SELECT value FROM metadata WHERE key='actor_key_sha256'").Scan(&fingerprint); e != nil || fingerprint != "example-fingerprint" {
		t.Fatal("identity changed", e)
	}
	var n int
	s.db.QueryRow("SELECT count(*) FROM deliveries WHERE id='delivery'").Scan(&n)
	if n != 1 {
		t.Fatal("migration lost outbox")
	}
}

func TestLifecycleCleanupExpiryAndRepeatedWithdrawal(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	d := incoming("delete1", "Delete")
	if e := s.Ingest(ctx, d); e != nil {
		t.Fatal(e)
	}
	d.ID = "https://source.example/delete2"
	if e := s.Ingest(ctx, d); e != nil {
		t.Fatal("repeated delete failed", e)
	}
	counts, e := s.AggregateLifecycle(ctx)
	if e != nil || counts["received_delete"] != 2 || counts["tombstones"] != 1 {
		t.Fatal(counts, e)
	}
}

func TestLifecycleUnknownPrivateUpdatePreventsDelayedCreate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := incoming("private", "Update")
	u.Public = false
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	if e := s.Ingest(ctx, incoming("create", "Create")); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 0 {
		t.Fatal("private object resurrected")
	}
}
func TestLifecycleMissingVersionDoesNotInventOrdering(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	c.Version = time.Time{}
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	u := incoming("update", "Update")
	u.Version = time.Unix(100, 0)
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	var n int
	s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", u.ID).Scan(&n)
	if n != 1 {
		t.Fatal("historical update incorrectly stale")
	}
	u.ID = "https://source.example/missing-time"
	u.Version = time.Time{}
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	s.db.QueryRow("SELECT count(*) FROM messages WHERE source_activity=?", u.ID).Scan(&n)
	if n != 0 {
		t.Fatal("missing version invented")
	}
}
func TestLifecycleDeadRemainsTerminalAfterWithdrawalAndExpiry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("boost", "Announce")
	c.Mode = "original"
	c.Body = []byte(`{"type":"Announce"}`)
	c.Signature = "rsa2017"
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	j := jobs[0]
	s.Finish(ctx, j, "dead", "failure")
	u := incoming("undo", "Undo")
	u.Target = c.ID
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	if e := s.CleanupOriginals(ctx, time.Now().Add(8*24*time.Hour)); e != nil {
		t.Fatal(e)
	}
	d, _ := s.Delivery(ctx, j)
	if d.State != "dead" {
		t.Fatal("terminal overwritten", d.State)
	}
	if e := s.Retry(ctx, j.DeliveryID); e == nil {
		t.Fatal("withdrawn original retried")
	}
}
func TestLifecyclePrunedReceiptStillRejectsActorCollision(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.db.Exec("DELETE FROM receipts WHERE id=?", c.ID)
	c.Actor = "https://source.example/impostor"
	if e := s.Ingest(ctx, c); e == nil {
		t.Fatal("actor collision accepted after receipt pruning")
	}
}
func TestLifecycleUndoRecipientHistorySurvivesDeliveryCleanup(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("boost", "Announce")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.db.Exec("DELETE FROM deliveries WHERE message_id IN (SELECT id FROM messages WHERE source_activity=?)", c.ID)
	s.db.Exec("DELETE FROM messages WHERE source_activity=?", c.ID)
	u := incoming("undo", "Undo")
	u.Target = c.ID
	u.Mode = "original"
	u.Body = []byte(`{"type":"Undo"}`)
	u.Signature = "rsa2017"
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 1 {
		t.Fatal("historical recipient lost", len(jobs))
	}
}

func TestLifecycleControlReachesReenrolledRecipient(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("boost", "Announce")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.db.Exec("UPDATE members SET follow_id='https://destination.example/follow-new' WHERE host='destination.example'")
	u := incoming("undo", "Undo")
	u.Target = c.ID
	u.Mode = "original"
	u.Signature = "rsa2017"
	u.Body = []byte(`{"type":"Undo"}`)
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	if len(jobs) != 2 {
		t.Fatal("control missed rejoined recipient", len(jobs))
	}
	for _, j := range jobs {
		d, _ := s.Delivery(ctx, j)
		if d.RecipientFollow != "https://destination.example/follow-new" {
			t.Fatal("old follow used")
		}
	}
}
func TestLifecycleOriginalDeleteBypassesCapacity(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	_, e := s.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<99999) INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'capacity-'||v,(SELECT id FROM messages WHERE kind='Accept' LIMIT 1),'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',1,1 FROM n`)
	if e != nil {
		t.Fatal(e)
	}
	d := incoming("delete", "Delete")
	d.Mode = "original"
	d.Signature = "rsa2017"
	d.Body = []byte(`{"type":"Delete"}`)
	if e = s.Ingest(ctx, d); e != nil {
		t.Fatal("control rejected at capacity", e)
	}
}
func TestLifecycleMetricsSurvivePrunedDeliveries(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 20)
	s.Finish(ctx, jobs[0], "dead", "failure")
	s.Retry(ctx, jobs[0].DeliveryID)
	jobs, _ = s.Batch(ctx, "pending", now(), 20)
	s.Finish(ctx, jobs[0], "sent", "")
	s.db.Exec("DELETE FROM deliveries WHERE message_id IN (SELECT id FROM messages WHERE source_activity=?)", c.ID)
	s.db.Exec("DELETE FROM delivery_events")
	counts, e := s.AggregateLifecycle(ctx)
	if e != nil || counts["sent_announce"] != 1 || counts["dead_announce"] != 1 || counts["reference_sent"] != 1 || counts["reference_dead"] != 1 {
		t.Fatal("lifecycle counters lost", counts, e)
	}
}
func TestLifecycleNewActivityUsesCurrentSourceEnrollment(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.db.Exec("UPDATE members SET follow_id='https://source.example/new-follow' WHERE host='source.example'")
	u := incoming("update", "Update")
	u.Version = c.Version.Add(time.Second)
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal("new edit incorrectly bound to old source enrollment", e)
	}
	d := incoming("delete", "Delete")
	if e := s.Ingest(ctx, d); e != nil {
		t.Fatal("historical cleanup blocked", e)
	}
}

func TestLifecycleUndoReplayAfterTargetResolution(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := incoming("undo", "Undo")
	u.Target = "https://source.example/boost"
	u.Object = ""
	u.Author = ""
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	a := incoming("boost", "Announce")
	a.Author = "https://source.example/author"
	if e := s.Ingest(ctx, a); e != nil {
		t.Fatal(e)
	}
	u.Object = a.Object
	u.Author = a.Author
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal("resolved replay rejected", e)
	}
}
func TestLifecycleUndoneBoostReferenceCannotBeFetched(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	a := incoming("boost", "Announce")
	if e := s.Ingest(ctx, a); e != nil {
		t.Fatal(e)
	}
	id := s.base + "/activities/" + Hash("reference", a.ID)
	if _, e := s.Announcement(ctx, id); e != nil {
		t.Fatal(e)
	}
	u := incoming("undo", "Undo")
	u.Target = a.ID
	if e := s.Ingest(ctx, u); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Announcement(ctx, id); e == nil {
		t.Fatal("cancelled reference publicly retrievable")
	}
}

func TestLifecycleOriginalWithoutRecipientsErasesBytes(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if e := s.Suspend(ctx, "https://destination.example/actor"); e != nil {
		t.Fatal(e)
	}
	c := incoming("create", "Create")
	c.Mode = "original"
	c.Signature = "rsa2017"
	c.Body = []byte(`{"type":"Create"}`)
	if e := s.Ingest(ctx, c); e != nil {
		t.Fatal(e)
	}
	var n int
	s.db.QueryRow("SELECT length(body) FROM messages WHERE id=?", c.ID).Scan(&n)
	if n != 0 {
		t.Fatal("raw body without retryable delivery retained")
	}
}

func TestLifecycleBoosterOptoutIsActorScoped(t *testing.T) {
	for _, mode := range []string{"reference", "original"} {
		t.Run(mode, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			author := incoming("create", "Create")
			if e := s.Ingest(ctx, author); e != nil {
				t.Fatal(e)
			}
			boost := incoming("boost", "Announce")
			boost.Actor = "https://source.example/booster"
			boost.Mode = mode
			if mode == "original" {
				boost.Signature = "rsa2017"
				boost.Body = []byte(`{"type":"Announce"}`)
			}
			if e := s.Ingest(ctx, boost); e != nil {
				t.Fatal(e)
			}
			other := incoming("other-boost", "Announce")
			other.Actor = "https://source.example/other-booster"
			if e := s.Ingest(ctx, other); e != nil {
				t.Fatal(e)
			}
			jobs, _ := s.Batch(ctx, "pending", now(), 20)
			var old Delivery
			for _, j := range jobs {
				d, _ := s.Delivery(ctx, j)
				var source string
				s.db.QueryRow("SELECT source_activity FROM messages WHERE id=(SELECT message_id FROM deliveries WHERE id=?)", j.DeliveryID).Scan(&source)
				if source == boost.ID {
					old = d
				}
			}
			if old.Job.DeliveryID == "" {
				t.Fatal("boost delivery missing")
			}
			dead := boost
			dead.ID = "https://source.example/dead-boost"
			if e := s.Ingest(ctx, dead); e != nil {
				t.Fatal(e)
			}
			jobs, _ = s.Batch(ctx, "pending", now(), 20)
			var deadDelivery Delivery
			for _, j := range jobs {
				var source string
				s.db.QueryRow("SELECT source_activity FROM messages WHERE id=(SELECT message_id FROM deliveries WHERE id=?)", j.DeliveryID).Scan(&source)
				if source == dead.ID {
					deadDelivery, _ = s.Delivery(ctx, j)
					if e := s.Finish(ctx, j, "dead", "failure"); e != nil {
						t.Fatal(e)
					}
				}
			}
			if e := s.Block(ctx, "https://source.example/block-booster", boost.Actor); e != nil {
				t.Fatal(e)
			}
			current, _ := s.Delivery(ctx, old.Job)
			if current.State != "cancelled" {
				t.Fatal("blocked boost remains queued", current.State)
			}
			if ok, e := s.Eligible(ctx, old); e != nil || ok {
				t.Fatal("old snapshot remains eligible", e)
			}
			if e := s.Retry(ctx, deadDelivery.Job.DeliveryID); e == nil {
				t.Fatal("blocked dead boost retried")
			}
			var state string
			s.db.QueryRow("SELECT state FROM objects WHERE id=?", author.Object).Scan(&state)
			if state != "public" {
				t.Fatal("blocked booster withdrew another author's object")
			}
			jobs, _ = s.Batch(ctx, "pending", now(), 20)
			active, undos := 0, 0
			for _, j := range jobs {
				d, _ := s.Delivery(ctx, j)
				if d.Kind == "Undo" {
					undos++
					continue
				}
				if ok, e := s.Eligible(ctx, d); e != nil || !ok {
					t.Fatal("unrelated work blocked", e)
				}
				active++
			}
			if active != 2 {
				t.Fatal("unrelated author/booster changed", active)
			}
			if mode == "reference" && undos != 2 {
				t.Fatal("own boost Undo missing", undos)
			}
			if mode == "original" && undos != 0 {
				t.Fatal("original boost gained relay Undo")
			}
		})
	}
}

func TestLifecycleOptoutGuardRejectsUncancelledSourceWork(t *testing.T) {
	for _, field := range []string{"actor", "author"} {
		t.Run(field, func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			c := incoming("boost", "Announce")
			c.Actor = "https://source.example/booster"
			if e := s.Ingest(ctx, c); e != nil {
				t.Fatal(e)
			}
			jobs, _ := s.Batch(ctx, "pending", now(), 20)
			d, _ := s.Delivery(ctx, jobs[0])
			actor := c.Actor
			if field == "author" {
				actor = c.Author
			}
			s.db.Exec("INSERT INTO optouts(actor,activity_id) VALUES(?,?)", actor, "https://source.example/block")
			if ok, e := s.Eligible(ctx, d); e != nil || ok {
				t.Fatal("opted out source remains eligible", e)
			}
			s.Finish(ctx, d.Job, "dead", "failure")
			if e := s.Retry(ctx, d.Job.DeliveryID); e == nil {
				t.Fatal("opted out source remains retryable")
			}
		})
	}
}
