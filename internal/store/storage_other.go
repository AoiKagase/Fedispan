//go:build !linux && !freebsd && !windows

package store

import "errors"

func diskFreeBytes(string) (uint64, error) {
	return 0, errors.New("filesystem capacity inspection unsupported on this platform")
}
