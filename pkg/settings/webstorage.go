package settings

import (
	"context"
	"encoding/binary"
	"io"
	"maps"
	"sync"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/vfs"
)

// webAreas are the localStorage areas that were read last. Scripts ask for one key after
// the other, and opening the database for each takes milliseconds.
type webAreas struct {
	mu sync.Mutex
	of map[string]webArea // by origin
}

// webArea is what an origin had when the database had been changed at times.
type webArea struct {
	at    uint32
	items map[string]string // never changed: a new one takes its place
}

const maxWebAreas = 16

// changes is how often the database has been changed, by anyone: SQLite's file change
// counter. It is false if there is no database, or if it has a write-ahead log, which
// doesn't count.
func (s *Store) changes() (uint32, bool) {
	var b [10]byte // the journal modes for writing and reading at 18, the counter at 24
	if w, ok := s.vol.(vfs.Writable); ok {
		if n, _ := w.ReadAt(s.file, b[:], 18); n < len(b) {
			return 0, false
		}
	} else {
		f, err := s.vol.Open(s.file)
		if err != nil {
			return 0, false
		}
		defer f.Close()
		var head [28]byte
		if _, err := io.ReadFull(f, head[:]); err != nil {
			return 0, false
		}
		copy(b[:], head[18:])
	}
	return binary.BigEndian.Uint32(b[6:]), b[0] == 1 && b[1] == 1
}

func (a *webAreas) get(origin string, at uint32) (map[string]string, bool) {
	if a == nil {
		return nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	area, ok := a.of[origin]
	return area.items, ok && area.at == at
}

func (a *webAreas) put(origin string, at uint32, items map[string]string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.of[origin]; a.of == nil || !ok && len(a.of) >= maxWebAreas {
		a.of = map[string]webArea{}
	}
	a.of[origin] = webArea{at, items}
}

// webArea is all that origin has stored. The caller doesn't change it.
func (s *Store) webArea(ctx context.Context, origin string) (map[string]string, error) {
	if at, ok := s.changes(); ok {
		if items, ok := s.areas.get(origin, at); ok {
			return items, ctx.Err()
		}
	}
	items := map[string]string{}
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT key, value FROM web_local_storage WHERE origin = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		for st.Step() {
			items[st.ColumnText(0)] = st.ColumnText(1)
		}
		if st.Err() != nil {
			return st.Err()
		}
		if at, ok := s.changes(); ok { // nobody can write until this transaction ends
			s.areas.put(origin, at, items)
		}
		return nil
	})
	return items, err
}

// changeWebArea does write to the database, which certainly changes it, and edit to a copy
// of what is known of origin.
func (s *Store) changeWebArea(ctx context.Context, origin string, write func(*sqlite3.Conn) error, edit func(map[string]string)) error {
	var items map[string]string
	var at uint32
	known := false
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if at, known = s.changes(); known { // before this transaction: it is the only one that writes
			items, known = s.areas.get(origin, at)
		}
		return write(db)
	})
	if err == nil && known {
		items = maps.Clone(items)
		edit(items)
		s.areas.put(origin, at+1, items)
	}
	return err
}
