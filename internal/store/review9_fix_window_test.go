package store

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
)

func TestReview9FixFullWindowDoesNotWrite(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	jobs := review9WindowJobs(t, s, 6)
	s.EnableEnqueueWindows()
	for _, j := range jobs[:4] {
		if _, ok, err := s.ReserveEnqueue(ctx, j); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	var before, after int
	if err := s.db.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.ReserveEnqueue(ctx, jobs[4]); err != nil || ok {
		t.Fatal(ok, err)
	}
	if err := s.db.QueryRow("SELECT total_changes()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("full destination wrote %d rows", after-before)
	}
}

func TestReview9FixDormantMembersDoNotConsumeCycleBudget(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	review9WindowJobs(t, s, 2)
	s.EnableEnqueueWindows()
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<100000)
 INSERT INTO members(actor,host,inbox,follow_id,target,state) SELECT 'https://inactive-'||x||'.example/actor','inactive-'||x||'.example','https://inactive-'||x||'.example/inbox','old-follow','https://relay.example/actor','left' FROM n;`); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	candidates, err := s.PrepareEnqueue(ctx, now(), 64)
	runtime.ReadMemStats(&after)
	if err != nil || len(candidates) != 2 {
		t.Fatal(candidates, err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 2<<20 {
		t.Fatalf("dormant membership history allocated %d bytes in one cycle", allocated)
	} else {
		t.Log("cycle allocation bytes", allocated)
	}
}

func TestReview9FixDestinationSeekPlan(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+windowDestinationSQL, "")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var a, b, c int
		var detail string
		if err := rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
		t.Log(detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "SEARCH d USING INDEX deliveries_pending_recipient") || strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN r") {
		t.Fatal("destination seek lost bounded index traversal", plan)
	}
}

func TestReview9FixBatchDoesNotClusterWholeDestinationWindow(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for n := 0; n < 15; n++ {
		host := fmt.Sprintf("parallel-%02d.example", n)
		if err := s.Subscribe(ctx, Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: s.base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("UPDATE deliveries SET state='sent'"); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		c := incoming(fmt.Sprintf("parallel-%d", n), "Create")
		c.Object = fmt.Sprintf("https://source.example/parallel-%d", n)
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	s.EnableEnqueueWindows()
	candidates, err := s.PrepareEnqueue(ctx, now(), 128)
	if err != nil || len(candidates) != 64 {
		t.Fatal(len(candidates), err)
	}
	previous := ""
	run, maxRun := 0, 0
	firstRound := map[string]bool{}
	for i, c := range candidates {
		var recipient string
		if err := s.db.QueryRow("SELECT recipient FROM deliveries WHERE id=?", c.Job.DeliveryID).Scan(&recipient); err != nil {
			t.Fatal(err)
		}
		if i < 16 {
			if firstRound[recipient] {
				t.Fatal("first round repeats a destination", i)
			}
			firstRound[recipient] = true
		}
		if recipient == previous {
			run++
		} else {
			previous = recipient
			run = 1
		}
		maxRun = max(maxRun, run)
	}
	if maxRun >= 4 {
		t.Fatal("entire destination window clustered ahead of other hosts", maxRun)
	}
	t.Log("maximum same-destination run", maxRun)
}

func TestReview9FixQueuedRetryPrefixCannotHideNewPending(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	j := review9WindowJobs(t, s, 1)[0]
	if _, err := s.db.Exec(`UPDATE deliveries SET state='queued';
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<10000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated)
 SELECT 'queued-prefix-'||x,d.message_id,d.recipient,d.recipient_follow,d.inbox,'queued',d.created,d.updated FROM n CROSS JOIN deliveries d WHERE d.id=?;
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,state,created,updated)
 SELECT 'pending-after-prefix',d.message_id,d.recipient,d.recipient_follow,d.inbox,'pending',d.created,d.updated FROM deliveries d WHERE d.id=?;`, j.DeliveryID, j.DeliveryID); err != nil {
		t.Fatal(err)
	}
	s.EnableEnqueueWindows()
	candidates, err := s.PrepareEnqueue(ctx, now(), 64)
	if err != nil || len(candidates) != 1 || candidates[0].Job.DeliveryID != "pending-after-prefix" {
		t.Fatal("queued retry prefix hid new pending", len(candidates), err)
	}
}

func TestReview9FixWindowCandidatesPlan(t *testing.T) {
	s := lifecycleStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+windowCandidatesSQL, "https://destination.example/actor", now(), now(), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c int
		var detail string
		if err := rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		if strings.Contains(detail, "TEMP B-TREE") {
			t.Fatal("candidate scan sorts", detail)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestReview9FixHealthyDestinationBehindFullBacklog(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	s.EnableEnqueueWindows()
	for n := 0; n < 16; n++ {
		host := fmt.Sprintf("stopped-%02d.example", n)
		if err := s.Subscribe(ctx, Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: s.base + "/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE deliveries SET state='sent';
 INSERT INTO messages(id,kind,body,created) VALUES('backlog','Announce',x'',0),('control','Delete',x'',0);
 WITH RECURSIVE n(x) AS(VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<50000)
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated)
 SELECT 'backlog-'||x,'backlog','https://stopped-'||printf('%02d',(x-1)%16)||'.example/actor','old-follow','https://stopped-'||printf('%02d',(x-1)%16)||'.example/inbox',unixepoch(),0 FROM n;
 INSERT INTO enqueue_reservations SELECT id,generation,1,substr(inbox,9,length(inbox)-14),0,'held',0,0,'' FROM deliveries WHERE message_id='backlog' AND rowid IN (SELECT min(rowid) FROM deliveries WHERE message_id='backlog' GROUP BY recipient);
 UPDATE enqueue_reservations SET control=0;`); err != nil {
		t.Fatal(err)
	}
	// Populate both classes to their exact limits without touching backlog rows.
	if _, err := s.db.Exec(`DELETE FROM enqueue_reservations;
 WITH ranked AS(SELECT d.*,row_number() OVER(PARTITION BY recipient ORDER BY rowid) n FROM deliveries d WHERE message_id='backlog')
 INSERT INTO enqueue_reservations SELECT id,generation,1,substr(inbox,9,instr(substr(inbox,9),'/')-1),n>4,'held',0,0,'' FROM ranked WHERE n<=6;
 UPDATE deliveries SET state='queued' WHERE id IN(SELECT delivery_id FROM enqueue_reservations);
 INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES
 ('healthy-create','backlog','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch()),
 ('healthy-delete','control','https://destination.example/actor','https://destination.example/follow','https://destination.example/inbox',unixepoch(),unixepoch());`); err != nil {
		t.Fatal(err)
	}
	var before, after int
	s.db.QueryRow("SELECT total_changes()").Scan(&before)
	started := time.Now()
	candidates, err := s.PrepareEnqueue(ctx, now(), 64)
	if err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow("SELECT total_changes()").Scan(&after)
	found := map[string]bool{}
	for _, c := range candidates {
		found[c.Job.DeliveryID] = true
	}
	if !found["healthy-create"] || !found["healthy-delete"] || len(candidates) != 2 {
		t.Fatal("healthy destination hidden", candidates)
	}
	if candidates[0].Job.DeliveryID != "healthy-delete" {
		t.Fatal("control lost enqueue priority", candidates)
	}
	if after-before != 2 {
		t.Fatalf("wrote backlog: changes=%d", after-before)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("healthy selection too slow", time.Since(started))
	}
	t.Log("healthy selection", time.Since(started))
	// A held, pending unknown result must be recovered even with a full window.
	if _, err := s.db.Exec(`UPDATE deliveries SET state='pending' WHERE id='backlog-1'`); err != nil {
		t.Fatal(err)
	}
	candidates, err = s.PrepareEnqueue(ctx, now(), 64)
	if err != nil {
		t.Fatal(err)
	}
	var recovered bool
	for _, c := range candidates {
		if c.Job == (jobqueue.Job{DeliveryID: "backlog-1"}) && c.Uncertain {
			recovered = true
		}
	}
	if !recovered {
		t.Fatal("held unknown result hidden by full window")
	}
}
