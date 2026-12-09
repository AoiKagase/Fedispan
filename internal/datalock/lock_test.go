package datalock

import (
	"os"
	"runtime"
	"testing"
)

func TestExclusiveAndRelease(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := Acquire(dir); err == nil {
		b.Close()
		t.Fatal("second owner accepted")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := Acquire(dir)
	if err != nil {
		t.Fatal("lock not released", err)
	}
	b.Close()
}
func TestRejectSharedDataDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission semantics")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if lock, err := Acquire(dir); err == nil {
		lock.Close()
		t.Fatal("world-readable data directory accepted")
	}
}
