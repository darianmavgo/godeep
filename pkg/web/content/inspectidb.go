package content

import (
	"encoding/json"
	"errors"

	"github.com/darianmavgo/gomium/web/idb"
)

// What the developer tools read and change of indexedDB. As in Chromium they open a
// database as the page does, so what the page has going on comes first
// (blink/renderer/modules/indexeddb/inspector_indexed_db_agent.cc).

// Database is one that is open for the developer tools.
type Database struct {
	Version uint64
	Stores  []*idb.Object
	p       *Page
	conn    int
	started map[int]func() // what waits for a transaction
}

// DatabaseNames are those of p's site.
func (p *Page) DatabaseNames() ([]string, error) {
	m, err := p.idbHub().List(p.placeKey())
	if err != nil {
		return nil, errors.New("Could not obtain database names.")
	}
	return sortedNames(m), nil
}

// OpenDatabase opens a database of p's site and gives it to then, on p's goroutine. It is
// closed when what then asks of it is done.
func (p *Page) OpenDatabase(name string, then func(*Database, error)) {
	h := p.idbHub()
	d := &Database{p: p, started: map[int]func(){}}
	h.Open(p.placeKey(), name, 0, p, func(event string, a ...any) {
		p.post(func() { // the hub has its lock now
			switch event {
			case "success":
				d.conn, d.Version = a[1].(int), a[2].(uint64)
				var m struct {
					Stores []*idb.Object `json:"stores"`
				}
				if err := json.Unmarshal([]byte(a[3].(string)), &m); err != nil {
					h.Close(d.conn)
					then(nil, errors.New("Could not open database."))
					return
				}
				d.Stores = m.Stores
				then(d, nil)
				h.Close(d.conn) // its transactions still end
			case "upgrade": // it was gone, and shall not come again by looking
				h.Abort(a[2].(int))
				h.Opened(a[0].(int))
				h.Close(a[1].(int))
				then(nil, errors.New("Aborted upgrade."))
			case "error":
				then(nil, errors.New("Could not open database."))
			case "versionchange":
				h.Heard(a[0].(int), a[1].(int))
			case "start":
				if fn := d.started[a[0].(int)]; fn != nil {
					delete(d.started, a[0].(int))
					fn()
				}
			}
		})
	})
}

// Do has fn use a store in a transaction once that starts. then gets the error of either.
func (d *Database) Do(store string, write bool, fn func(tx int, s *idb.Object) error, then func(error)) {
	h := d.p.idbHub()
	var s *idb.Object
	for _, o := range d.Stores {
		if o.Name == store {
			s = o
		}
	}
	if s == nil {
		then(errors.New("Could not get transaction"))
		return
	}
	tx, err := h.Begin(d.conn, write, []string{store})
	if err != nil {
		then(errors.New("Could not get transaction"))
		return
	}
	d.started[tx] = func() {
		if err := fn(tx, s); err != nil {
			h.Abort(tx)
			then(err)
			return
		}
		then(h.Commit(tx))
	}
}

// Databases is the hub that has them, for what Do does.
func (p *Page) Databases() *idb.Hub { return p.idbHub() }

// DropDatabase deletes a database of p's site and closes it for those who have it open.
func (p *Page) DropDatabase(name string) error {
	if p.idbHub().ForgetOne(p.placeKey(), name) != nil {
		return errors.New("Failed to delete database.")
	}
	return nil
}
