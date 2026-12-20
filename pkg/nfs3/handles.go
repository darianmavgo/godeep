package nfs3

import (
	"encoding/binary"
	"io/fs"
	"sync"
	"time"
)

// rootID is the handle of the file system root ".".
const rootID uint64 = 1

// fhSize is the length of every file handle this server issues: one
// big-endian uint64 handle ID.
const fhSize = 8

// handles is the bidirectional path <-> handle table. A path keeps its ID
// for the life of the Server, so handles stay valid across reconnects and
// fileids stay stable. IDs are never reused.
type handles struct {
	mu     sync.RWMutex
	byPath map[string]uint64
	byID   map[uint64]string
	next   uint64
}

func newHandles() *handles {
	return &handles{
		byPath: map[string]uint64{".": rootID},
		byID:   map[uint64]string{rootID: "."},
		next:   rootID + 1,
	}
}

// id returns the handle ID of a clean slash path, allocating one if needed.
func (h *handles) id(p string) uint64 {
	h.mu.RLock()
	id, ok := h.byPath[p]
	h.mu.RUnlock()
	if ok {
		return id
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if id, ok := h.byPath[p]; ok {
		return id
	}
	id = h.next
	h.next++
	h.byPath[p] = id
	h.byID[id] = p
	return id
}

func (h *handles) path(id uint64) (string, bool) {
	h.mu.RLock()
	p, ok := h.byID[id]
	h.mu.RUnlock()
	return p, ok
}

func encodeFH(id uint64) []byte {
	return binary.BigEndian.AppendUint64(make([]byte, 0, fhSize), id)
}

// joinPath joins a clean fs path and one name ("." is the root).
func joinPath(dir, name string) string {
	if dir == "." {
		return name
	}
	return dir + "/" + name
}

// parentPath is the parent of a clean fs path; the root is its own parent.
func parentPath(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

// dirCache keeps recent directory listings so that paging through a large
// directory with READDIR/READDIRPLUS reads it once, not once per page, and
// so cookies (indexes into the listing) stay consistent across pages. A
// request with cookie 0 always lists afresh.
type dirCache struct {
	mu sync.Mutex
	m  map[uint64]*dirListing
}

type dirListing struct {
	ents []fs.DirEntry
	at   time.Time
}

const (
	dirCacheMax = 64
	dirCacheTTL = 30 * time.Second
)

func (c *dirCache) get(id uint64, fresh bool, read func() ([]fs.DirEntry, error)) ([]fs.DirEntry, error) {
	now := time.Now()
	if !fresh {
		c.mu.Lock()
		l, ok := c.m[id]
		c.mu.Unlock()
		if ok && now.Sub(l.at) < dirCacheTTL {
			return l.ents, nil
		}
	}
	ents, err := read()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[uint64]*dirListing{}
	}
	if _, ok := c.m[id]; !ok && len(c.m) >= dirCacheMax {
		var oldest uint64
		var oldestAt time.Time
		first := true
		for k, v := range c.m {
			if first || v.at.Before(oldestAt) {
				oldest, oldestAt, first = k, v.at, false
			}
		}
		delete(c.m, oldest)
	}
	c.m[id] = &dirListing{ents: ents, at: now}
	c.mu.Unlock()
	return ents, nil
}
