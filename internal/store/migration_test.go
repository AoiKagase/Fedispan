package store

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectFutureSchemaWithoutMutation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "future.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, path, "https://fedispan.example")
	if err == nil {
		s.Close()
		t.Fatal("future schema accepted")
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("future database modified: %d %v", n, err)
	}
}

func TestConnectionPragmasSurviveReopen(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.db.SetMaxIdleConns(0)
	for name, want := range map[string]int{"foreign_keys": 1, "synchronous": 2, "busy_timeout": 5000, "secure_delete": 1, "wal_autocheckpoint": 1000, "user_version": SchemaVersion} {
		var got int
		if err := s.db.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %d want %d: %v", name, got, want, err)
		}
	}
}
func TestRejectOldDatabaseWithoutMutation(t *testing.T) {
	for _, v := range []int{0, 1, 20, 21, 22, 24} {
		path := filepath.Join(t.TempDir(), "prior.db")
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(fmt.Sprintf("CREATE TABLE fixture(id INTEGER);PRAGMA user_version=%d", v)); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if s, err := Open(context.Background(), path, "https://relay.example"); err == nil {
			s.Close()
			t.Fatal("opened", v)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("mutated", v, err)
		}
	}
}

func TestV23Schema(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for kind, want := range map[string]int{"table": 42, "index": 42, "trigger": 17} {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type=? AND sql IS NOT NULL AND name NOT LIKE 'sqlite_%'", kind).Scan(&n); err != nil || n != want {
			t.Fatal(kind, n, err)
		}
	}
	if err := checkCatalog(ctx, s.db); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DROP TRIGGER delivery_terminal_event"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := Open(ctx, s.path, s.base); err == nil {
		other.Close()
		t.Fatal("missing trigger accepted")
	}
}
