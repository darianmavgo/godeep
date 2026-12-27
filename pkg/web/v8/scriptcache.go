package v8

import (
	"container/list"
	"crypto/sha256"
	"io"
	"sync"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
)

// ScriptCache limits.
const (
	// DefaultScriptCacheBytes is the default source-byte budget for cached
	// compiled Ignition scripts per browser profile or session.
	DefaultScriptCacheBytes = 64 << 20
	// DefaultScriptCacheMaxEntry is the largest single script body kept.
	DefaultScriptCacheMaxEntry = 16 << 20
	// DefaultScriptCacheMinEntry skips tiny inline snippets so the cache stays
	// dedicated to real page bundles.
	DefaultScriptCacheMinEntry = 4 << 10
)

// ScriptCacheStats reports ScriptCache usage and hit rates.
type ScriptCacheStats struct {
	Entries int
	Bytes   int64
	Hits    int64
	Misses  int64
}

type scriptCacheKey struct {
	hash   [32]byte
	length int
	name   string
	line   int
	col    int
	expRe  bool
	hide   bool
	module bool
}

func makeScriptCacheKey(src, name string, line, col int, expRe, hide bool) scriptCacheKey {
	h := sha256.New()
	_, _ = io.WriteString(h, src)
	var sum [32]byte
	h.Sum(sum[:0])
	return scriptCacheKey{
		hash:   sum,
		length: len(src),
		name:   name,
		line:   line,
		col:    col,
		expRe:  expRe,
		hide:   hide,
	}
}

type scriptCacheEntry struct {
	key    scriptCacheKey
	shared *ignition.Shared
	module *sharedModule // instead of shared
	size   int64
}

// sharedModule is a module for many isolates. Nothing changes prog, which has no more than
// the imports and exports.
type sharedModule struct {
	prog *ast.Program
	code *ignition.SharedModule
}

// ScriptCache is a bounded, concurrency-safe LRU cache of parsed and compiled
// Ignition scripts (*ignition.Shared) shared across isolates (tabs, reloads,
// frames, workers) without global mutable state.
type ScriptCache struct {
	mu       sync.Mutex
	maxBytes int64
	maxEntry int64
	minEntry int
	bytes    int64
	hits     int64
	misses   int64
	lru      list.List
	entries  map[scriptCacheKey]*list.Element
}

// NewScriptCache creates a ScriptCache with the given source-byte budget.
// Passing maxBytes <= 0 uses DefaultScriptCacheBytes.
func NewScriptCache(maxBytes int64) *ScriptCache {
	if maxBytes <= 0 {
		maxBytes = DefaultScriptCacheBytes
	}
	return &ScriptCache{
		maxBytes: maxBytes,
		maxEntry: DefaultScriptCacheMaxEntry,
		minEntry: DefaultScriptCacheMinEntry,
		entries:  make(map[scriptCacheKey]*list.Element),
	}
}

func (c *ScriptCache) eligible(n int) bool {
	if c == nil {
		return false
	}
	return n >= c.minEntry && int64(n) <= c.maxEntry && int64(n) <= c.maxBytes
}

func (c *ScriptCache) get(k scriptCacheKey) (*ignition.Shared, bool) {
	e, ok := c.find(k)
	return e.shared, ok
}

func (c *ScriptCache) find(k scriptCacheKey) (scriptCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[k]; ok {
		c.lru.MoveToFront(el)
		c.hits++
		return *el.Value.(*scriptCacheEntry), true
	}
	c.misses++
	return scriptCacheEntry{}, false
}

func (c *ScriptCache) put(k scriptCacheKey, s *ignition.Shared, size int64) {
	if s != nil {
		c.keep(scriptCacheEntry{key: k, shared: s, size: size})
	}
}

func (c *ScriptCache) keep(e scriptCacheEntry) {
	k, size := e.key, e.size
	if size <= 0 || size > c.maxEntry || size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[k]; ok {
		ent := el.Value.(*scriptCacheEntry)
		c.bytes -= ent.size
		*ent = e
		c.bytes += size
		c.lru.MoveToFront(el)
	} else {
		el := c.lru.PushFront(&e)
		c.entries[k] = el
		c.bytes += size
	}
	for c.bytes > c.maxBytes {
		back := c.lru.Back()
		if back == nil {
			break
		}
		ent := c.lru.Remove(back).(*scriptCacheEntry)
		delete(c.entries, ent.key)
		c.bytes -= ent.size
	}
}

// Clear drops all cached compiled scripts.
func (c *ScriptCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lru.Init()
	clear(c.entries)
	c.bytes = 0
}

// Stats returns a snapshot of the cache's size and hit/miss counts.
func (c *ScriptCache) Stats() ScriptCacheStats {
	if c == nil {
		return ScriptCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return ScriptCacheStats{
		Entries: len(c.entries),
		Bytes:   c.bytes,
		Hits:    c.hits,
		Misses:  c.misses,
	}
}
