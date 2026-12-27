package tailscale

import (
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"strings"
	"sync"

	"godeep/kernel/vfs"
)

// ErrStateNotFound is returned when a state key does not exist yet.
var ErrStateNotFound = errors.New("tailscale state key not found")

// vfsStore persists Tailscale node state in godeep's VFS under
// GODEEPDATA:/tailscale/<hex-key>, falling back to ram:/tailscale/<hex-key>
// if GODEEPDATA is unavailable or read-only.
type vfsStore struct {
	mu  sync.Mutex
	ns  *vfs.NS
	mem map[string][]byte // in-memory fallback when ns is nil
}

func newVFSStore(ns *vfs.NS) *vfsStore {
	return &vfsStore{
		ns:  ns,
		mem: make(map[string][]byte),
	}
}

func statePath(key string) string {
	// Hex-encode the key so arbitrary Tailscale state key characters
	// (colons, slashes, dots) are always safe on FAT32 (GODEEPDATA) and memfs.
	return "tailscale/" + hex.EncodeToString([]byte(key)) + ".state"
}

func (s *vfsStore) Read(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ns == nil {
		b, ok := s.mem[key]
		if !ok {
			return nil, ErrStateNotFound
		}
		return append([]byte(nil), b...), nil
	}

	rel := statePath(key)
	for _, volName := range []string{"GODEEPDATA", "ram"} {
		v, err := s.ns.Open(context.Background(), volName)
		if err != nil {
			continue
		}
		data, err := fs.ReadFile(v, rel)
		if err == nil {
			return data, nil
		}
	}
	return nil, ErrStateNotFound
}

func (s *vfsStore) Write(key string, bs []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ns == nil {
		s.mem[key] = append([]byte(nil), bs...)
		return nil
	}

	rel := statePath(key)
	var lastErr error
	for _, volName := range []string{"GODEEPDATA", "ram"} {
		v, err := s.ns.Open(context.Background(), volName)
		if err != nil {
			lastErr = err
			continue
		}
		w, ok := v.(vfs.Writable)
		if !ok {
			continue
		}
		_ = w.Mkdir("tailscale")
		if err := w.WriteFile(rel, bs); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("no writable volume for tailscale state")
}

// HasSavedState reports whether persistent Tailscale state exists on GODEEPDATA.
func (s *vfsStore) HasSavedState() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ns == nil {
		return len(s.mem) > 0
	}
	v, err := s.ns.Open(context.Background(), "GODEEPDATA")
	if err != nil {
		return false
	}
	entries, err := fs.ReadDir(v, "tailscale")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".state") {
			return true
		}
	}
	return false
}

// ClearState deletes all saved Tailscale state files from GODEEPDATA and ram.
func (s *vfsStore) ClearState() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ns == nil {
		clear(s.mem)
		return nil
	}
	var firstErr error
	for _, volName := range []string{"GODEEPDATA", "ram"} {
		v, err := s.ns.Open(context.Background(), volName)
		if err != nil {
			continue
		}
		w, ok := v.(vfs.Writable)
		if !ok {
			continue
		}
		entries, err := fs.ReadDir(v, "tailscale")
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".state") {
				if err := w.Remove("tailscale/" + e.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	return firstErr
}
