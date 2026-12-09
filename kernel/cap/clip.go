package cap

import "sync"

// Clipboard is an in-process UTF-8 clipboard capability passed to processes
// (e.g. desktop terminals, Gio apps, pbcopy/pbpaste) so copy and paste work
// offline on bare metal without depending on a Parallels clipd host.
type Clipboard interface {
	Get() []byte
	Set([]byte)
}

// MemClipboard is a concurrency-safe in-memory Clipboard.
type MemClipboard struct {
	mu   sync.RWMutex
	data []byte
}

// Get returns a copy of the stored clipboard bytes.
func (c *MemClipboard) Get() []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.data) == 0 {
		return nil
	}
	out := make([]byte, len(c.data))
	copy(out, c.data)
	return out
}

// Set replaces the stored clipboard bytes with a copy of data.
func (c *MemClipboard) Set(data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(data) == 0 {
		c.data = nil
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	c.data = cp
}
