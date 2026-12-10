//go:build linux || freebsd

package store

import "golang.org/x/sys/unix"

func diskFreeBytes(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Bavail <= 0 || stat.Bsize <= 0 {
		return 0, nil
	}
	if uint64(stat.Bavail) > ^uint64(0)/uint64(stat.Bsize) {
		return ^uint64(0), nil
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
