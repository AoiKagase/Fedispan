package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestWithdrawalAudienceRetryAndPublicRead(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "a.example", "b.example"} {
		if err := s.Subscribe(ctx, Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	object := "https://source.example/note"
	if err := s.Publish(ctx, "https://source.example/create", "https://source.example/author", "source.example", object); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, jobs[0], "dead", "HTTP 410"); err != nil {
		t.Fatal(err)
	}
	stale, err := s.Delivery(ctx, jobs[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeObject(ctx, ObjectChange{Activity: "https://source.example/delete", Actor: "https://source.example/author", Host: "source.example", Object: object, Kind: "Delete"}); err != nil {
		t.Fatal(err)
	}
	undos, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(undos) != 2 {
		t.Fatalf("expected two cancellation deliveries: %d %v", len(undos), err)
	}
	for _, j := range undos {
		d, err := s.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		var activity struct {
			To []string `json:"to"`
		}
		if err := json.Unmarshal(d.Body, &activity); err != nil {
			t.Fatal(err)
		}
		public := false
		for _, recipient := range activity.To {
			if recipient == "https://www.w3.org/ns/activitystreams#Public" {
				public = true
			}
		}
		if !public {
			t.Error("shared cancellation lost original audience")
		}
	}
	if err := s.RetryGeneration(ctx, jobs[0].DeliveryID, jobs[0].Generation); !errors.Is(err, ErrConflict) {
		t.Error("withdrawn announcement could be retried", err)
	}
	if eligible, err := s.Eligible(ctx, stale); err != nil || eligible {
		t.Error("stale loaded announcement remained eligible", err)
	}
	if _, err := s.Announcement(ctx, "https://fedispan.example/activities/"+Hash("announce", object)); !errors.Is(err, sql.ErrNoRows) {
		t.Error("withdrawn announcement remained publicly readable", err)
	}
}
func TestInstanceBlockUndoRequiresNewFollow(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m := Member{Actor: "https://remote.example/actor", Host: "remote.example", Inbox: "https://remote.example/inbox", FollowID: "https://remote.example/follow", Target: "https://fedispan.example/actor"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Block(ctx, "https://remote.example/block", m.Actor); err != nil {
		t.Fatal(err)
	}
	if err := s.UndoBlock(ctx, "https://remote.example/undo", m.Actor, "https://remote.example/block"); err != nil {
		t.Fatal("matching instance Undo Block rejected", err)
	}
	members, err := s.Members(ctx)
	if err != nil || members[0].State != "left" {
		t.Fatal("Undo automatically approved participation", err)
	}
}

func TestWithdrawalReachesRejoinedRecipient(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source := Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/follow", Target: "https://fedispan.example/actor"}
	destination := Member{Actor: "https://destination.example/actor", Host: "destination.example", Inbox: "https://destination.example/inbox", FollowID: "https://destination.example/follow/1", Target: "https://fedispan.example/actor"}
	for _, m := range []Member{source, destination} {
		if err := s.Subscribe(ctx, m, true); err != nil {
			t.Fatal(err)
		}
	}
	finishPending := func() {
		t.Helper()
		jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if err := s.Finish(ctx, j, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	finishPending()
	if err := s.Publish(ctx, "https://source.example/create", "https://source.example/author", source.Host, "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
	finishPending()
	if err := s.Undo(ctx, "https://destination.example/undo", destination.Actor, destination.FollowID, destination.Target); err != nil {
		t.Fatal(err)
	}
	destination.FollowID = "https://destination.example/follow/2"
	if err := s.Subscribe(ctx, destination, true); err != nil {
		t.Fatal(err)
	}
	finishPending()
	if err := s.ChangeObject(ctx, ObjectChange{Activity: "https://source.example/update", Actor: "https://source.example/author", Host: source.Host, Object: "https://source.example/note", Kind: "Update", Public: true}); err != nil {
		t.Fatal(err)
	}
	updates, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(updates) != 1 {
		t.Fatalf("missing edit for rejoined actor: %d %v", len(updates), err)
	}
	finishPending()
	if err := s.ChangeObject(ctx, ObjectChange{Activity: "https://source.example/delete", Actor: "https://source.example/author", Host: source.Host, Object: "https://source.example/note", Kind: "Delete"}); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("missing cancellation for rejoined actor: %d %v", len(jobs), err)
	}
	for _, j := range jobs {
		d, err := s.Delivery(ctx, j)
		if err != nil || d.Kind != "Undo" || d.RecipientFollow != destination.FollowID {
			t.Fatal("cancellation did not target current membership", err)
		}
		if ok, err := s.Eligible(ctx, d); err != nil || !ok {
			t.Fatal("current cancellation ineligible", err)
		}
	}
}
