//go:build windows

package godev

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Lock a 1-byte sentinel region far past the JSON metadata at offset 0 so
// Windows mandatory byte-range locking never blocks concurrent readers from
// inspecting the holder's JSON metadata while the lock is held.
const (
	winLeaseLockOffsetLow  = 0x7FFF0000
	winLeaseLockOffsetHigh = 0
)

func winLockOverlapped() *windows.Overlapped {
	return &windows.Overlapped{
		Offset:     winLeaseLockOffsetLow,
		OffsetHigh: winLeaseLockOffsetHigh,
	}
}

func isWinLockContention(err error) bool {
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING)
}

// tryLockLeaseFile opens path and attempts a non-blocking exclusive Windows
// byte-range lock via LockFileEx.
func tryLockLeaseFile(path string) (*os.File, bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	err = windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, winLockOverlapped(),
	)
	if err != nil {
		_ = f.Close()
		if isWinLockContention(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return f, true, nil
}

// unlockLeaseFile clears the metadata when clear is true, unlocks the byte
// range, and closes f (keeping the lock file on disk just like Unix flock).
func unlockLeaseFile(f *os.File, _ string, clear bool) error {
	var firstErr error
	if clear {
		if err := f.Truncate(0); err != nil && firstErr == nil {
			firstErr = err
		}
		if _, err := f.Seek(0, 0); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, winLockOverlapped()); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := f.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// probeLeaseLock checks whether path exists and whether another open handle
// currently holds the exclusive Windows lock on it.
func probeLeaseLock(path string) (locked bool, exists bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	defer f.Close()
	err = windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_FAIL_IMMEDIATELY, // shared lock
		0, 1, 0, winLockOverlapped(),
	)
	if err != nil {
		if isWinLockContention(err) {
			return true, true, nil
		}
		return false, true, err
	}
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, winLockOverlapped())
	return false, true, nil
}

// releaseLeaseFile clears a detached or stale lease file if no live process
// holds an active exclusive lock on it.
func releaseLeaseFile(path string) (released bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	err = windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, winLockOverlapped(),
	)
	if err != nil {
		_ = f.Close()
		if isWinLockContention(err) {
			return false, nil
		}
		return false, err
	}
	if err := unlockLeaseFile(f, path, true); err != nil {
		return false, err
	}
	return true, nil
}
