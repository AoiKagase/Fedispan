package store

import (
	"context"
	"os"
	"path/filepath"
)

type StorageLimits struct{ MinFreeBytes, WarnFreeBytes, MaxDatabaseBytes uint64 }
type StorageStatus struct {
	DatabaseBytes, WALBytes, FreeBytes uint64
	Warning, Suppressed                bool
}

func defaultStorageLimits() StorageLimits { return StorageLimits{256 << 20, 512 << 20, 10 << 30} }

// ConfigureStorage is called during startup before workers are started.
func (s *Store) ConfigureStorage(limits StorageLimits) { s.storageLimits = limits }

func (s *Store) StorageStatus() (StorageStatus, error) {
	var status StorageStatus
	for i, path := range []string{s.path, s.path + "-wal"} {
		info, err := os.Stat(path)
		if os.IsNotExist(err) && i == 1 {
			continue
		}
		if err != nil {
			return status, err
		}
		if i == 0 {
			status.DatabaseBytes = uint64(info.Size())
		} else {
			status.WALBytes = uint64(info.Size())
		}
	}
	free, err := s.diskFree(filepath.Dir(s.path))
	if err != nil {
		return status, err
	}
	status.FreeBytes = free
	total := status.DatabaseBytes + status.WALBytes
	limits := s.storageLimits
	status.Warning = free < limits.WarnFreeBytes || limits.MaxDatabaseBytes > 0 && total >= limits.MaxDatabaseBytes/5*4
	status.Suppressed = free < limits.MinFreeBytes || limits.MaxDatabaseBytes > 0 && total >= limits.MaxDatabaseBytes
	return status, nil
}

func (s *Store) CheckStorageCapacity(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	status, err := s.StorageStatus()
	if err != nil {
		return err
	}
	if status.Suppressed {
		return ErrCapacity
	}
	return nil
}
