package store

import (
	"context"
	"testing"
)

func TestReview9IncompleteDirectiveAggregates(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	stats, err := s.AggregateLifecycle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"membership_cancellation_oldest_created", "membership_cancellation_failures_max", "actor_cancellation_oldest_created", "actor_cancellation_failures_max"}
	for _, key := range keys {
		if value, ok := stats[key]; !ok || value != 0 {
			t.Fatalf("empty aggregate %s = %d, present=%v", key, value, ok)
		}
	}
	statements := []string{
		`INSERT INTO membership_events(id,actor,follow_id,reason,created,cancelled) VALUES(901,'https://source.example/actor','https://source.example/follow','remote_unfollow',100,0),(902,'https://other.example/actor','https://other.example/follow','remote_unfollow',50,0)`,
		`INSERT INTO membership_cancellations(event_id,actor,follow_id,phase,max_delivery,max_message,max_source,touched,failures,completed) VALUES(901,'https://source.example/actor','https://source.example/follow','undo_wait',0,0,0,999999,3,0),(902,'https://other.example/actor','https://other.example/follow','done',0,0,0,1,99,200)`,
		`INSERT INTO actor_cancellations(id,actor,follow_id,phase,max_message,max_delivery,max_source,max_object,max_tentative,max_lifecycle,max_activity,notification_message,created,failures,completed) VALUES('waiting','https://source.example/actor','','undo_wait',0,0,0,0,0,0,0,'notice',150,4,0),('finished','https://other.example/actor','','done',0,0,0,0,0,0,0,'',10,99,200)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	stats, err = s.AggregateLifecycle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{keys[0]: 100, keys[1]: 3, keys[2]: 150, keys[3]: 4} {
		if stats[key] != want {
			t.Fatalf("%s=%d, want %d", key, stats[key], want)
		}
	}
}
