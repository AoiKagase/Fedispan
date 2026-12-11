package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// Measures the real eligibility predicate on synthetic, verified public rows.
// This excludes HTTP, cryptographic verification, Redis and remote effects.
func BenchmarkReview6ProxyLedger(b *testing.B) {
	for _, size := range []int{10000, 100000, 1000000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s := lifecycleStore(b)
			ctx := context.Background()
			err := s.tx(ctx, func(tx *sql.Tx) error {
				for i, q := range []string{
					`CREATE TEMP TABLE fixture_ids AS WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<?) SELECT v FROM n`,
					`INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen) SELECT 'https://source.example/n/'||v,'https://source.example/alice','https://source.example/actor','https://source.example/follow','public',unixepoch(),100,1 FROM fixture_ids`,
					`INSERT INTO verified_objects SELECT id,author FROM objects`,
					`INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) SELECT 'https://source.example/a/'||v,'https://source.example/alice','Create','https://source.example/n/'||v,'https://source.example/alice','','original','fixture','active',100,unixepoch(),'https://source.example/actor','https://source.example/follow' FROM fixture_ids`,
					`INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_version,activity_author) SELECT 'https://relay.example/m/'||v,'Create',x'7b7d','https://source.example/actor','https://source.example/follow','https://source.example/n/'||v,unixepoch(),'original','https://source.example/a/'||v,unixepoch()+86400,100,'https://source.example/alice' FROM fixture_ids`,
					`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'delivery-'||v,'https://relay.example/m/'||v,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM fixture_ids`,
				} {
					var args []any
					if i == 0 {
						args = []any{size}
					}
					if _, err := tx.ExecContext(ctx, q, args...); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}
			allowed := []string{"source.example", "destination.example"}
			rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+eligibleOutstandingSQL, `["source.example","destination.example"]`, `["source.example","destination.example"]`)
			if err != nil {
				b.Fatal(err)
			}
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
					b.Fatal(err)
				}
				b.Logf("plan: %s", detail)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				n, err := s.CountEligibleOutstanding(ctx, allowed)
				if err != nil || n != size {
					b.Fatalf("eligible rows=%d want=%d error=%v", n, size, err)
				}
			}
			b.StopTimer()
			for _, file := range []struct{ suffix, metric string }{{"", "db_bytes"}, {"-wal", "wal_bytes"}, {"-shm", "shm_bytes"}} {
				info, err := os.Stat(s.path + file.suffix)
				if err != nil && !os.IsNotExist(err) {
					b.Fatal(err)
				}
				if err == nil {
					b.ReportMetric(float64(info.Size()), file.metric)
				}
			}
			limited, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			start := time.Now()
			_, err = s.CountEligibleOutstanding(limited, allowed)
			deadlineErr := limited.Err()
			cancel()
			b.ReportMetric(float64(time.Since(start).Milliseconds()), "bounded_query_ms")
			if err != nil && deadlineErr == nil {
				b.Fatal(err)
			}
			if err = s.Ping(ctx); err != nil {
				b.Fatal("query cancellation did not release ledger", err)
			}
		})
	}
}
