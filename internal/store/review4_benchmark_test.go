package store

import (
	"context"
	"database/sql"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"testing"
)

// Synthetic public fixtures contain no real posts, users or infrastructure.
func BenchmarkReview4Ledger(b *testing.B) {
	for _, size := range []int{10000, 100000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s := lifecycleStore(b)
			ctx := context.Background()
			if _, err := s.db.ExecContext(ctx, `CREATE TEMP TABLE fixture_ids AS WITH RECURSIVE ids(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM ids WHERE x<?) SELECT x FROM ids`, size); err != nil {
				b.Fatal(err)
			}
			err := s.tx(ctx, func(t *sql.Tx) error {
				for _, query := range []string{
					`INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen) SELECT 'https://source.example/n/'||x,'https://source.example/alice','https://source.example/actor','https://source.example/follow','public',unixepoch(),100,1 FROM fixture_ids`,
					`INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) SELECT 'https://source.example/a/'||x,'https://source.example/alice','Create','https://source.example/n/'||x,'https://source.example/alice','','original','fixture','active',100,unixepoch(),'https://source.example/actor','https://source.example/follow' FROM fixture_ids`,
					`INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_version,activity_author) SELECT 'https://relay.example/m/'||x,'Create',x'7b7d','https://source.example/actor','https://source.example/follow','https://source.example/n/'||x,unixepoch(),'original','https://source.example/a/'||x,unixepoch()+86400,100,'https://source.example/alice' FROM fixture_ids`,
					`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT printf('%064x',x),'https://relay.example/m/'||x,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM fixture_ids`,
				} {
					if _, err := t.ExecContext(ctx, query); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}
			if _, err = s.db.ExecContext(ctx, "DROP TABLE fixture_ids"); err != nil {
				b.Fatal(err)
			}
			j := jobqueue.Job{DeliveryID: fmt.Sprintf("%064x", 1)}
			d, err := s.Delivery(ctx, j)
			if err != nil {
				b.Fatal(err)
			}
			b.Run("Batch", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					jobs, err := s.Batch(ctx, "pending", now(), 64)
					if err != nil || len(jobs) != 64 {
						b.Fatal(len(jobs), err)
					}
				}
			})
			b.Run("Eligible", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if ok, err := s.Eligible(ctx, d); err != nil || !ok {
						b.Fatal(ok, err)
					}
				}
			})
			b.Run("BeginAttempt", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if ok, err := s.BeginAttempt(ctx, j); err != nil || !ok {
						b.Fatal(ok, err)
					}
				}
			})
		})
	}
}
