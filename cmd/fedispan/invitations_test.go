package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"example.com/fedispan/internal/datalock"
	"example.com/fedispan/internal/store"
)

func TestInvitationCommandArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"peer.example", "peer.example"}, {"https://peer.example"}, {"--resume", "peer.example"}, {""}} {
		if validateExclusionArgs(args) == nil {
			t.Fatal("invalid exclusion arguments accepted")
		}
	}
	if err := validateExclusionArgs([]string{"peer.example"}); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("CLI requires Unix actor key permission checks")
	}

	if os.Getenv("FEDISPAN_TEST_INVITATION_CHILD") == "1" {
		os.Args = append([]string{"fedispan", "-config", "fixture.json"}, os.Args[3:]...)
		main()
		os.Exit(0)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const base = "https://relay.example"
	if err := os.WriteFile(filepath.Join(dir, "fixture.json"), []byte(`{"base_url":"https://relay.example","data_dir":".","allowed_hosts":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fedispan.sqlite3")
	key := filepath.Join(dir, "actor.pem")
	if err := initKey(key); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	setup := func(add bool) {
		s, err := store.Open(ctx, path, base)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := bindKey(ctx, s, key); err != nil {
			t.Fatal(err)
		}
		if add {
			if err := s.Subscribe(ctx, store.Member{Actor: "https://peer.example/actor", Host: "peer.example", Inbox: "https://peer.example/inbox", FollowID: "https://peer.example/follow", Target: base + "/actor"}, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	setup(false)
	call := func(code int, args ...string) string {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestInvitationCommand$", "--"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "FEDISPAN_TEST_INVITATION_CHILD=1")
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != code) || err == nil && code != 0 {
			t.Fatalf("unexpected CLI status %v for %v", err, args)
		}
		return string(out)
	}
	check := func(code int, result string) {
		t.Helper()
		var r struct {
			store.InvitationReport
			Count *int `json:"excluded_count"`
		}
		data := call(code, "check-invitations")
		if err := json.Unmarshal([]byte(data), &r); err != nil || r.Count == nil || *r.Count != len(r.Excluded) || r.Result != result || r.Schema != store.SchemaVersion || r.Base != base {
			t.Fatal("incorrect audit result", err, r.Result)
		}
		if code == 1 && (len(r.Excluded) != 1 || r.Excluded[0].State != "pending" || r.Excluded[0].Host != "peer.example") {
			t.Fatal("wrong target")
		}
	}
	check(0, "ready")
	setup(true)
	hash := func() [32]byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	before := hash()
	check(1, "review_exclusions")
	for _, args := range [][]string{nil, {"wrong.example"}, {"peer.example", "other.example"}, {"peer.example", "peer.example"}, {"https://peer.example"}, {"--resume", "peer.example"}} {
		call(1, append([]string{"exclude-uninvited"}, args...)...)
	}
	call(0, "exclude-uninvited", "--resume")
	lock, err := datalock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	call(1, "check-invitations")
	call(1, "exclude-uninvited", "peer.example")
	lock.Close()
	if hash() != before {
		t.Fatal("unexpected database change")
	}
	// A legacy startup already committed another exclusion. Resume it without
	// touching the new pending enrollment, even with an empty allow list.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO membership_events(actor,follow_id,reason,created,cancelled)
 VALUES('https://old.example/actor','https://old.example/follow','allowed_hosts_removed',unixepoch(),0);
 INSERT INTO membership_cancellations(event_id,actor,follow_id,phase,max_delivery,max_message,max_source)
 SELECT id,actor,follow_id,'deliveries',0,0,0 FROM membership_events WHERE reason='allowed_hosts_removed'`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check(1, "resume_required")
	call(1, "exclude-uninvited", "peer.example")
	call(0, "exclude-uninvited", "--resume")
	check(1, "review_exclusions")
	if !strings.Contains(call(0, "exclude-uninvited", "peer.example"), "reference Undo") {
		t.Fatal("missing warning")
	}
	check(0, "ready")
}
