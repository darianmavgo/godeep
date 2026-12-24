package settings

import (
	"context"

	"github.com/ncruces/go-sqlite3"
)

// Upgrade brings a database that an older godeep wrote up to this one, which
// the first write does otherwise: for what a migration moves, and a program
// reads before it writes.
func (s *Store) Upgrade(ctx context.Context) error {
	v := 0
	err := s.read(ctx, func(db *sqlite3.Conn) (err error) {
		v, err = userVersion(db)
		return err
	})
	if err != nil || v == 0 || v >= s.known() {
		return err
	}
	return s.tx(ctx, true, func(*sqlite3.Conn) error { return nil })
}

// gomiumSchema copies what the browser kept as GoFar: how its start page
// looks, the choices of its built-in pages, and the size of its HTTP cache.
// Cookies, history, bookmarks and the storage of sites are in tables that
// never had its name (web.go).
const gomiumSchema = `
	INSERT OR IGNORE INTO settings (ns, key, value, updated)
		SELECT replace(ns, 'gofar', 'gomium'), key, value, updated FROM settings
		WHERE ns IN ('pkg.godeep/apps/gofar', 'pkg.godeep/apps/gofar/gofargio');
	INSERT OR IGNORE INTO settings_for (target, ns, key, value, updated)
		SELECT target, replace(ns, 'gofar', 'gomium'), key, value, updated FROM settings_for
		WHERE ns IN ('pkg.godeep/apps/gofar', 'pkg.godeep/apps/gofar/gofargio');
`
