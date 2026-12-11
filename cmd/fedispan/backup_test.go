package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"example.com/fedispan/internal/store"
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

func TestRestoreSupportedOlderBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix key permissions")
	}
	ctx := context.Background()
	root := t.TempDir()
	source := filepath.Join(root, "backup")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(source, "actor.pem")
	if err := initKey(key); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(source, "fedispan.sqlite3")
	base := "https://fedispan.example"
	s, err := store.Open(ctx, dbPath, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := bindKey(ctx, s, key); err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Build an actual v1 fixture, not a v8 database with a downgraded version
	// marker. Remove every newer schema object before testing old restore.
	err = buildV1BackupFixture(ctx, db)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := fileHash(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	keyDigest, err := fileHash(key)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(backupManifest{Version: 1, Base: base, Database: digest, Key: keyDigest})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "restored")
	if err := restoreData(ctx, source, destination, base); err != nil {
		t.Fatal(err)
	}
	after, err := fileHash(dbPath)
	if err != nil || after != digest {
		t.Fatal("source backup was modified", err)
	}
	if err := store.CheckSnapshot(ctx, filepath.Join(destination, "fedispan.sqlite3"), base); err != nil {
		t.Fatal(err)
	}
}

// Exercise the shared legacy fixture's schema conversion on every platform;
// the complete backup/key permission path separately requires Unix semantics.
func TestLegacyBackupFixtureSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	base := "https://relay.example"
	s, err := store.Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	err = buildV1BackupFixture(ctx, db)
	_ = db.Close()
	if err != nil {
		t.Fatal("legacy fixture schema conversion failed", err)
	}
	if err = store.CheckSnapshot(ctx, path, base); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err = restored.AdvanceActorDeletions(ctx, 1); err != nil {
		t.Fatal("legacy backup did not migrate staging tables", err)
	}
}

func buildV1BackupFixture(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `DROP TRIGGER enqueue_reservation_delivery; DROP TRIGGER enqueue_reservation_member; DROP TRIGGER enqueue_reservation_source; DROP TRIGGER enqueue_reservation_actor;
DROP INDEX deliveries_pending_recipient; DROP INDEX deliveries_pending_message; DROP TABLE enqueue_reservations; DROP TABLE deferred_undos;`); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER membership_cancellation_count; DROP TABLE membership_cancellations; DROP INDEX messages_member_enrollment"); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DROP TRIGGER actor_notification_result_insert; DROP TRIGGER actor_notification_result_state; DROP TABLE actor_notification_results;
DROP TRIGGER original_cleanup_insert; DROP TRIGGER original_cleanup_state; DROP TRIGGER original_cleanup_expiry_change; DROP TABLE original_cleanup_due;
DROP INDEX messages_original_expiry; DROP INDEX messages_original_due;
DROP TRIGGER actor_notification_insert; DROP TRIGGER actor_notification_state;
DROP TRIGGER actor_cancellation_count; DROP TABLE actor_cancellation_members; DROP TABLE actor_cancellations; DROP INDEX deliveries_message_recipient; DROP INDEX members_state_actor; DROP TABLE membership_events; DROP TABLE delivery_versions; ALTER TABLE messages DROP COLUMN activity_version; ALTER TABLE messages DROP COLUMN activity_author;
DROP TRIGGER message_sequence; DROP INDEX messages_object_sequence; DROP INDEX messages_sequence; ALTER TABLE messages DROP COLUMN sequence; DROP TABLE communication_blocks;
DROP TRIGGER lifecycle_delivery_count;
DROP TABLE activity_recipients; DROP TABLE lifecycle_delivery_counts; DROP TABLE lifecycle_recipients; DROP TABLE lifecycle_tombstones; DROP TABLE activity_sources;
DROP INDEX messages_source_activity; ALTER TABLE messages DROP COLUMN mode; ALTER TABLE messages DROP COLUMN source_activity; ALTER TABLE messages DROP COLUMN original_expires;
DROP TRIGGER delivery_terminal_event; DROP TABLE delivery_events; DROP TABLE queue_samples; DROP TABLE server_metadata; DROP TABLE icons; DROP TABLE optouts; DROP TABLE public_listing; DROP TABLE objects; DROP INDEX messages_object_ref; DROP INDEX deliveries_message; ALTER TABLE messages DROP COLUMN object_ref; PRAGMA user_version=1;`)
	return err
}
