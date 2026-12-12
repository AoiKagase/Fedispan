package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// Admission excludes fixture creation and physical cleanup. Cleanup includes
// original Delete audience expansion and, for references, our Undo deliveries.
func BenchmarkActorDeleteStaged(b *testing.B) {
	for _, fixture := range []struct {
		size      int
		reference bool
	}{{1000000, false}, {1000000, true}} {
		name := fmt.Sprintf("%d_original", fixture.size)
		if fixture.reference {
			name = fmt.Sprintf("%d_reference", fixture.size)
		}
		b.Run(name, func(b *testing.B) {
			b.StopTimer()
			var acceptance, cleanup time.Duration
			var batches int
			for iteration := 0; iteration < b.N; iteration++ {
				s := lifecycleStore(b)
				ctx := context.Background()
				err := s.tx(ctx, func(t *sql.Tx) error {
					if _, err := t.ExecContext(ctx, `CREATE TEMP TABLE fixture_ids AS WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<?) SELECT v FROM n`, fixture.size); err != nil {
						return err
					}
					for _, q := range []string{
						`INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen) SELECT 'https://source.example/n/'||v,'https://source.example/alice','https://source.example/actor','https://source.example/follow','public',unixepoch(),100,1 FROM fixture_ids`,
						`INSERT INTO verified_objects SELECT id,author FROM objects`,
						`INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) SELECT 'https://source.example/a/'||v,'https://source.example/alice','Create','https://source.example/n/'||v,'https://source.example/alice','','original','fixture','active',100,unixepoch(),'https://source.example/actor','https://source.example/follow' FROM fixture_ids`,
						`INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_version,activity_author) SELECT 'https://relay.example/m/'||v,'Create',x'7b7d','https://source.example/actor','https://source.example/follow','https://source.example/n/'||v,unixepoch(),'original','https://source.example/a/'||v,unixepoch()+86400,100,'https://source.example/alice' FROM fixture_ids`,
						`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'delivery-'||v,'https://relay.example/m/'||v,'https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch() FROM fixture_ids`,
						`INSERT INTO lifecycle_recipients SELECT object_ref,'https://destination.example/actor','https://destination.example/follow' FROM verified_objects`,
						`INSERT INTO activity_recipients SELECT id,'https://destination.example/actor' FROM activity_sources`,
					} {
						if _, err := t.ExecContext(ctx, q); err != nil {
							return err
						}
					}
					if fixture.reference {
						// Exercise the full candidate cap while only one peer
						// has historical audience for each reference.
						for i := 0; i < 1022; i++ {
							host := fmt.Sprintf("candidate-%d.example", i)
							if _, err := t.ExecContext(ctx, "INSERT INTO members(actor,host,inbox,follow_id,target,state) VALUES(?,?,?,?,?,'approved')", "https://"+host+"/actor", host, "https://"+host+"/inbox", "https://"+host+"/follow", s.base+"/actor"); err != nil {
								return err
							}
						}
						_, err := t.ExecContext(ctx, `UPDATE messages SET kind='Announce',mode='reference',body=CAST(json_object('@context','https://www.w3.org/ns/activitystreams','id',id,'type','Announce','actor','https://relay.example/actor','object',object_ref,'to',json_array('https://www.w3.org/ns/activitystreams#Public')) AS BLOB) WHERE source_activity<>''`)
						return err
					}
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
				d := incoming("actor-delete-measured", "Delete")
				d.Object = d.Actor
				d.Mode = "original"
				d.Signature = "fixture"
				d.Body = []byte(`{"type":"Delete"}`)
				if fixture.reference {
					d.Actor, d.Author, d.Object = "https://source.example/actor", "https://source.example/actor", "https://source.example/actor"
				} else {
					// Include the departed source's historical-control check.
					if _, err = s.db.Exec("UPDATE members SET state='left' WHERE host='source.example'"); err != nil {
						b.Fatal(err)
					}
				}
				b.StartTimer()
				start := time.Now()
				err = s.Ingest(ctx, d)
				acceptance += time.Since(start)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				start = time.Now()
				for {
					var pending bool
					if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM actor_cancellations WHERE completed=0)").Scan(&pending); err != nil {
						b.Fatal(err)
					}
					if !pending {
						break
					}
					if err = s.AdvanceActorDeletions(ctx, 128); err != nil {
						b.Fatal(err)
					}
					batches++
				}
				cleanup += time.Since(start)
				var n int
				if err = s.db.QueryRow("SELECT count(*) FROM deliveries WHERE id LIKE 'delivery-%' AND state IN ('pending','queued')").Scan(&n); err != nil || n != 0 {
					b.Fatal("uncancelled deliveries", n, err)
				}
				if fixture.reference {
					if err = s.db.QueryRow("SELECT count(*) FROM messages WHERE kind='Undo'").Scan(&n); err != nil || n != fixture.size {
						b.Fatal("Undo count", n, err)
					}
				}
				wantDeleteAudience := 1
				if fixture.reference {
					wantDeleteAudience = 0
				}
				if err = s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id=?", d.ID).Scan(&n); err != nil || n != wantDeleteAudience {
					b.Fatal("Delete audience count", n, err)
				}
				if err = s.Close(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(acceptance.Microseconds())/1000/float64(b.N), "acceptance_ms")
			b.ReportMetric(float64(cleanup.Microseconds())/1000/float64(b.N), "cleanup_ms")
			b.ReportMetric(float64(batches)/float64(b.N), "batches")
		})
	}
}
