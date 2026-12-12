package main

import (
	"context"
	"encoding/json"
	"example.com/fedispan/internal/store"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestBackupRestoreAndTamper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backup requires Unix key permission semantics; exercised on Linux/FreeBSD")
	}
	ctx := context.Background()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	backup := filepath.Join(root, "backup")
	restored := filepath.Join(root, "restored")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := initKey(filepath.Join(data, "actor.pem")); err != nil {
		t.Fatal(err)
	}
	base := "https://fedispan.example"
	s, err := store.Open(ctx, filepath.Join(data, "fedispan.sqlite3"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Subscribe(ctx, store.Member{Actor: "https://remote.example/actor", Host: "remote.example", Inbox: "https://remote.example/inbox", FollowID: "https://remote.example/follow", Target: base + "/actor"}, true); err != nil {
		t.Fatal(err)
	}
	if err := backupData(ctx, s, data, backup, base); err != nil {
		t.Fatal(err)
	}
	s.Close()
	manifestPath := filepath.Join(backup, "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m backupManifest
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{0, 21, 22, 24} {
		m.Schema = version
		invalid, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(manifestPath, invalid, 0600); err != nil {
			t.Fatal(err)
		}
		if err = restoreData(ctx, backup, restored, base); err == nil {
			t.Fatal("accepted mismatched manifest", version)
		}
		if _, err = os.Stat(restored); !os.IsNotExist(err) {
			t.Fatal("invalid restore modified destination")
		}
	}
	if err = os.WriteFile(manifestPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(ctx, backup, restored, base); err != nil {
		t.Fatal(err)
	}
	r, err := store.Open(ctx, filepath.Join(restored, "fedispan.sqlite3"), base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	jobs, err := r.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("lost pending delivery: %v %v", jobs, err)
	}
	if err := restoreData(ctx, backup, restored, base); err == nil {
		t.Fatal("overwrote existing data directory")
	}
	if err := restoreData(ctx, backup, filepath.Join(root, "wrong"), "https://other.example"); err == nil {
		t.Fatal("wrong identity accepted")
	}
	if err := os.WriteFile(filepath.Join(backup, "actor.pem"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := restoreData(ctx, backup, filepath.Join(root, "tampered"), base); err == nil {
		t.Fatal("tampered key accepted")
	}
}
