//go:build !unix && !windows

package godev

import (
	"errors"
	"os"
	"time"
)

// tryLockLeaseFile is the cross-platform lock file fallback for non-Unix hosts
// (such as Windows). It uses atomic O_CREATE|O_EXCL file creation and reclaims
// empty or watchdog-expired lock files cleanly.
func tryLockLeaseFile(path string) (*os.File, bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		return f, true, nil
	}
	if !errors.Is(err, os.ErrExist) {
		return nil, false, err
	}

	existing, hasMeta, readErr := readLeaseFromPath(path)
	if readErr != nil {
		return nil, false, nil
	}
	now := time.Now().UTC()
	stale := !hasMeta || (!existing.ExpiresAt.IsZero() && !now.Before(existing.ExpiresAt))
	if !stale {
		return nil, false, nil
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Another process still holds the lock file open on Windows.
		return nil, false, nil
	}
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		return f, true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return nil, false, nil
	}
	return nil, false, err
}

// unlockLeaseFile closes f and removes the lock file when clear is true.
func unlockLeaseFile(f *os.File, path string, clear bool) error {
	closeErr := f.Close()
	if clear {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			if closeErr != nil {
				return closeErr
			}
			return err
		}
	}
	return closeErr
}

// probeLeaseLock checks whether the lock file exists on non-Unix hosts.
// Active status is determined from the lock file's metadata and TTL.
func probeLeaseLock(path string) (locked bool, exists bool, err error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	return false, true, nil
}

// releaseLeaseFile removes a detached or stale lock file. If another process
// currently holds the file open on Windows, removal fails and returns false.
func releaseLeaseFile(path string) (released bool, err error) {
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, nil
	}
	return true, nil
}
