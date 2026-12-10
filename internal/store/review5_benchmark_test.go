package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

func BenchmarkReview5Cancellation(b *testing.B) {
	for _, size := range []int{10000, 100000, 1000000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			for _, kind := range []string{"ActorDelete", "Suspend", "Unfollow", "Block", "InboxGone"} {
				b.Run(kind, func(b *testing.B) {
					for n := 0; n < b.N; n++ {
						b.StopTimer()
						s := lifecycleStore(b)
						ctx := context.Background()
						err := s.tx(ctx, func(t *sql.Tx) error {
							if _, e := t.ExecContext(ctx, `CREATE TEMP TABLE fixture_ids AS WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<?) SELECT v FROM n`, size); e != nil {
								return e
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
								if _, e := t.ExecContext(ctx, q); e != nil {
									return e
								}
							}
							return nil
						})
						if err != nil {
							b.Fatal(err)
						}
						b.StartTimer()
						switch kind {
						case "ActorDelete":
							d := incoming("actor-delete", "Delete")
							d.Object = d.Actor
							err = s.Ingest(ctx, d)
						case "Suspend":
							err = s.Suspend(ctx, "https://source.example/actor")
						case "Unfollow":
							err = s.Undo(ctx, "https://source.example/unfollow", "https://source.example/actor", "https://source.example/follow", s.base+"/actor")
						case "Block":
							err = s.Block(ctx, "https://source.example/block", "https://source.example/actor")
						case "InboxGone":
							jobs, e := s.Batch(ctx, "pending", now(), 1)
							if e != nil {
								b.Fatal(e)
							}
							d, e := s.Delivery(ctx, jobs[0])
							if e != nil {
								b.Fatal(e)
							}
							var changed bool
							changed, err = s.HandleInboxGone(ctx, d)
							if err == nil && !changed {
								b.Fatal("410 did not change enrollment")
							}
						}
						// This historical benchmark measures full local cancellation,
						// including the staged tail rather than acceptance alone.
						if kind == "ActorDelete" && err == nil {
							for {
								var pending bool
								if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM actor_cancellations WHERE completed=0)").Scan(&pending); err != nil || !pending {
									break
								}
								if err = s.AdvanceActorDeletions(ctx, 128); err != nil {
									break
								}
							}
						}
						b.StopTimer()
						if err != nil {
							b.Fatal(err)
						}
						var remaining int
						if err = s.db.QueryRow("SELECT count(*) FROM deliveries WHERE state IN ('pending','queued') AND id LIKE 'delivery-%'").Scan(&remaining); err != nil || remaining != 0 {
							b.Fatal("uncancelled work", remaining, err)
						}
						if err = s.Close(); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
