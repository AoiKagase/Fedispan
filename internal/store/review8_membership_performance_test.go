package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestReview8MembershipScale(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW8_PERFORMANCE") != "1" {
		t.Skip("explicit performance run")
	}
	for _, kind := range []string{"gone", "undo"} {
		t.Run(kind, func(t *testing.T) {
			for _, size := range []int{10000, 100000, 1000000} {
				t.Run(fmt.Sprint(size), func(t *testing.T) {
					s, d, _ := goneFixture(t)
					ctx := context.Background()
					if _, err := s.db.Exec(`CREATE TEMP TABLE scale_ids AS WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?) SELECT i FROM n`, size); err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created,mode,object_ref,source_actor,source_follow,source_activity,activity_author,activity_version,original_expires)
 SELECT 'scale-message-'||n.i,m.kind,m.body,m.created,m.mode,m.object_ref,m.source_actor,m.source_follow,m.source_activity,m.activity_author,m.activity_version,m.original_expires
 FROM scale_ids n CROSS JOIN deliveries d CROSS JOIN messages m ON m.id=d.message_id WHERE d.id=?`, d.Job.DeliveryID); err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'scale-gone-'||n.i,'scale-message-'||n.i,d.recipient,d.recipient_follow,d.inbox,d.created,d.updated FROM scale_ids n CROSS JOIN deliveries d WHERE d.id=?`, d.Job.DeliveryID); err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					if kind == "undo" {
						var target string
						if err := s.db.QueryRow("SELECT target FROM members WHERE actor=?", d.Recipient).Scan(&target); err != nil {
							t.Fatal(err)
						}
						start = time.Now()
						if err := s.Undo(ctx, "https://destination.example/undo", d.Recipient, d.RecipientFollow, target); err != nil {
							t.Fatal(err)
						}
					} else if changed, err := s.HandleInboxGone(ctx, d); err != nil || !changed {
						t.Fatal(changed, err)
					}
					admission := time.Since(start)
					start = time.Now()
					steps := 0
					if kind == "undo" {
						replacement := Member{Actor: d.Recipient, Inbox: d.Inbox, Host: "destination.example", FollowID: "https://destination.example/new", Target: s.base + "/actor"}
						if err := s.Subscribe(ctx, replacement, false); err != nil {
							t.Fatal(err)
						}
						if err := s.Approve(ctx, replacement.Actor); err != nil {
							t.Fatal(err)
						}
					}
					for {
						var pending int
						if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations WHERE completed=0").Scan(&pending); err != nil {
							t.Fatal(err)
						}
						if pending == 0 {
							break
						}
						if err := s.AdvanceMembershipCancellations(ctx); err != nil {
							t.Fatal(err)
						}
						steps++
					}
					var pending int
					if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND recipient_follow=? AND state IN ('pending','queued')", d.Recipient, d.RecipientFollow).Scan(&pending); err != nil || pending != 0 {
						t.Fatal(pending, err)
					}
					if kind == "undo" {
						var count int
						if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE recipient=? AND recipient_follow=? AND state='pending'", d.Recipient, "https://destination.example/new").Scan(&count); err != nil || count != 1 {
							t.Fatal(count, err)
						}
					}
					t.Logf("membership_scale kind=%s rows=%d admission_ms=%.3f cleanup_ms=%.3f steps=%d remaining=%d", kind, size, float64(admission.Microseconds())/1000, float64(time.Since(start).Microseconds())/1000, steps, pending)
				})
			}
		})
	}
}
