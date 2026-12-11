package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

func TestReview9UpdateAfterSourceDeparture(t *testing.T) {
	for _, objectType := range []string{"Note", "Question"} {
		for _, route := range []string{"rejoin", "other_source"} {
			for _, evidence := range []string{"unattempted", "opportunities", "attempted_failure", "unknown", "sent"} {
				t.Run(objectType+"/"+route+"/"+evidence, func(t *testing.T) {
					s := lifecycleStore(t)
					ctx := context.Background()
					makeActivity := func(id, kind string) IncomingActivity {
						if objectType == "Question" {
							votes := []int{0, 0}
							if kind == "Update" {
								votes[0] = 1
							}
							return pollIncoming(t, id, kind, votes, false)
						}
						c := incoming(id, kind)
						c.Version = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
						if kind == "Update" {
							c.Version = c.Version.Add(time.Second)
						}
						c.Fingerprint = "fixture-content-" + kind
						c.Mode, c.Signature = "original", "fixture"
						c.Body = []byte(`{"type":"` + kind + `"}`)
						return c
					}
					create := makeActivity("review9-create", "Create")
					if err := s.Ingest(ctx, create); err != nil {
						t.Fatal(err)
					}
					jobs, err := s.Batch(ctx, "pending", now(), 20)
					if err != nil || len(jobs) != 1 {
						t.Fatal("Create delivery", len(jobs), err)
					}
					if err := s.Finish(ctx, jobs[0], "sent", ""); err != nil {
						t.Fatal(err)
					}
					var old jobqueue.Job
					count := 1
					if evidence == "opportunities" {
						count = 3
					}
					for n := 0; n < count; n++ {
						update := makeActivity(fmt.Sprintf("review9-old-%d", n), "Update")
						if err := s.Ingest(ctx, update); err != nil {
							t.Fatal(err)
						}
						jobs, err = s.Batch(ctx, "pending", now(), 20)
						if err != nil || len(jobs) != 1 {
							t.Fatal("old Update delivery", n, len(jobs), err)
						}
						old = jobs[0]
						if evidence == "unknown" || evidence == "attempted_failure" {
							if ok, err := s.BeginAttempt(ctx, old); err != nil || !ok {
								t.Fatal("old HTTP attempt", ok, err)
							}
						}
						if evidence == "opportunities" || evidence == "attempted_failure" || evidence == "sent" {
							state := "dead"
							if evidence == "sent" {
								state = "sent"
							}
							if err := s.Finish(ctx, old, state, "fixture"); err != nil {
								t.Fatal(err)
							}
						}
					}
					// Select staging without adding artificial Update opportunities.
					for n := 0; n < 65; n++ {
						if _, err := s.db.Exec("INSERT INTO messages(id,kind,body,created) VALUES(?,'Accept',x'',?)", fmt.Sprintf("review9-padding-%d", n), now()); err != nil {
							t.Fatal(err)
						}
					}
					if err := s.Undo(ctx, "https://source.example/unfollow", "https://source.example/actor", "https://source.example/follow", "https://relay.example/actor"); err != nil {
						t.Fatal(err)
					}
					var tasks int
					if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed=0").Scan(&tasks); err != nil || tasks != 1 {
						t.Fatal("cancellation must remain unexpanded", tasks, err)
					}
					host, follow := "source.example", "https://source.example/new-follow"
					if route == "other_source" {
						host, follow = "forwarder.example", "https://forwarder.example/follow"
					}
					member := Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: follow, Target: "https://relay.example/actor"}
					if err := s.Subscribe(ctx, member, false); err != nil {
						t.Fatal(err)
					}
					if err := s.Approve(ctx, member.Actor); err != nil {
						t.Fatal(err)
					}
					update := makeActivity("review9-new", "Update")
					update.Host = host
					if err := s.Ingest(ctx, update); err != nil {
						t.Fatal(err)
					}
					want := 1
					if evidence == "sent" || evidence == "unknown" || evidence == "attempted_failure" {
						want = 0
					}
					check := func() {
						t.Helper()
						var got int
						if err := s.db.QueryRow(`SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=? AND d.recipient='https://destination.example/actor' AND d.state IN ('pending','queued')`, update.ID).Scan(&got); err != nil || got != want {
							t.Fatalf("new Update deliveries=%d want=%d: %v", got, want, err)
						}
					}
					check()
					if evidence == "unattempted" || evidence == "unknown" {
						d, err := s.Delivery(ctx, old)
						if err != nil {
							t.Fatal(err)
						}
						if ok, err := s.Eligible(ctx, d); err != nil || ok {
							t.Fatal("departed source delivery revived", ok, err)
						}
					}
					drainMembershipTasks(t, s)
					check()
					// Physical source cancellation must not erase deduplication
					// evidence, including successful and ambiguous old attempts.
					later := makeActivity("review9-after-cleanup", "Update")
					later.Host = host
					if err := s.Ingest(ctx, later); err != nil {
						t.Fatal(err)
					}
					var repeated int
					if err := s.db.QueryRow(`SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.source_activity=? AND d.recipient='https://destination.example/actor'`, later.ID).Scan(&repeated); err != nil || repeated != 0 {
						t.Fatal("physical cleanup lost deduplication evidence", repeated, err)
					}
				})
			}
		}
	}
}
