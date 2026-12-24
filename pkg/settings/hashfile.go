package settings

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// HashFile is the hash table for something that reads and writes it often. A
// HashCache opens the database for each call: a few ms to read, and tens to
// write. A HashFile knows which keys there are, so that what isn't there costs
// nothing, reads over a connection that it holds for a while, and writes many
// entries in one transaction, a moment later.
type HashFile struct {
	c    HashCache
	high func(context.Context) int64
	gets chan hashGet
	wake chan struct{} // there is something to write
	stop chan struct{} // Close
	done chan struct{} // Write has ended
	once sync.Once
	// OnError is told what could not be read or written. Set it before Read
	// and Write run.
	OnError func(error)

	running atomic.Int32 // Read and Write

	mu      sync.Mutex
	known   map[int64]bool // the slots that are taken; all of them once loaded
	loaded  bool
	pending []hashWrite // in the order they came, until they are written
	bytes   int         // of their values
}

type hashGet struct {
	key   string
	reply chan hashReply // has room for the reply
}

type hashReply struct {
	e  HashEntry
	ok bool
}

type hashWrite struct {
	key   string
	value []byte // nil: only the meta, and without that only the use time
	meta  json.RawMessage
	drop  func(key string) bool // not nil: the entries that go

	forget *hashForget // nil: none; the others are empty then
}

const (
	hashIdle    = 5 * time.Second        // how long an unused connection is held
	hashGather  = 300 * time.Millisecond // how long a write waits for others
	hashPending = 64 << 20               // more than this isn't waited for: it is not kept
	hashBatch   = 4 << 20                // about the most in one transaction
)

// File is the hash table, held under the bytes that high says, which Write asks
// once. The caller runs Read and
// Write, each on a goroutine, and ends both with Close.
func (c HashCache) File(high func(context.Context) int64) *HashFile {
	f := &HashFile{c: c, high: high, known: map[int64]bool{},
		gets: make(chan hashGet), wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	f.running.Store(2)
	return f
}

// Close ends Read, and Write once it has written what there is.
func (f *HashFile) Close() { f.once.Do(func() { close(f.stop) }) }

// Done is closed when Read and Write have ended: nothing uses the database then.
func (f *HashFile) Done() <-chan struct{} { return f.done }

// ended is the end of Read or Write.
func (f *HashFile) ended() {
	if f.running.Add(-1) == 0 {
		close(f.done)
	}
}

func (f *HashFile) failed(ctx context.Context, err error) {
	if err != nil && f.OnError != nil && ctx.Err() == nil {
		f.OnError(err)
	}
}

// Get returns key's value and meta. It waits for Read.
func (f *HashFile) Get(ctx context.Context, key string) (HashEntry, bool) {
	e, missing := f.unwritten(key)
	if missing || e.Value != nil {
		return e, !missing
	}
	g := hashGet{key, make(chan hashReply, 1)}
	select {
	case f.gets <- g:
	case <-f.stop:
		return HashEntry{}, false
	case <-ctx.Done():
		return HashEntry{}, false
	}
	select {
	case r := <-g.reply:
		return r.e, r.ok
	case <-ctx.Done():
	}
	return HashEntry{}, false
}

// Read answers Get until ctx ends or Close.
func (f *HashFile) Read(ctx context.Context) {
	defer f.ended()
	// The slots are read now, so that the first Get needn't wait for them.
	for g, more := (hashGet{}), true; more; g, more = f.next(ctx, nil) {
		answered := g.reply == nil
		f.failed(ctx, f.c.s.read(ctx, func(db *sqlite3.Conn) error {
			if err := f.load(db); err != nil {
				return err
			}
			st, _, err := db.Prepare(hashGetSQL)
			if err != nil {
				return err
			}
			defer st.Close()
			idle := time.NewTimer(hashIdle)
			defer idle.Stop()
			for {
				if !answered {
					e, ok, err := f.get(st, g.key)
					if err != nil {
						return err
					}
					g.reply <- hashReply{e, ok}
					answered = true
				}
				select {
				case g = <-f.gets:
					answered = false
					continue
				default:
				}
				// Without a transaction it is in no writer's way.
				if err := db.Exec("COMMIT"); err != nil {
					return err
				}
				idle.Reset(hashIdle)
				next, more := f.next(ctx, idle.C)
				if ctx.Err() != nil {
					db.SetInterrupt(context.Background())
				}
				if more {
					g, answered = next, false
				}
				if err := db.Exec("BEGIN"); err != nil || !more {
					return err
				}
			}
		}))
		if !answered {
			g.reply <- hashReply{} // there is no database yet, or it can't be read
		}
	}
}

// next waits for a Get. false: Read is to end, or idle has come.
func (f *HashFile) next(ctx context.Context, idle <-chan time.Time) (hashGet, bool) {
	select {
	case <-ctx.Done():
	case <-f.stop:
	case <-idle:
	case g := <-f.gets:
		return g, true
	}
	return hashGet{}, false
}

// load reads which slots are taken. What another program puts there later is
// not seen; it is a miss.
func (f *HashFile) load(db *sqlite3.Conn) error {
	f.mu.Lock()
	loaded := f.loaded
	f.mu.Unlock()
	if loaded {
		return nil
	}
	var all []int64
	// The index has every hash, and none of the values.
	if err := each(db, `SELECT hash FROM hash INDEXED BY hash_lru`, func(st *sqlite3.Stmt) { all = append(all, st.ColumnInt64(0)) }); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range all {
		f.known[h] = true
	}
	f.loaded = true
	return nil
}

// unwritten is what is still to be written for key: its value and meta, or
// either, or neither. missing: key isn't in the database either.
func (f *HashFile) unwritten(key string) (e HashEntry, missing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e.Key = key
	gone := false // from the database too
	for _, w := range f.pending {
		if w.drop != nil && w.drop(key) {
			e, gone = HashEntry{Key: key}, true
		}
		if w.key == key && w.value != nil {
			e.Value = w.value
		}
		if w.key == key && w.meta != nil {
			e.Meta = w.meta
		}
	}
	e.Value = slices.Clone(e.Value)
	return e, e.Value == nil && (gone || f.loaded && !f.known[KeyHash(key)])
}

func (f *HashFile) get(st *sqlite3.Stmt, key string) (HashEntry, bool, error) {
	was, missing := f.unwritten(key)
	if missing || was.Value != nil {
		return was, !missing, nil
	}
	e, used, ok, err := hashGetIn(st, KeyHash(key), key)
	if !ok || err != nil {
		return e, false, err
	}
	if was.Meta != nil {
		e.Meta = was.Meta
	}
	if time.Now().UnixMilli()-used >= touchEvery {
		f.write(hashWrite{key: key})
	}
	return e, true, nil
}

// Put has value stored under key with meta, which is JSON, a moment later. The
// value is the file's from now on.
func (f *HashFile) Put(key string, value []byte, meta json.RawMessage) {
	if key == "" {
		return
	}
	if value == nil {
		value = []byte{}
	}
	f.write(hashWrite{key: key, value: value, meta: meta})
}

// SetMeta replaces key's meta a moment later, if key is there then.
func (f *HashFile) SetMeta(key string, meta json.RawMessage) {
	f.write(hashWrite{key: key, meta: meta})
}

// Drop removes the entries whose key which picks, a moment later; Get doesn't
// find them from now on. which may be called on any goroutine.
func (f *HashFile) Drop(which func(key string) bool) { f.write(hashWrite{drop: which}) }

func (f *HashFile) write(w hashWrite) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bytes+len(w.value) > hashPending {
		return
	}
	f.pending = append(f.pending, w)
	f.bytes += len(w.value)
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Write writes what Put and the others leave, until Close, or at once until ctx
// ends.
func (f *HashFile) Write(ctx context.Context) {
	defer f.ended()
	high := int64(0)
	for stopped := false; ; {
		select {
		case <-ctx.Done():
			return
		case <-f.stop:
			stopped = true
		case <-f.wake:
			select {
			case <-ctx.Done():
				return
			case <-f.stop:
				stopped = true
			case <-time.After(hashGather):
			}
		}
		if high == 0 {
			high = f.high(ctx)
		}
		for f.flush(ctx, high) {
		}
		if stopped {
			return
		}
	}
}

// flush writes one batch and reports whether there is more.
func (f *HashFile) flush(ctx context.Context, high int64) bool {
	f.mu.Lock()
	n, size := 0, 0
	for n < len(f.pending) && (n == 0 || size+len(f.pending[n].value) <= hashBatch) {
		size += len(f.pending[n].value)
		n++
	}
	batch := slices.Clone(f.pending[:n])
	f.mu.Unlock()
	if n == 0 {
		return false
	}
	var total HashTotal
	put := map[int64]bool{}
	err := f.c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, w := range batch {
			if g := w.forget; g != nil {
				if err := hashForgetIn(db, g.prefix, g.since); err != nil {
					return err
				}
				continue
			}
			h := KeyHash(w.key)
			var err error
			switch {
			case w.drop != nil:
				var went []int64
				went, err = hashDropIn(db, w.drop)
				for _, h := range went {
					put[h] = false
				}
			case int64(len(w.value)+len(w.key)+len(w.meta)) > high/8:
			case w.value != nil:
				put[h] = true
				total, err = hashPutIn(db, h, w.key, w.meta, w.value)
			case w.meta != nil:
				_, err = hashSetMetaIn(db, h, w.key, w.meta)
			default:
				err = hashTouchIn(db, h)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	f.failed(ctx, err)
	for _, w := range batch {
		if w.forget != nil {
			w.forget.done <- err
		}
	}
	f.mu.Lock()
	f.pending = slices.Delete(f.pending, 0, n) // also what can't be written
	f.bytes -= size
	if err == nil {
		maps.Copy(f.known, put)
	}
	more := len(f.pending) > 0
	f.mu.Unlock()
	if err == nil && total.Bytes > high {
		_, err := f.c.Evict(ctx, high, high-high/20)
		f.failed(ctx, err)
	}
	return more && ctx.Err() == nil
}
