// Package datalock provides process-owned advisory locks, released by the OS
// even after a crash. The lock file is persistent and must never be unlinked.
package datalock

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func Acquire(directory string) (*os.File, error) {
	info, err := os.Stat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("data directory required")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("data directory must not be group/world accessible")
	}
	f, err := os.OpenFile(filepath.Join(directory, ".fedispan.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = tryLock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("data directory already in use or cannot be locked")
	}
	return f, nil
}
