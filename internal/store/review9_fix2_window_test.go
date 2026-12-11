package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func review9Fix2Backlog(t *testing.T, s *Store, n int) {
	t.Helper()
	_, err := s.db.Exec(`UPDATE deliveries SET state='sent';
 INSERT INTO messages(id,kind,body,created) VALUES('normal','Announce',x'',0),('control','Delete',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<?1)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT printf('normal-%06d',x),'normal','https://destination.example/actor','old-follow','https://destination.example/inbox',0,0 FROM n;
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 VALUES('late-delete','control','https://destination.example/actor','old-follow','https://destination.example/inbox',0,0);`, n)
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRow("SELECT count(*) FROM deliveries WHERE message_id='normal'").Scan(&rows); err != nil || rows != n {
		t.Fatal("backlog fixture count", rows, n, err)
	}
	s.EnableEnqueueWindows()
}

func TestReview9Fix2ControlQuotaBeforeLimit(t *testing.T) {
	s := lifecycleStore(t)
	review9Fix2Backlog(t, s, 1)
	if _, err := s.db.Exec(`INSERT INTO members(actor,host,inbox,follow_id,target,state)
 VALUES('https://other.example/actor','other.example','https://other.example/inbox','new-follow','https://relay.example/actor','left');
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'early-control-'||x,'control','https://destination.example/actor','old-follow','https://destination.example/inbox',0,0 FROM n;
 INSERT INTO messages(id,kind,body,created) VALUES('reject','Reject',x'',0);
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 VALUES('old-follow-reject','reject','https://other.example/actor','old-follow','https://other.example/inbox',0,0);`); err != nil {
		t.Fatal(err)
	}
	got, err := s.PrepareEnqueue(context.Background(), now(), 3)
	if err != nil || len(got) != 3 {
		t.Fatal(got, err)
	}
	found := false
	for _, c := range got {
		found = found || c.Job.DeliveryID == "old-follow-reject"
	}
	if !found {
		t.Fatal("one control backlog monopolized LIMIT or historical Reject was hidden", got)
	}
}

func TestReview9Fix2CandidateCycleMeasurements(t *testing.T) {
	if os.Getenv("FEDISPAN_REVIEW9_PERFORMANCE") != "1" {
		t.Skip("explicit performance run required")
	}
	for _, hosts := range []int{16, 128} {
		t.Run(fmt.Sprintf("full_normal_%d", hosts), func(t *testing.T) {
			s := lifecycleStore(t)
			if _, err := s.db.Exec(`UPDATE deliveries SET state='sent';
 WITH RECURSIVE n(x) AS(VALUES(0) UNION ALL SELECT x+1 FROM n WHERE x<?)
 INSERT INTO members(actor,host,inbox,follow_id,target,state)
 SELECT 'https://stopped-'||x||'.example/actor','stopped-'||x||'.example','https://stopped-'||x||'.example/inbox','old','https://relay.example/actor','approved' FROM n;
 INSERT INTO messages(id,kind,body,created) VALUES('normal','Announce',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<50000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'n-'||x,'normal','https://stopped-'||((x-1)%?1)||'.example/actor','old','https://stopped-'||((x-1)%?1)||'.example/inbox',0,0 FROM n;
 WITH ranked AS(SELECT d.*,row_number() OVER(PARTITION BY recipient ORDER BY rowid) n FROM deliveries d WHERE message_id='normal')
 INSERT INTO enqueue_reservations SELECT id,generation,1,substr(inbox,9,instr(substr(inbox,9),'/')-1),0,'held',0,0,'' FROM ranked WHERE n<=4;
 UPDATE deliveries SET state='queued' WHERE id IN(SELECT delivery_id FROM enqueue_reservations);`, hosts); err != nil {
				t.Fatal(err)
			}
			s.EnableEnqueueWindows()
			started := time.Now()
			for i := 0; i < 20; i++ {
				if got, err := s.PrepareEnqueue(context.Background(), now(), 64); err != nil || len(got) != 0 {
					t.Fatal(got, err)
				}
			}
			t.Logf("full_normal hosts=%d rows=50000 cycle_mean_ms=%.3f", hosts, float64(time.Since(started).Microseconds())/20000)
		})
	}
	t.Run("terminal_control_100000", func(t *testing.T) {
		s := lifecycleStore(t)
		review9Fix2Backlog(t, s, 10)
		if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100000)
 INSERT INTO messages(id,kind,body,created) SELECT 'history-'||x,'Delete',x'',0 FROM n;
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated)
 SELECT id,id,'https://destination.example/actor','old','https://destination.example/inbox','sent',0,0 FROM messages WHERE id LIKE 'history-%';`); err != nil {
			t.Fatal(err)
		}
		for _, due := range []bool{true, false} {
			started := time.Now()
			for i := 0; i < 10; i++ {
				if due {
					s.enqueueControlChecked = time.Time{}
				}
				if _, err := s.PrepareEnqueue(context.Background(), now(), 64); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("control_history rows=100000 due=%t cycle_mean_ms=%.3f", due, float64(time.Since(started).Microseconds())/10000)
		}
	})
}

func TestReview9Fix2IndependentWindowsAndControlThrottle(t *testing.T) {
	for _, fullControl := range []bool{false, true} {
		t.Run(fmt.Sprintf("control_full_%t", fullControl), func(t *testing.T) {
			s := lifecycleStore(t)
			review9Fix2Backlog(t, s, 20)
			ctx := context.Background()
			if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<5)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'control-'||x,'control','https://destination.example/actor','old-follow','https://destination.example/inbox',0,0 FROM n;`); err != nil {
				t.Fatal(err)
			}
			first, err := s.PrepareEnqueue(ctx, now(), 64)
			if err != nil || len(first) != 6 {
				t.Fatal(first, err)
			}
			for _, c := range first {
				if err := s.AcknowledgeEnqueue(ctx, c.Job, c.Token); err != nil {
					t.Fatal(err)
				}
				if c.control != fullControl {
					if err := s.Finish(ctx, c.Job, "sent", ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			s.enqueueControlChecked = time.Now().Add(-time.Second)
			second, err := s.PrepareEnqueue(ctx, now(), 64)
			want := 2
			if fullControl {
				want = 4
			}
			if err != nil || len(second) != want {
				t.Fatal(second, err)
			}
			for _, c := range second {
				if c.control == fullControl {
					t.Fatal("full class selected", c)
				}
				if err := s.AcknowledgeEnqueue(ctx, c.Job, c.Token); err != nil {
					t.Fatal(err)
				}
				if err := s.Finish(ctx, c.Job, "sent", ""); err != nil {
					t.Fatal(err)
				}
			}
			if !fullControl {
				third, err := s.PrepareEnqueue(ctx, now(), 64)
				if err != nil || len(third) != 0 {
					t.Fatal("control history rescanned within one second", third, err)
				}
				s.enqueueControlChecked = time.Now().Add(-time.Second)
				third, err = s.PrepareEnqueue(ctx, now(), 64)
				if err != nil || len(third) != 2 {
					t.Fatal("control scan did not resume", third, err)
				}
			}
		})
	}
}

func TestReview9Fix2DeleteBehindTenThousand(t *testing.T) {
	s := lifecycleStore(t)
	review9Fix2Backlog(t, s, 10000)
	got, err := s.PrepareEnqueue(context.Background(), now(), 64)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0].Job.DeliveryID != "late-delete" {
		t.Fatalf("first cycle must select Delete and four ordinary rows: %v", got)
	}
}

func TestReview9Fix2OrdinaryRestartsAtFirstAvailable(t *testing.T) {
	s := lifecycleStore(t)
	review9Fix2Backlog(t, s, 40)
	ctx := context.Background()
	first, err := s.PrepareEnqueue(ctx, now(), 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range first {
		if err := s.AcknowledgeEnqueue(ctx, c.Job, c.Token); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range first {
		if c.Job.DeliveryID == "normal-000001" {
			if err := s.Finish(ctx, c.Job, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := s.PrepareEnqueue(ctx, now(), 64)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Job.DeliveryID != fmt.Sprintf("normal-%06d", 5) {
		t.Fatalf("skipped ordinary rows after releasing one slot: %v", got)
	}
}
