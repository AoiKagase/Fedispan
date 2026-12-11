package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestExpiryCleanupUsesPositiveBodyIndex(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+expiredBodyCleanupSQL, time.Now().Unix())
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
		if strings.Contains(detail, "messages_original_expiry") {
			bounded = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !bounded {
		t.Fatal("body cleanup does not use positive-body expiry index")
	}
}

func TestExpiryDeliveryCleanupLooksUpMessage(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+expiredDeliveryCleanupSQL, now(), now(), now())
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
		if strings.Contains(detail, "SEARCH d USING INDEX ") && strings.Contains(detail, "(message_id=?)") {
			bounded = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !bounded {
		t.Fatal("expiry delivery cleanup does not use message lookup")
	}
}

func seedExpiredOriginals(t *testing.T, s *Store, count int) {
	t.Helper()
	_, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
	 INSERT INTO messages(id,kind,body,created,mode,original_expires) SELECT 'expiry-'||i,'Create',x'7b7d',1,'original',1 FROM n`, count)
	if err != nil {
		t.Fatal(err)
	}
}

func TestExpiryBatchDrainsAndReportsBacklog(t *testing.T) {
	s := lifecycleStore(t)
	seedExpiredOriginals(t, s, 1001)
	ctx := context.Background()
	stats, err := s.AggregateLifecycle(ctx)
	if err != nil || stats["cleanup_due_bodies"] != 1001 || stats["cleanup_oldest_body_expiry"] != 1 {
		t.Fatal("missing backlog evidence", stats, err)
	}
	more, err := s.CleanupOriginalsBatch(ctx, time.Now())
	if err != nil || !more {
		t.Fatal("full batch not reported", more, err)
	}
	stats, err = s.AggregateLifecycle(ctx)
	if err != nil || stats["cleanup_due_bodies"] != 1 {
		t.Fatal("batch was not bounded", stats, err)
	}
	more, err = s.CleanupOriginalsBatch(ctx, time.Now())
	if err != nil || more {
		t.Fatal("drained batch reported more", more, err)
	}
	stats, err = s.AggregateLifecycle(ctx)
	if err != nil || stats["cleanup_due_bodies"] != 0 || stats["cleanup_oldest_body_expiry"] != 0 {
		t.Fatal("backlog did not drain", stats, err)
	}
}

func TestReview8ExpiryBurstPerformance(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW8_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, count := range []int{10000, 100000, 1000000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := lifecycleStore(t)
			seedExpiredOriginals(t, s, count)
			start := time.Now()
			batches := 0
			for {
				more, err := s.CleanupOriginalsBatch(context.Background(), time.Now())
				if err != nil {
					t.Fatal(err)
				}
				batches++
				if !more {
					break
				}
			}
			var remaining int
			if err := s.db.QueryRow("SELECT count(*) FROM messages WHERE mode='original' AND length(body)>0").Scan(&remaining); err != nil || remaining != 0 {
				t.Fatal(remaining, err)
			}
			t.Logf("expiry_burst rows=%d batches=%d elapsed_ms=%.3f remaining=%d", count, batches, float64(time.Since(start).Microseconds())/1000, remaining)
		})
	}
}

func TestReview8ExpiryDeliveryScale(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW8_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, count := range []int{10000, 100000, 1000000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := lifecycleStore(t)
			seedExpiredOriginals(t, s, count)
			if _, err := s.db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'expired-delivery-'||id,id,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',1,1 FROM messages WHERE id LIKE 'expiry-%'`); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			batches := 0
			for {
				more, err := s.CleanupOriginalsBatch(context.Background(), time.Now())
				if err != nil {
					t.Fatal(err)
				}
				batches++
				if !more {
					break
				}
			}
			var remaining int
			if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE state IN ('pending','queued')").Scan(&remaining); err != nil || remaining != 0 {
				t.Fatal("expired deliveries remained", remaining, err)
			}
			t.Logf("expiry_deliveries rows=%d batches=%d elapsed_ms=%.3f remaining=%d", count, batches, float64(time.Since(start).Microseconds())/1000, remaining)
		})
	}
}
