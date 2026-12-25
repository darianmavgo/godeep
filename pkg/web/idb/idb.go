// Package idb is the engine behind indexedDB: the databases of a profile, which
// all its pages and workers share. It knows keys only as strings that sort as
// IndexedDB says keys do, and values only as strings: prelude/43_idb.js makes
// both, and has what scripts see.
//
// A Hub may be used from any goroutine. What it has to tell a page goes through
// the function that the page gave with Open, which must not call back into the
// Hub.
package idb

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Saver keeps databases between runs. Its errors end the transaction.
type Saver interface {
	LoadIDB(origin, name string) (*Saved, error) // nil: there is none
	SaveIDB(origin, name string, c Change) error
	DeleteIDB(origin, name string) error
	ListIDB(origin string) (map[string]uint64, error)
	SizeIDB(origin string) (int64, error) // of all its records
	// OldIDB gives what an older godeep has kept, by store: Key is the text of a
	// key and Value is JSON. It is nil once SaveIDB or DeleteIDB was called.
	OldIDB(origin, name string) (map[string][]Row, error)
}

// Saved is a database as it is kept: Meta is that of Change.
type Saved struct {
	Version uint64
	Meta    string
	Records []Record
}

// Record is one record of an object store. Keys has its keys in the indexes, as
// JSON.
type Record struct {
	Store     int
	Key       string
	Value     string
	IndexKeys string
}

// Change is what a transaction has done.
type Change struct {
	Version uint64
	Meta    string
	Dropped []int // stores whose records all go first
	Put     []Record
	Deleted []Record // Store and Key
}

// The errors that scripts see have the name of a DOMException before a colon.
var (
	ErrConstraint = errors.New("ConstraintError:A mutation operation in the transaction failed because a constraint was not satisfied.")
	ErrGone       = errors.New("InvalidStateError:The database is not open.")
)

type record struct {
	key, val string
	keys     map[int][]string // by index
}

type entry struct{ ik, pk string }

func (a entry) less(b entry) bool { return a.ik < b.ik || a.ik == b.ik && a.pk < b.pk }

// Index is an index of a store.
type Index struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Path   any    `json:"path"`
	Unique bool   `json:"unique"`
	Multi  bool   `json:"multi"`
	list   []entry
}

// Object is an object store.
type Object struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Path    any      `json:"path"`
	Auto    bool     `json:"auto"`
	Next    float64  `json:"next"`
	LastIdx int      `json:"last"`
	Indexes []*Index `json:"indexes"`
	recs    []*record
}

type database struct {
	origin, name string
	version      uint64
	lastStore    int
	stores       []*Object
	loaded       bool
	conns        map[int]*conn
	opens        []*open
	txs          []*tx // live, in the order they were made
}

type conn struct {
	id     int
	db     *database
	owner  any
	tell   func(event string, args ...any)
	closed bool // no more transactions; it is gone when those it has are done
}

type open struct {
	id      int
	db      *database
	owner   any
	tell    func(event string, args ...any)
	version uint64 // 0: as it is
	delete  bool
	acks    map[int]bool // connections whose versionchange events have not been handled
	asked   bool
	blocked bool
	running bool // its upgrade
}

type tx struct {
	id      int
	conn    *conn
	write   bool
	upgrade bool
	scope   map[string]bool // nil: all
	started bool
	undo    []func()
	touched map[touch]bool
	dropped map[int]bool
	meta    bool
}

type touch struct {
	store int
	key   string
}

// Hub has all databases.
type Hub struct {
	// Changed, if set, is told of what becomes of the databases of an origin: with a store
	// that its entries are others, without that a database is there, gone or of another
	// size. It is called with the hub locked. Set it before the first use.
	Changed func(origin, name, store string)

	mu    sync.Mutex
	save  Saver
	last  int
	dbs   map[[2]string]*database
	conns map[int]*conn
	opens map[int]*open
	txs   map[int]*tx
}

// Busy reports whether a transaction of owner goes on.
func (h *Hub) Busy(owner any) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.txs {
		if t.conn.owner == owner {
			return true
		}
	}
	return false
}

// Usage is how many bytes the records of an origin have.
func (h *Hub) Usage(origin string) (n int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.save != nil {
		n, _ = h.save.SizeIDB(origin)
		return n
	}
	for k, d := range h.dbs {
		if k[0] != origin {
			continue
		}
		for _, s := range d.stores {
			for _, r := range s.recs {
				n += int64(len(r.key) + len(r.val))
			}
		}
	}
	return n
}

// New makes a hub that keeps its databases with save, or only in memory if that
// is nil.
func New(save Saver) *Hub {
	return &Hub{save: save, dbs: map[[2]string]*database{}, conns: map[int]*conn{}, opens: map[int]*open{}, txs: map[int]*tx{}}
}

func (h *Hub) next() int { h.last++; return h.last }

type meta struct {
	Last   int       `json:"last"`
	Stores []*Object `json:"stores"`
}

func (d *database) meta() string {
	b, _ := json.Marshal(meta{d.lastStore, d.stores})
	return string(b)
}

func (h *Hub) load(d *database) error {
	if d.loaded || h.save == nil {
		d.loaded = true
		return nil
	}
	s, err := h.save.LoadIDB(d.origin, d.name)
	if err != nil {
		return err
	}
	d.loaded = true
	if s == nil {
		return nil
	}
	var m meta
	if err := json.Unmarshal([]byte(s.Meta), &m); err != nil {
		return err
	}
	d.version, d.lastStore, d.stores = s.Version, m.Last, m.Stores
	by := map[int]*Object{}
	for _, o := range d.stores {
		by[o.ID] = o
	}
	for _, r := range s.Records {
		o := by[r.Store]
		if o == nil {
			continue
		}
		rec := &record{key: r.Key, val: r.Value}
		_ = json.Unmarshal([]byte(r.IndexKeys), &rec.keys)
		o.recs = append(o.recs, rec)
	}
	for _, o := range d.stores {
		slices.SortFunc(o.recs, func(a, b *record) int { return strings.Compare(a.key, b.key) })
		for _, x := range o.Indexes {
			for _, r := range o.recs {
				for _, k := range r.keys[x.ID] {
					x.list = append(x.list, entry{k, r.key})
				}
			}
			sort.Slice(x.list, func(i, j int) bool { return x.list[i].less(x.list[j]) })
		}
	}
	return nil
}

func (h *Hub) database(origin, name string) *database {
	k := [2]string{origin, name}
	d := h.dbs[k]
	if d == nil {
		d = &database{origin: origin, name: name, conns: map[int]*conn{}}
		h.dbs[k] = d
	}
	return d
}

// Open asks for a connection, at a version unless that is 0, and gives the
// number of the request. tell gets what comes of it, on whatever goroutine:
//
//	success (request, connection, version, meta)
//	upgrade (request, connection, transaction, old version, version, meta)
//	blocked (request, old version, version)
//	error (request, message)
//	deleted (request, old version)
//	versionchange (request of another, connection, old version, version)
//	start (transaction)
//	close (connection), when Forget has ended it
//
// After an upgrade, or a versionchange that has been handled, the page has to
// call Opened or Heard.
func (h *Hub) Open(origin, name string, version uint64, owner any, tell func(string, ...any)) int {
	return h.ask(origin, name, version, false, owner, tell)
}

// Delete asks for a database to be deleted.
func (h *Hub) Delete(origin, name string, owner any, tell func(string, ...any)) int {
	return h.ask(origin, name, 0, true, owner, tell)
}

func (h *Hub) ask(origin, name string, version uint64, del bool, owner any, tell func(string, ...any)) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.database(origin, name)
	o := &open{id: h.next(), db: d, owner: owner, tell: tell, version: version, delete: del}
	h.opens[o.id] = o
	d.opens = append(d.opens, o)
	h.pump(d)
	return o.id
}

func (h *Hub) done(o *open) {
	delete(h.opens, o.id)
	if i := slices.Index(o.db.opens, o); i >= 0 {
		o.db.opens = slices.Delete(o.db.opens, i, i+1)
	}
}

// pump goes on with the first request for d.
func (h *Hub) pump(d *database) {
	for len(d.opens) > 0 {
		o := d.opens[0]
		if o.running || len(o.acks) > 0 {
			return
		}
		if err := h.load(d); err != nil {
			h.done(o)
			o.tell("error", o.id, "UnknownError:"+err.Error())
			continue
		}
		version := o.version
		if version == 0 {
			version = max(1, d.version)
		}
		if !o.delete && version < d.version {
			h.done(o)
			o.tell("error", o.id, "VersionError:The requested version is less than the existing version.")
			continue
		}
		if !o.delete && version == d.version {
			h.done(o)
			c := h.connect(o)
			o.tell("success", o.id, c.id, d.version, d.meta())
			continue
		}
		if len(d.conns) > 0 {
			if !o.asked {
				o.asked, o.acks = true, map[int]bool{}
				for _, c := range d.conns {
					if !c.closed {
						o.acks[c.id] = true
						c.tell("versionchange", o.id, c.id, d.version, o.want())
					}
				}
				if len(o.acks) > 0 {
					return
				}
			}
			if !o.blocked {
				o.blocked = true
				for _, c := range d.conns {
					if !c.closed {
						o.tell("blocked", o.id, d.version, o.want())
						break
					}
				}
			}
			return
		}
		if o.delete {
			old := d.version
			var err error
			if h.save != nil {
				err = h.save.DeleteIDB(d.origin, d.name)
			}
			h.done(o)
			if err != nil {
				o.tell("error", o.id, "UnknownError:"+err.Error())
				continue
			}
			d.version, d.lastStore, d.stores = 0, 0, nil
			h.tellChanged(d, nil)
			o.tell("deleted", o.id, old)
			continue
		}
		o.running = true
		c := h.connect(o)
		t := &tx{id: h.next(), conn: c, write: true, upgrade: true, started: true, meta: true, touched: map[touch]bool{}, dropped: map[int]bool{}}
		h.txs[t.id] = t
		d.txs = append(d.txs, t)
		old := d.version
		stores, last := d.stores, d.lastStore
		t.undo = append(t.undo, func() { d.version, d.stores, d.lastStore = old, stores, last })
		d.stores = slices.Clone(stores)
		d.version = version
		o.tell("upgrade", o.id, c.id, t.id, old, version, d.meta())
		return
	}
}

// want is the new version for the events, nil when it is deleted.
func (o *open) want() any {
	if o.delete {
		return nil
	}
	return max(1, o.version)
}

func (h *Hub) connect(o *open) *conn {
	c := &conn{id: h.next(), db: o.db, owner: o.owner, tell: o.tell}
	h.conns[c.id] = c
	o.db.conns[c.id] = c
	return c
}

// Old is what an older godeep has kept of the database that a transaction makes.
func (h *Hub) Old(id int) (map[string][]Row, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.txs[id]
	if t == nil || h.save == nil {
		return nil, nil
	}
	return h.save.OldIDB(t.conn.db.origin, t.conn.db.name)
}

// Heard says that a connection has handled the versionchange event for the request.
func (h *Hub) Heard(request, connection int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.opens[request]; o != nil && o.acks[connection] {
		delete(o.acks, connection)
		h.pump(o.db)
	}
}

// Opened says that the request is over after an upgrade.
func (h *Hub) Opened(request int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if o := h.opens[request]; o != nil {
		h.done(o)
		h.pump(o.db)
	}
}

// Close closes a connection once its transactions are done.
func (h *Hub) Close(id int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[id]; c != nil {
		c.closed = true
		h.drop(c)
	}
}

func (h *Hub) drop(c *conn) {
	if !c.closed {
		return
	}
	for _, t := range c.db.txs {
		if t.conn == c {
			return
		}
	}
	delete(h.conns, c.id)
	delete(c.db.conns, c.id)
	h.pump(c.db)
}

// Leave ends all that owner has.
func (h *Hub) Leave(owner any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.txs {
		if t.conn.owner == owner {
			h.abort(t)
		}
	}
	for _, c := range h.conns {
		if c.owner == owner {
			for _, o := range c.db.opens { // no answer will come
				delete(o.acks, c.id)
			}
			c.closed = true
			h.drop(c)
		}
	}
	for _, o := range h.opens {
		if o.owner == owner {
			h.done(o)
			h.pump(o.db)
		}
	}
}

// List gives the names and versions of the databases of an origin.
func (h *Hub) List(origin string) (map[string]uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]uint64{}
	if h.save != nil {
		list, err := h.save.ListIDB(origin)
		if err != nil {
			return nil, err
		}
		for n, v := range list {
			out[n] = v
		}
	}
	for k, d := range h.dbs {
		if k[0] != origin || !d.loaded {
			continue
		}
		delete(out, d.name)
		v := d.version
		if len(d.opens) > 0 && d.opens[0].running {
			v = 0 // not yet
		}
		if v > 0 {
			out[d.name] = v
		}
	}
	return out, nil
}

// Begin makes a transaction over the stores with those names. It may use the
// other methods once it has started.
func (h *Hub) Begin(connection int, write bool, stores []string) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.conns[connection]
	if c == nil || c.closed {
		return 0, ErrGone
	}
	t := &tx{id: h.next(), conn: c, write: write, scope: map[string]bool{}, touched: map[touch]bool{}, dropped: map[int]bool{}}
	for _, s := range stores {
		t.scope[s] = true
	}
	h.txs[t.id] = t
	c.db.txs = append(c.db.txs, t)
	h.starts(c.db)
	return t.id, nil
}

// starts starts the transactions of d that no other one is in the way of.
func (h *Hub) starts(d *database) {
	for i, t := range d.txs {
		if t.started || slices.ContainsFunc(d.txs[:i], func(o *tx) bool { return (o.write || t.write) && meets(o, t) }) {
			continue
		}
		t.started = true
		t.conn.tell("start", t.id)
	}
}

func meets(a, b *tx) bool {
	if a.scope == nil || b.scope == nil {
		return true
	}
	for s := range a.scope {
		if b.scope[s] {
			return true
		}
	}
	return false
}

func (h *Hub) finish(t *tx) {
	d := t.conn.db
	delete(h.txs, t.id)
	if i := slices.Index(d.txs, t); i >= 0 {
		d.txs = slices.Delete(d.txs, i, i+1)
	}
	h.starts(d)
	h.drop(t.conn)
}

// Commit keeps what a transaction has done.
func (h *Hub) Commit(id int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.txs[id]
	if t == nil {
		return ErrGone
	}
	d := t.conn.db
	if h.save != nil && (t.meta || len(t.touched) > 0 || len(t.dropped) > 0) {
		c := Change{Version: d.version, Meta: d.meta()}
		for s := range t.dropped {
			c.Dropped = append(c.Dropped, s)
		}
		by := map[int]*Object{}
		for _, o := range d.stores {
			by[o.ID] = o
		}
		for k := range t.touched {
			o := by[k.store]
			if o == nil {
				continue
			}
			if r := o.find(k.key); r != nil {
				b, _ := json.Marshal(r.keys)
				c.Put = append(c.Put, Record{k.store, r.key, r.val, string(b)})
			} else {
				c.Deleted = append(c.Deleted, Record{Store: k.store, Key: k.key})
			}
		}
		if err := h.save.SaveIDB(d.origin, d.name, c); err != nil {
			h.abort(t)
			return errors.New("QuotaExceededError:" + err.Error())
		}
	}
	if t.meta || len(t.touched) > 0 || len(t.dropped) > 0 {
		h.tellChanged(d, t)
	}
	h.finish(t)
	return nil
}

// tellChanged tells of d, and of the stores in which t has changed entries.
func (h *Hub) tellChanged(d *database, t *tx) {
	if h.Changed == nil {
		return
	}
	for _, o := range d.stores {
		if t == nil {
			break
		}
		is := t.dropped[o.ID]
		for k := range t.touched {
			is = is || k.store == o.ID
		}
		if is {
			h.Changed(d.origin, d.name, o.Name)
		}
	}
	h.Changed(d.origin, d.name, "")
}

// Abort undoes what a transaction has done.
func (h *Hub) Abort(id int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t := h.txs[id]; t != nil {
		h.abort(t)
	}
}

func (h *Hub) abort(t *tx) {
	for i := len(t.undo) - 1; i >= 0; i-- {
		t.undo[i]()
	}
	if t.upgrade {
		t.conn.closed = true
	}
	h.finish(t)
}
