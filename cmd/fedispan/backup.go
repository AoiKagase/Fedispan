package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"example.com/fedispan/internal/datalock"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

type backupManifest struct {
	Friendica string `json:"friendica_key_sha256,omitempty"`
	Version   int    `json:"version"`
	Base      string `json:"base_url"`
	Database  string `json:"database_sha256"`
	Key       string `json:"key_sha256"`
	Schema    int    `json:"schema_version,omitempty"`
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("backup requires regular files")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func copyExclusive(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source must be a regular file")
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func bindKey(ctx context.Context, s *store.Store, path string) error {
	k, err := readKey(path)
	if err != nil {
		return err
	}
	h := sha256.Sum256([]byte(federation.PublicPEM(k)))
	return s.BindIdentityKey(ctx, hex.EncodeToString(h[:]))
}
func backupData(ctx context.Context, s *store.Store, data, destination, base string) error {
	if err := bindKey(ctx, s, filepath.Join(data, "actor.pem")); err != nil {
		return err
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		return fmt.Errorf("backup requires a new directory: %w", err)
	}
	// An interrupted/failed backup has no manifest and cannot be restored.
	if err := s.Snapshot(ctx, filepath.Join(destination, "fedispan.sqlite3")); err != nil {
		return err
	}
	if err := copyExclusive(filepath.Join(data, "actor.pem"), filepath.Join(destination, "actor.pem")); err != nil {
		return err
	}
	db, err := fileHash(filepath.Join(destination, "fedispan.sqlite3"))
	if err != nil {
		return err
	}
	k, err := fileHash(filepath.Join(destination, "actor.pem"))
	if err != nil {
		return err
	}
	m := backupManifest{Version: 1, Base: base, Database: db, Key: k, Schema: store.SchemaVersion}
	saved, err := s.FriendicaKey(ctx)
	if err != nil {
		return err
	}
	if _, err = checkedFriendicaKey(data, saved); err != nil {
		return err
	}
	if saved != "" {
		path := filepath.Join(destination, friendicaFile)
		if err = copyExclusive(filepath.Join(data, friendicaFile), path); err != nil {
			return err
		}
		m.Friendica, err = fileHash(path)
		if err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(destination, "manifest.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func restoreData(ctx context.Context, source, destination, base string) error {
	f, err := os.Open(filepath.Join(source, "manifest.json"))
	if err != nil {
		return err
	}
	var m backupManifest
	d := json.NewDecoder(io.LimitReader(f, 8193))
	d.DisallowUnknownFields()
	err = d.Decode(&m)
	var extra any
	if err == nil && d.Decode(&extra) != io.EOF {
		err = fmt.Errorf("trailing manifest data")
	}
	f.Close()
	if err != nil || m.Version != 1 || m.Base != base {
		return fmt.Errorf("invalid backup manifest or identity")
	}
	files := map[string]string{"fedispan.sqlite3": m.Database, "actor.pem": m.Key}
	if m.Friendica != "" {
		files[friendicaFile] = m.Friendica
	}
	for name, want := range files {
		got, err := fileHash(filepath.Join(source, name))
		if err != nil || got != want {
			return fmt.Errorf("backup checksum mismatch")
		}
	}
	if err := store.CheckSnapshot(ctx, filepath.Join(source, "fedispan.sqlite3"), base); err != nil {
		return err
	}
	schema, err := store.SnapshotSchema(ctx, filepath.Join(source, "fedispan.sqlite3"))
	if err != nil {
		return err
	}
	if m.Schema != store.SchemaVersion || m.Schema != schema {
		return fmt.Errorf("backup schema metadata mismatch")
	}
	saved, err := store.SnapshotFriendicaKey(ctx, filepath.Join(source, "fedispan.sqlite3"))
	if err != nil || (saved == "") != (m.Friendica == "") {
		return fmt.Errorf("Friendica backup identity mismatch")
	}
	if _, err = checkedFriendicaKey(source, saved); err != nil {
		return err
	}
	key, err := readKey(filepath.Join(source, "actor.pem"))
	if err != nil {
		return err
	}
	fingerprint := sha256.Sum256([]byte(federation.PublicPEM(key)))
	if err := store.CheckSnapshotKey(ctx, filepath.Join(source, "fedispan.sqlite3"), hex.EncodeToString(fingerprint[:])); err != nil {
		return err
	}
	// Never open the backup with a mutating Store, and never replace an existing
	// destination. A failed restore may be retried into another new directory.
	if err := os.Mkdir(destination, 0700); err != nil {
		return fmt.Errorf("restore requires a new directory: %w", err)
	}
	lock, err := datalock.Acquire(destination)
	if err != nil {
		return err
	}
	defer lock.Close()
	for name := range files {
		if err := copyExclusive(filepath.Join(source, name), filepath.Join(destination, name)); err != nil {
			return err
		}
	}
	s, err := store.Open(ctx, filepath.Join(destination, "fedispan.sqlite3"), base)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := bindKey(ctx, s, filepath.Join(destination, "actor.pem")); err != nil {
		return err
	}
	return store.CheckSnapshot(ctx, filepath.Join(destination, "fedispan.sqlite3"), base)
}
