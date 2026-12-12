package store

import (
	"fmt"
	"testing"
	"time"
)

func review14Posts(t *testing.T, s *Store, n int) {
	t.Helper()
	for i := range n {
		c := incoming(fmt.Sprintf("post-%d", i), "Create")
		c.Object = c.ID + "-note"
		if err := s.Ingest(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
}
func TestReview14Mixed(t *testing.T) {
	s := lifecycleStore(t)
	ctx := t.Context()
	s.EnableEnqueueWindows()
	if _, err := s.db.Exec("INSERT INTO messages(id,kind,body,created) VALUES('control','Undo',x'',unixepoch())"); err != nil {
		t.Fatal(err)
	}
	oldest := map[bool]time.Duration{}
	// Keep three older entries per class while new pairs arrive.
	var admitted []time.Time
	for n := range 15 {
		admitted = append(admitted, time.Now())
		c := incoming(fmt.Sprintf("mixed-%d", n), "Create")
		c.Object = c.ID + "-note"
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,'control','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch())`, fmt.Sprint(n)); err != nil {
			t.Fatal(err)
		}
		if n < 3 {
			continue
		}
		start := admitted[n-3]
		// Simulate the next control scan tick without sleeping.
		s.enqueueControlChecked = time.Time{}
		page, err := s.PrepareEnqueue(ctx, now(), 2)
		if err != nil || len(page) != 2 || !page[0].control || page[1].control {
			t.Fatal("mixed cycle", n, len(page), err)
		}
		for _, item := range page {
			if item.control && item.Job.DeliveryID != fmt.Sprint(n-3) {
				t.Fatal("control overtaken")
			}
			var first string
			if err := s.db.QueryRow(`SELECT d.id FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state='pending' AND (m.kind='Undo')=? ORDER BY d.rowid LIMIT 1`, item.control).Scan(&first); err != nil || first != item.Job.DeliveryID {
				t.Fatal("oldest pending skipped", err)
			}
			oldest[item.control] = max(oldest[item.control], time.Since(start))
			if err := s.Finish(ctx, item.Job, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Log("maximum cycle wait control/normal", oldest[true], oldest[false])
}
func TestReview14ActorBacklog(t *testing.T) {
	s, c := stagedActorFixture(t)
	review14Posts(t, s, 256)
	d := stagedDelete(t, s, c)
	d.Mode, d.Public, d.Signature = "original", true, "fixture-signature"
	d.Body = []byte(`{"type":"Delete"}`)
	if err := s.Ingest(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE messages SET original_expires=1 WHERE id=?", d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	b := incoming("later", "Create")
	b.Actor = "https://source.example/bob"
	b.Author = b.Actor
	b.Object = b.ID + "-note"
	if err := s.Ingest(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	stagedDelete(t, s, b)
	start := time.Now()
	for i := 1; i <= 4; i++ {
		if err := s.AdvanceActorDeletions(t.Context(), 16); err != nil {
			t.Fatal(err)
		}
		var touched int
		if err := s.db.QueryRow("SELECT touched FROM actor_cancellations WHERE actor=?", b.Actor).Scan(&touched); err != nil {
			t.Fatal(err)
		}
		if touched != 0 {
			t.Log("later first step", i, time.Since(start))
			break
		}
		if i == 4 {
			t.Fatal("starved")
		}
	}
	drainActorDeletions(t, s)
	var n, expired int
	if err := s.db.QueryRow("SELECT count(DISTINCT actor),sum(expired_recipients) FROM actor_cancellations WHERE completed<>0").Scan(&n, &expired); err != nil || n != 2 || expired != 1 {
		t.Fatal(n, expired, err)
	}
	t.Log("both complete", time.Since(start))
}
func TestReview14UndoAdmission(t *testing.T) {
	s := lifecycleStore(t)
	ctx := t.Context()
	if err := s.Subscribe(ctx, Member{Actor: "https://other.example/actor", Host: "other.example", Inbox: "https://other.example/inbox", FollowID: "https://other.example/follow", Target: s.base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	finishFixtureAccepts(t, s)
	review14Posts(t, s, 256)
	if err := s.Undo(ctx, "https://source.example/undo-follow", "https://source.example/actor", "https://source.example/follow", s.base+"/actor"); err != nil {
		t.Fatal(err)
	}
	var longest time.Duration
	for i := range 100 {
		result := make(chan error, 1)
		go func() { result <- s.AdvanceMembershipCancellations(ctx) }()
		a := incoming(fmt.Sprintf("other-%d", i), "Create")
		a.Actor = "https://other.example/user"
		a.Author = a.Actor
		a.Host = "other.example"
		a.ID = fmt.Sprintf("https://other.example/post-%d", i)
		a.Object = a.ID + "-note"
		start := time.Now()
		err := s.Ingest(ctx, a)
		longest = max(longest, time.Since(start))
		if stepErr := <-result; err != nil || stepErr != nil {
			t.Fatal(err, stepErr)
		}
		var complete int
		if err := s.db.QueryRow("SELECT completed FROM membership_cancellations").Scan(&complete); err != nil {
			t.Fatal(err)
		}
		if complete != 0 {
			t.Log("steps", i+1, "maximum admission", longest)
			break
		}
		if i == 99 {
			t.Fatal("unfinished")
		}
	}
	var total, unique, peers int
	if err := s.db.QueryRow(`SELECT count(*),count(DISTINCT message_id),count(DISTINCT recipient) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.state='pending'`).Scan(&total, &unique, &peers); err != nil || total != 512 || unique != 256 || peers != 2 {
		t.Fatal(total, unique, peers, err)
	}
	var invalid int
	if err := s.db.QueryRow(`SELECT count(*) FROM (SELECT message_id FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' GROUP BY message_id HAVING count(*)<>2 OR count(DISTINCT recipient)<>2)`).Scan(&invalid); err != nil || invalid != 0 {
		t.Fatal(invalid, err)
	}
}

func TestReview14ControlOnly(t *testing.T) {
	s := lifecycleStore(t)
	s.EnableEnqueueWindows()
	if _, err := s.db.Exec(`INSERT INTO messages(id,kind,body,created) VALUES('only','Undo',x'',0);
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'only-'||n,'only',actor,follow_id,inbox,0,0 FROM members CROSS JOIN (SELECT 1 AS n UNION ALL SELECT 2) WHERE host='destination.example'`); err != nil {
		t.Fatal(err)
	}
	page, err := s.PrepareEnqueue(t.Context(), now(), 2)
	if err != nil || len(page) != 2 || !page[0].control || !page[1].control {
		t.Fatal("unused control slot", len(page), err)
	}
}
