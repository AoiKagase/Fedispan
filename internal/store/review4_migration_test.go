package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func dropReview4Schema(t *testing.T, s *Store) {
	t.Helper()
	dropReview9FixtureSchema(t, s)
	for _, name := range []string{"follow_history", "tentative_objects", "verified_objects", "verified_aliases", "legacy_alias_claims", "enqueue_retries", "reference_versions", "activity_fingerprints"} {
		if _, err := s.db.Exec("DROP TABLE " + name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("CREATE UNIQUE INDEX objects_author_atom ON objects(atom_uri) WHERE atom_uri<>''; PRAGMA user_version=11;"); err != nil {
		t.Fatal(err)
	}
}

func TestReview4V11DoesNotTrustLegacyAlias(t *testing.T) {
	s := lifecycleStore(t)
	// The fixture below constructs a pre-v15 schema, including its trigger set.
	if _, err := s.db.Exec("DROP TRIGGER IF EXISTS actor_cancellation_count"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := incoming("legacy-create", "Create")
	c.AtomURI = "tag:source.example,2026-12-10:one"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM receipts"); err != nil {
		t.Fatal(err)
	}
	dropReview4Schema(t, s)
	path, base := s.path, s.base
	s.Close()
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	author, err := restored.CanonicalAuthor(ctx, c.Object)
	if err != nil || author != "" {
		t.Fatal("legacy owner was inferred verified", author, err)
	}
	var aliases, history int
	if err = restored.db.QueryRow("SELECT count(*) FROM legacy_alias_claims").Scan(&aliases); err != nil || aliases != 1 {
		t.Fatal("legacy alias lost", aliases, err)
	}
	if err = restored.db.QueryRow("SELECT count(*) FROM follow_history").Scan(&history); err != nil || history != 2 {
		t.Fatal("legacy membership IDs lost", history, err)
	}
	other := c
	other.ID = "https://source.example/new-create"
	other.Object = "https://source.example/new-note"
	if err = restored.Ingest(ctx, other); err != nil {
		t.Fatal("unverified legacy alias reserved namespace", err)
	}
}

func TestReview4V11PreservesWithdrawnAnnounceObject(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("legacy-boost", "Announce")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Block(ctx, "https://source.example/block", c.Actor); err != nil {
		t.Fatal(err)
	}
	dropReview4Schema(t, s)
	path, base := s.path, s.base
	s.Close()
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var state string
	if err = restored.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal("migration lost permanent withdrawal", state, err)
	}
	if err = restored.UndoBlock(ctx, "https://source.example/undo-block", c.Actor, "https://source.example/block"); err != nil {
		t.Fatal(err)
	}
	c.ID = "https://source.example/new-boost"
	if err = restored.Ingest(ctx, c); !errors.Is(err, ErrForbidden) {
		t.Fatal("legacy withdrawn ownership was not quarantined", err)
	}
	if err = restored.db.QueryRow("SELECT state FROM objects WHERE id=?", c.Object).Scan(&state); err != nil || state != "withdrawn" {
		t.Fatal("withdrawn object resurrected", state, err)
	}
}

func TestReview4V11MigratesReferenceVersionBarrier(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create-v1", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	old, _ := s.Batch(ctx, "pending", now(), 10)
	boost := c
	boost.ID = "https://source.example/newer-boost"
	boost.Kind = "Announce"
	boost.Actor = "https://source.example/booster"
	boost.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 10)
	for _, j := range jobs {
		if j != old[0] {
			if err := s.Finish(ctx, j, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	dropReview4Schema(t, s)
	path, base := s.path, s.base
	s.Close()
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	d, err := restored.Delivery(ctx, old[0])
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := restored.Eligible(ctx, d); err != nil || ok {
		t.Fatal("v11 reference barrier lost", ok, err)
	}
}

func TestReview4TentativeClaimsAreBoundedAndExpire(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for i := 0; i < maxTentativeObjects; i++ {
		if _, err := s.db.Exec("INSERT INTO tentative_objects(object_ref,author,version,created) VALUES(?,?,1,?)", fmt.Sprintf("https://source.example/n/%d", i), "https://source.example/claimant", now()); err != nil {
			t.Fatal(err)
		}
	}
	u := incoming("large-claim", "Update")
	if err := s.Ingest(ctx, u); err != ErrCapacity {
		t.Fatal("unbounded tentative claims", err)
	}
	if _, err := s.db.Exec("UPDATE tentative_objects SET created=0"); err != nil {
		t.Fatal(err)
	}
	// Expiry is now bounded per ingestion/maintenance pass; drain the fixture
	// through the public maintenance operation before testing fresh admission.
	for i := 0; i < 10; i++ {
		if err := s.Cleanup(ctx, time.Now(), 30, 90, 1000); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM tentative_objects").Scan(&count); err != nil || count != 1 {
		t.Fatal("expired claims retained", count, err)
	}
	for i := 0; i < 20; i++ {
		u.ID = fmt.Sprintf("https://source.example/repeat/%d", i)
		if err := s.Ingest(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.db.QueryRow("SELECT count(*) FROM activity_sources WHERE kind='Update'").Scan(&count); err != nil || count != 0 {
		t.Fatal("tentative sources grow per Activity", count, err)
	}
}
