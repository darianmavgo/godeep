//go:build unix

package godev

import (
	"errors"
	"os"
	"syscall"
)

// tryLockLeaseFile opens path and attempts a non-blocking exclusive OS flock.
// It returns (file, true, nil) on success, (nil, false, nil) if another open
// file description currently holds the lock, or an error on I/O failure.
func tryLockLeaseFile(path string) (*os.File, bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return f, true, nil
}

// unlockLeaseFile releases the OS flock and closes f. When clear is true,
// the lock file is truncated while the exclusive lock is still held; the
// file itself is kept on disk to avoid Unix flock unlink-recreate inode races.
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := f.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// probeLeaseLock checks whether path exists and whether an exclusive OS flock
// is currently held on it by another open file description.
func probeLeaseLock(path string) (locked bool, exists bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return true, true, nil
		}
		return false, true, err
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false, true, nil
}

// releaseLeaseFile clears a detached or stale lease file if no live process
// holds an active exclusive OS flock on it.
func releaseLeaseFile(path string) (released bool, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return false, nil
		}
		return false, err
	}
	if err := unlockLeaseFile(f, path, true); err != nil {
		return false, err
	}
	return true, nil
}
