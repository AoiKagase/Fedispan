package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestInvitationReadOnlyAudit(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.BindIdentityKey(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	hash := func(path string) [32]byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	all := map[string]bool{"source.example": true, "destination.example": true}
	for _, tc := range []struct {
		version   int
		base, key string
		allowed   map[string]bool
		valid     bool
		count     int
	}{
		{SchemaVersion, s.base, "fixture", all, true, 0},
		{SchemaVersion, s.base, "fixture", nil, true, 2},
		{SchemaVersion, s.base, "wrong", nil, false, 0},
		{SchemaVersion, "https://other.example", "fixture", nil, false, 0},
		{20, s.base, "fixture", nil, false, 0},
		{22, s.base, "fixture", nil, false, 0},
		{24, s.base, "fixture", nil, false, 0},
	} {
		if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", tc.version)); err != nil {
			t.Fatal(err)
		}
		db, wal := hash(s.path), hash(s.path+"-wal")
		r, err := AuditInvitations(ctx, s.path, tc.base, tc.key, tc.allowed)
		if (err == nil) != tc.valid || len(r.Excluded) != tc.count {
			t.Fatal(tc.version, err, r.Result)
		}
		if tc.valid {
			if r.Schema != SchemaVersion || r.Base != s.base || r.Pending != 0 || (r.Gate() == nil) != (tc.count == 0) {
				t.Fatal("unexpected report")
			}
			data, err := json.Marshal(r)
			if err != nil || strings.Contains(string(data), "/actor") || strings.Contains(string(data), "/follow") {
				t.Fatal("unexpected report fields")
			}
		}
		if hash(s.path) != db || hash(s.path+"-wal") != wal {
			t.Fatal("audit changed files")
		}
		var v int
		var key string
		if err := s.db.QueryRow("SELECT user_version,(SELECT value FROM metadata WHERE key='actor_key_sha256') FROM pragma_user_version").Scan(&v, &key); err != nil || v != tc.version || key != "fixture" {
			t.Fatal("identity or schema changed", err)
		}
	}
}
