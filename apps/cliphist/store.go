// Package cliphist implements GoDeep's Clipboard History & Emoji Picker
// (CLI + Gio window), persisted in godeep.db via pkg/settings.
package cliphist

import (
	"context"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
)

const (
	// SettingsNamespace is the pkg/settings namespace in godeep.db.
	SettingsNamespace = "cliphist"
	// SettingsKey is the pkg/settings key storing the clipboard history list.
	SettingsKey = "items"
	// MaxUnpinned caps the number of unpinned clipboard history entries (LRU).
	MaxUnpinned = 200
)

// Entry is one clipboard history item.
type Entry struct {
	ID        int       `json:"id"`
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp"`
	Pinned    bool      `json:"pinned"`
}

// Store manages a deduplicated LRU clipboard history with optional persistence
// in godeep.db via pkg/settings.
type Store struct {
	mu      sync.Mutex
	db      *settings.Store
	nextID  int
	entries []Entry
}

// NewStore creates a clipboard history store backed by db (which may be nil
// for in-memory operation).
func NewStore(db *settings.Store) *Store {
	return &Store{
		db:     db,
		nextID: 1,
	}
}

// Load reads saved clipboard history entries from godeep.db.
func (s *Store) Load(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if s.db == nil {
		return nil
	}
	var loaded []Entry
	ok, err := s.db.Get(ctx, SettingsNamespace, SettingsKey, &loaded)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ok {
		s.entries = nil
		s.nextID = 1
		return nil
	}
	maxID := 0
	for _, e := range loaded {
		if e.ID > maxID {
			maxID = e.ID
		}
	}
	s.entries = loaded
	s.nextID = maxID + 1
	return nil
}

// Save writes the current clipboard history entries to godeep.db.
func (s *Store) Save(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if s.db == nil {
		return nil
	}
	s.mu.Lock()
	snap := make([]Entry, len(s.entries))
	copy(snap, s.entries)
	s.mu.Unlock()
	return s.db.Put(ctx, SettingsNamespace, SettingsKey, snap)
}

// Add inserts text at the front of the history, deduplicating any existing
// entry with identical text (preserving its Pinned state) and trimming unpinned
// entries beyond MaxUnpinned.
func (s *Store) Add(ctx context.Context, text string) (Entry, error) {
	if ctx != nil && ctx.Err() != nil {
		return Entry{}, ctx.Err()
	}
	if text == "" {
		return Entry{}, nil
	}

	s.mu.Lock()
	now := time.Now().UTC()
	var entry Entry
	foundIdx := -1
	for i, e := range s.entries {
		if e.Text == text {
			foundIdx = i
			entry = e
			break
		}
	}
	if foundIdx >= 0 {
		entry.Timestamp = now
		s.entries = append(s.entries[:foundIdx], s.entries[foundIdx+1:]...)
	} else {
		entry = Entry{
			ID:        s.nextID,
			Text:      text,
			Timestamp: now,
		}
		s.nextID++
	}
	s.entries = append([]Entry{entry}, s.entries...)
	s.trimLocked()
	s.mu.Unlock()

	if err := s.Save(ctx); err != nil {
		return entry, err
	}
	return entry, nil
}

// Pin sets the pinned state of the entry with id.
func (s *Store) Pin(ctx context.Context, id int, pinned bool) (bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return false, ctx.Err()
	}
	s.mu.Lock()
	found := false
	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries[i].Pinned = pinned
			found = true
			break
		}
	}
	if found {
		s.trimLocked()
	}
	s.mu.Unlock()
	if !found {
		return false, nil
	}
	return true, s.Save(ctx)
}

// TogglePin flips the pinned state of the entry with id and returns its new state.
func (s *Store) TogglePin(ctx context.Context, id int) (newPinned bool, found bool, err error) {
	if ctx != nil && ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	s.mu.Lock()
	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries[i].Pinned = !s.entries[i].Pinned
			newPinned = s.entries[i].Pinned
			found = true
			break
		}
	}
	if found {
		s.trimLocked()
	}
	s.mu.Unlock()
	if !found {
		return false, false, nil
	}
	return newPinned, true, s.Save(ctx)
}

// Remove deletes the entry with id.
func (s *Store) Remove(ctx context.Context, id int) (bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return false, ctx.Err()
	}
	s.mu.Lock()
	found := false
	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries = append(s.entries[:i], s.entries[i+1:]...)
			found = true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return false, nil
	}
	return true, s.Save(ctx)
}

// Clear removes all unpinned entries while keeping pinned entries intact.
func (s *Store) Clear(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	kept := s.entries[:0]
	for _, e := range s.entries {
		if e.Pinned {
			kept = append(kept, e)
		}
	}
	s.entries = kept
	s.mu.Unlock()
	return s.Save(ctx)
}

// Entries returns a copy of all entries, with pinned entries first and newest
// first within each group.
func (s *Store) Entries() []Entry {
	return s.Search("")
}

// Search returns entries matching query (case-insensitive substring), ordered
// with pinned entries first, then newest first.
func (s *Store) Search(query string) []Entry {
	q := strings.ToLower(strings.TrimSpace(query))
	s.mu.Lock()
	defer s.mu.Unlock()

	var pinned, recent []Entry
	for _, e := range s.entries {
		if q != "" && !strings.Contains(strings.ToLower(e.Text), q) {
			continue
		}
		if e.Pinned {
			pinned = append(pinned, e)
		} else {
			recent = append(recent, e)
		}
	}
	out := make([]Entry, 0, len(pinned)+len(recent))
	out = append(out, pinned...)
	out = append(out, recent...)
	return out
}

func (s *Store) trimLocked() {
	unpinned := 0
	kept := s.entries[:0]
	for _, e := range s.entries {
		if e.Pinned {
			kept = append(kept, e)
			continue
		}
		if unpinned < MaxUnpinned {
			kept = append(kept, e)
			unpinned++
		}
	}
	s.entries = kept
}
