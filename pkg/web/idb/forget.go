package idb

// Forget deletes all databases of an origin at once. Connections to them end,
// with what they were doing; those who wait for one get a new database.
func (h *Hub) Forget(origin string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := map[string]bool{}
	var err error
	if h.save != nil {
		var list map[string]uint64
		if list, err = h.save.ListIDB(origin); err != nil {
			return err
		}
		for n := range list {
			names[n] = true
		}
	}
	for k := range h.dbs {
		if k[0] == origin {
			names[k[1]] = true
		}
	}
	for n := range names {
		if e := h.forgetOne(origin, n); e != nil && err == nil {
			err = e
		}
	}
	return err
}

// ForgetOne is Forget for one database.
func (h *Hub) ForgetOne(origin, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.forgetOne(origin, name)
}

func (h *Hub) forgetOne(origin, n string) (err error) {
	d := h.database(origin, n)
	waiting := d.opens
	d.opens = nil // they go on when it is empty
	for len(d.txs) > 0 {
		h.abort(d.txs[0])
	}
	for _, c := range d.conns {
		if !c.closed {
			c.tell("close", c.id)
		}
		c.closed = true
		h.drop(c)
	}
	if h.save != nil {
		err = h.save.DeleteIDB(origin, n)
	}
	d.version, d.lastStore, d.stores, d.loaded = 0, 0, nil, true
	for _, o := range waiting {
		if o.running { // its upgrade has been given up
			delete(h.opens, o.id)
			continue
		}
		o.acks = nil // of connections that are gone
		d.opens = append(d.opens, o)
	}
	h.tellChanged(d, nil)
	h.pump(d)
	return err
}
