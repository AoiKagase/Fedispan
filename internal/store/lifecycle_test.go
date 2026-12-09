package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestObjectWithdrawalOwnershipAndReplay(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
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
	if err := s.Publish(ctx, "https://source.example/create", "https://source.example/author", "source.example", "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
	c := ObjectChange{Activity: "https://source.example/delete", Actor: "https://source.example/impostor", Host: "source.example", Object: "https://source.example/note", Kind: "Delete"}
	if err := s.ChangeObject(ctx, c); !errors.Is(err, ErrForbidden) {
		t.Fatal("wrong author allowed", err)
	}
	c.Actor = "https://source.example/author"
	if err := s.ChangeObject(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeObject(ctx, c); err != nil {
		t.Fatal("delete not idempotent", err)
	}
	stats, err := s.Stats(ctx)
	if err != nil || stats["cancelled"] != 1 || stats["pending"] != 1 {
		t.Fatalf("withdrawal: %v %v", stats, err)
	}
	if err := s.Publish(ctx, "https://source.example/replay", "https://source.example/author", "source.example", "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Stats(ctx)
	if err != nil || stats["pending"] != 1 {
		t.Fatal("replay resurrected object", stats, err)
	}
	c.Activity = "https://source.example/update"
	c.Kind = "Update"
	c.Public = true
	if err := s.ChangeObject(ctx, c); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Stats(ctx)
	if err != nil || stats["pending"] != 1 {
		t.Fatal("update resurrected object", stats, err)
	}
}
