package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoveryDatabase(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "init.db")
	const base = "https://relay.example"
	fp := strings.Repeat("a", 64)
	s, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BindIdentityKey(ctx, fp); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CheckDiscovery(ctx, path, base, fp); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for i, q := range []string{"PRAGMA user_version=21", "PRAGMA user_version=23; INSERT INTO messages(id,kind,body,created) VALUES('fixture','Undo',x'',0)", "DELETE FROM messages; INSERT INTO metadata VALUES('extra','example')", "DELETE FROM metadata WHERE key='extra'; CREATE TABLE extra(n INTEGER)", "DROP TABLE extra; DROP TABLE icons"} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(err)
		}
		if err := CheckDiscovery(ctx, path, base, fp); err == nil {
			t.Fatal("unexpected admission", i)
		}
	}
}
