package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestReview4SQLiteFullDoesNotAdmitReceipt(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	var pages int
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA max_page_count=%d", pages)); err != nil {
		t.Fatal(err)
	}
	c := incoming("full-create", "Create")
	c.Mode = "original"
	c.Signature = "test-signature"
	c.Body = bytes.Repeat([]byte("x"), 256<<10)
	if err := s.Ingest(ctx, c); err == nil {
		t.Fatal("SQLite FULL admitted activity")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM receipts WHERE id=?", c.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("FULL left receipt", count, err)
	}
	if _, err := s.db.Exec("PRAGMA max_page_count=2147483646"); err != nil {
		t.Fatal(err)
	}
	path, base := s.path, s.base
	s.Close()
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err = restored.Ingest(ctx, c); err != nil {
		t.Fatal("capacity recovery did not resume intake", err)
	}
}

func TestReview4StoragePressurePreservesControl(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	s.diskFree = func(string) (uint64, error) { return 1, nil }
	other := c
	other.ID = "https://source.example/other-create"
	other.Object = "https://source.example/other"
	if err := s.Ingest(ctx, other); !errors.Is(err, ErrCapacity) {
		t.Fatal("public intake accepted under storage pressure", err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM receipts WHERE id=?", other.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected intake committed receipt", count, err)
	}
	d := c
	d.Kind = "Delete"
	d.ID = "https://source.example/delete"
	if err := s.Ingest(ctx, d); err != nil {
		t.Fatal("Delete blocked by storage threshold", err)
	}
	s.diskFree = func(string) (uint64, error) { return 1 << 40, nil }
	if err := s.Ingest(ctx, other); err != nil {
		t.Fatal("intake did not resume", err)
	}
}
