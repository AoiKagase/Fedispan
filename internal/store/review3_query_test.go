package store

import (
	"context"
	"strings"
	"testing"
)

func TestReview3VersionQueryUsesIndex(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT 1 FROM delivery_versions WHERE object_ref=? AND author=? AND recipient=? AND version>?`, "object", "author", "recipient", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	indexed := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		indexed = indexed || strings.Contains(detail, "delivery_versions_recipient")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !indexed {
		t.Fatal("version barrier scans delivery history")
	}
}

func BenchmarkReview3Eligibility(b *testing.B) {
	s := lifecycleStore(b)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		b.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		b.Fatal(jobs, err)
	}
	d, err := s.Delivery(ctx, jobs[0])
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Read", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if ok, err := s.Eligible(ctx, d); err != nil || !ok {
				b.Fatal(ok, err)
			}
		}
	})
	b.Run("RetryAttemptCommit", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if ok, err := s.BeginAttempt(ctx, d.Job); err != nil || !ok {
				b.Fatal(ok, err)
			}
		}
	})
}
