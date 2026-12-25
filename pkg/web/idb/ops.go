package idb

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
)

func (o *Object) at(key string) (int, bool) {
	i := sort.Search(len(o.recs), func(i int) bool { return o.recs[i].key >= key })
	return i, i < len(o.recs) && o.recs[i].key == key
}

func (o *Object) find(key string) *record {
	if i, ok := o.at(key); ok {
		return o.recs[i]
	}
	return nil
}

func (x *Index) at(e entry) (int, bool) {
	i := sort.Search(len(x.list), func(i int) bool { return !x.list[i].less(e) })
	return i, i < len(x.list) && x.list[i] == e
}

func (x *Index) has(ik string) (entry, bool) {
	i, _ := x.at(entry{ik: ik})
	if i < len(x.list) && x.list[i].ik == ik {
		return x.list[i], true
	}
	return entry{}, false
}

func (o *Object) put(r *record) {
	if i, ok := o.at(r.key); ok {
		o.recs[i] = r
	} else {
		o.recs = slices.Insert(o.recs, i, r)
	}
	o.link(r)
}

func (o *Object) link(r *record) {
	for _, x := range o.Indexes {
		for _, k := range r.keys[x.ID] {
			if i, ok := x.at(entry{k, r.key}); !ok {
				x.list = slices.Insert(x.list, i, entry{k, r.key})
			}
		}
	}
}

func (o *Object) unlink(r *record) {
	for _, x := range o.Indexes {
		for _, k := range r.keys[x.ID] {
			if i, ok := x.at(entry{k, r.key}); ok {
				x.list = slices.Delete(x.list, i, i+1)
			}
		}
	}
}

func (o *Object) remove(key string) *record {
	i, ok := o.at(key)
	if !ok {
		return nil
	}
	r := o.recs[i]
	o.recs = slices.Delete(o.recs, i, i+1)
	o.unlink(r)
	return r
}

// use is the store of a transaction that a method is for.
func (h *Hub) use(id, store int, write bool) (*tx, *Object, error) {
	t := h.txs[id]
	if t == nil || !t.started || write && !t.write {
		return nil, nil, errors.New("TransactionInactiveError:The transaction is not active.")
	}
	for _, o := range t.conn.db.stores {
		if o.ID == store {
			return t, o, nil
		}
	}
	return nil, nil, errors.New("InvalidStateError:The object store has been deleted.")
}

func (o *Object) index(id int) *Index {
	for _, x := range o.Indexes {
		if x.ID == id {
			return x
		}
	}
	return nil
}

// Range is a range of keys; a bound that is "" is none.
type Range struct {
	Lower, Upper         string
	LowerOpen, UpperOpen bool
}

func (r Range) below(k string) bool {
	return r.Lower != "" && (k < r.Lower || r.LowerOpen && k == r.Lower)
}
func (r Range) above(k string) bool {
	return r.Upper != "" && (k > r.Upper || r.UpperOpen && k == r.Upper)
}

// view is a store or an index as a list of entries.
type view struct {
	o *Object
	x *Index
}

func (v view) len() int {
	if v.x != nil {
		return len(v.x.list)
	}
	return len(v.o.recs)
}

func (v view) entry(i int) entry {
	if v.x != nil {
		return v.x.list[i]
	}
	return entry{v.o.recs[i].key, v.o.recs[i].key}
}

func (v view) value(i int) string {
	if v.x == nil {
		return v.o.recs[i].val
	}
	if r := v.o.find(v.x.list[i].pk); r != nil {
		return r.val
	}
	return ""
}

func (v view) bounds(r Range) (int, int) {
	n := v.len()
	lo := sort.Search(n, func(i int) bool { return !r.below(v.entry(i).ik) })
	hi := sort.Search(n, func(i int) bool { return r.above(v.entry(i).ik) })
	return lo, max(lo, hi)
}

// Row is a record that was found.
type Row struct{ Key, Primary, Value string }

// Query says what to find.
type Query struct {
	Tx, Store, Index int // Index 0: the store itself
	Range            Range
	Prev, Unique     bool
	Limit            int  // 0: all
	Values           bool // else only the keys
	// After, if it is not nil, is the place of a cursor: what comes next. With
	// To the next one is not before that key, and with ToPrimary not before that
	// primary key there.
	After         *Row
	To, ToPrimary string
	Skip          int
}

// Find gives the records that q asks for, in order.
func (h *Hub) Find(q Query) ([]Row, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, o, err := h.use(q.Tx, q.Store, false)
	if err != nil {
		return nil, err
	}
	v := view{o: o}
	if q.Index != 0 {
		if v.x = o.index(q.Index); v.x == nil {
			return nil, errors.New("InvalidStateError:The index has been deleted.")
		}
	}
	lo, hi := v.bounds(q.Range)
	var out []Row
	last, first := "", true
	skip := q.Skip
	take := func(i int) bool { // reports whether there may be more
		e := v.entry(i)
		if a := q.After; a != nil {
			c := entry{a.Key, a.Primary}
			switch {
			case q.Unique && (q.Prev && e.ik >= a.Key || !q.Prev && e.ik <= a.Key),
				!q.Prev && !c.less(e), q.Prev && !e.less(c):
				return true
			}
		}
		if q.To != "" {
			to := entry{q.To, q.ToPrimary}
			if !q.Prev && e.less(to) || q.Prev && (e.ik > to.ik || e.ik == to.ik && to.pk != "" && e.pk > to.pk) {
				return true
			}
		}
		if q.Unique && !first && e.ik == last {
			return true
		}
		first, last = false, e.ik
		if q.Unique && q.Prev && v.x != nil { // the first of those with the key
			i = sort.Search(len(v.x.list), func(j int) bool { return v.x.list[j].ik >= e.ik })
			e = v.entry(i)
		}
		if skip > 0 {
			skip--
			return true
		}
		r := Row{Key: e.ik, Primary: e.pk}
		if q.Values {
			r.Value = v.value(i)
		}
		out = append(out, r)
		return q.Limit == 0 || len(out) < q.Limit
	}
	if q.Prev {
		if q.After != nil {
			hi = min(hi, sort.Search(v.len(), func(i int) bool { return v.entry(i).ik > q.After.Key }))
		}
		for i := hi - 1; i >= lo && take(i); i-- {
		}
		return out, nil
	}
	if q.After != nil {
		lo = max(lo, sort.Search(v.len(), func(i int) bool { return v.entry(i).ik >= q.After.Key }))
	}
	if q.To != "" {
		lo = max(lo, sort.Search(v.len(), func(i int) bool { return v.entry(i).ik >= q.To }))
	}
	for i := lo; i < hi && take(i); i++ {
	}
	return out, nil
}

// Count is how many records of a store or an index are in r.
func (h *Hub) Count(id, store, index int, r Range) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, o, err := h.use(id, store, false)
	if err != nil {
		return 0, err
	}
	v := view{o: o}
	if index != 0 {
		v.x = o.index(index)
	}
	lo, hi := v.bounds(r)
	return hi - lo, nil
}

// NextKey is the key generator's next number, or 0 when it has no more. Seen
// moves it on, once that key is used.
func (h *Hub) NextKey(id, store int) (float64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, o, err := h.use(id, store, true)
	if err != nil || o.Next > 1<<53 {
		return 0, err
	}
	return max(1, o.Next), nil
}

// Generator is the key generator's next number, for who only looks.
func (h *Hub) Generator(id, store int) (float64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, o, err := h.use(id, store, false)
	if err != nil {
		return 0, err
	}
	return max(1, o.Next), nil
}

// Seen moves the key generator past a number that was used as a key.
func (h *Hub) Seen(id, store int, n float64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, o, err := h.use(id, store, true)
	if err != nil || n < max(1, o.Next) {
		return err
	}
	was := o.Next
	t.undo = append(t.undo, func() { o.Next = was })
	t.meta = true
	if o.Next = n + 1; n >= 1<<53 {
		o.Next = 1<<53 + 2 // the next number that a float64 has
	}
	return nil
}

// Put stores a record. keys has its keys in the indexes.
func (h *Hub) Put(id, store int, key, val string, keys map[int][]string, add bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, o, err := h.use(id, store, true)
	if err != nil {
		return err
	}
	old := o.find(key)
	if add && old != nil {
		return errors.New("ConstraintError:Key already exists in the object store.")
	}
	for _, x := range o.Indexes {
		if !x.Unique {
			continue
		}
		for _, k := range keys[x.ID] {
			i, _ := x.at(entry{ik: k})
			for ; i < len(x.list) && x.list[i].ik == k; i++ {
				if x.list[i].pk != key {
					return errors.New("ConstraintError:Unable to add key to index '" + x.Name + "': at least one key does not satisfy the uniqueness requirements.")
				}
			}
		}
	}
	if old != nil {
		o.unlink(old)
	}
	o.put(&record{key, val, keys})
	t.touched[touch{store, key}] = true
	t.undo = append(t.undo, func() {
		o.remove(key)
		if old != nil {
			o.put(old)
		}
	})
	return nil
}

// Remove deletes the records in r.
func (h *Hub) Remove(id, store int, r Range) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, o, err := h.use(id, store, true)
	if err != nil {
		return err
	}
	if r == (Range{}) {
		recs, lists := o.recs, make([][]entry, len(o.Indexes))
		idx := slices.Clone(o.Indexes)
		for i, x := range idx {
			lists[i], x.list = x.list, nil
		}
		o.recs = nil
		t.dropped[store] = true
		var was []touch // what is no longer to be said, as all records go
		for k := range t.touched {
			if k.store == store {
				was = append(was, k)
			}
		}
		for _, k := range was {
			delete(t.touched, k)
		}
		t.undo = append(t.undo, func() {
			o.recs = recs
			for i, x := range idx {
				x.list = lists[i]
			}
		})
		return nil
	}
	lo, hi := view{o: o}.bounds(r)
	gone := slices.Clone(o.recs[lo:hi])
	o.recs = slices.Delete(o.recs, lo, hi)
	for _, rec := range gone {
		o.unlink(rec)
		t.touched[touch{store, rec.key}] = true
	}
	t.undo = append(t.undo, func() {
		for _, rec := range gone {
			o.put(rec)
		}
	})
	return nil
}

// upgrading is the transaction id if it may change the stores.
func (h *Hub) upgrading(id int) (*tx, *database, error) {
	t := h.txs[id]
	if t == nil || !t.upgrade {
		return nil, nil, errors.New("InvalidStateError:The database is not running a version change transaction.")
	}
	return t, t.conn.db, nil
}

// CreateStore makes an object store and gives its number.
func (h *Hub) CreateStore(id int, name, path string, auto bool) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, d, err := h.upgrading(id)
	if err != nil {
		return 0, err
	}
	d.lastStore++
	o := &Object{ID: d.lastStore, Name: name, Auto: auto, Next: 1}
	_ = json.Unmarshal([]byte(path), &o.Path)
	d.stores = append(d.stores, o)
	return o.ID, nil
}

// DeleteStore takes an object store away.
func (h *Hub) DeleteStore(id, store int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, d, err := h.upgrading(id)
	if err != nil {
		return err
	}
	was := d.stores
	t.undo = append(t.undo, func() { d.stores = was })
	d.stores = slices.DeleteFunc(slices.Clone(was), func(o *Object) bool { return o.ID == store })
	t.dropped[store] = true
	return nil
}

// Rename gives a store, or an index of it, another name.
func (h *Hub) Rename(id, store, index int, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, _, err := h.upgrading(id)
	if err != nil {
		return err
	}
	_, o, err := h.use(id, store, true)
	if err != nil {
		return err
	}
	to := &o.Name
	if index != 0 {
		x := o.index(index)
		if x == nil {
			return errors.New("InvalidStateError:The index has been deleted.")
		}
		to = &x.Name
	}
	was := *to
	t.undo = append(t.undo, func() { *to = was })
	*to = name
	return nil
}

// CreateIndex makes an index and gives its number. The records that are there
// come into it with Fill.
func (h *Hub) CreateIndex(id, store int, name, path string, unique, multi bool) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, _, err := h.upgrading(id)
	if err != nil {
		return 0, err
	}
	_, o, err := h.use(id, store, true)
	if err != nil {
		return 0, err
	}
	was, last := o.Indexes, o.LastIdx
	t.undo = append(t.undo, func() { o.Indexes, o.LastIdx = was, last })
	o.LastIdx++
	x := &Index{ID: o.LastIdx, Name: name, Unique: unique, Multi: multi}
	_ = json.Unmarshal([]byte(path), &x.Path)
	o.Indexes = append(slices.Clone(was), x)
	return x.ID, nil
}

// Fill gives the records of a store their keys in an index.
func (h *Hub) Fill(id, store, index int, keys map[string][]string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, o, err := h.use(id, store, true)
	if err != nil {
		return err
	}
	x := o.index(index)
	if x == nil {
		return nil // it is gone again
	}
	for pk, list := range keys {
		r := o.find(pk)
		if r == nil {
			continue
		}
		n := &record{key: r.key, val: r.val, keys: map[int][]string{}}
		for i, k := range r.keys {
			n.keys[i] = k
		}
		n.keys[index] = list
		i, _ := o.at(pk)
		o.recs[i] = n
		t.undo = append(t.undo, func() {
			if i, ok := o.at(pk); ok {
				o.recs[i] = r
			}
		})
		t.touched[touch{store, pk}] = true
		for _, k := range list {
			x.list = append(x.list, entry{k, pk})
		}
	}
	sort.Slice(x.list, func(i, j int) bool { return x.list[i].less(x.list[j]) })
	if x.Unique {
		for i := 1; i < len(x.list); i++ {
			if x.list[i].ik == x.list[i-1].ik {
				return errors.New("ConstraintError:Unable to add key to index '" + x.Name + "': at least one key does not satisfy the uniqueness requirements.")
			}
		}
	}
	return nil
}

// DeleteIndex takes an index away.
func (h *Hub) DeleteIndex(id, store, index int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, _, err := h.upgrading(id)
	if err != nil {
		return err
	}
	_, o, err := h.use(id, store, true)
	if err != nil {
		return err
	}
	was := o.Indexes
	t.undo = append(t.undo, func() { o.Indexes = was })
	o.Indexes = slices.DeleteFunc(slices.Clone(was), func(x *Index) bool { return x.ID == index })
	return nil
}
