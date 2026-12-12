package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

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
