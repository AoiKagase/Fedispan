package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestUserOptoutAndExplicitUndo(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Subscribe(ctx, Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
		t.Fatal(err)
	}
	author := "https://source.example/author"
	block := "https://source.example/block"
	if err := s.Block(ctx, block, author); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, "https://source.example/create", author, "source.example", "https://source.example/note"); !errors.Is(err, ErrForbidden) {
		t.Fatal("opted out user relayed", err)
	}
	if err := s.UndoBlock(ctx, "https://source.example/wrong-undo", author, "https://source.example/wrong-block"); !errors.Is(err, ErrConflict) {
		t.Fatal("wrong Block reference accepted", err)
	}
	if err := s.UndoBlock(ctx, "https://source.example/undo", author, block); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, "https://source.example/create", author, "source.example", "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
}
