package settings

import (
	"context"

	"github.com/ncruces/go-sqlite3"

	"github.com/darianmavgo/gomium/web/idb"
)

// webIDBSchema is the migration for what pages keep with indexedDB, a row for
// each database and each record. Its keys sort as IndexedDB's do. The older
// web_idb_stores and web_idb_records, which had neither indexes nor versions,
// stay as they are: they are read once, when a site makes the database again
// (prelude/43_idb.js), and web_indexeddb_carried says for which that is over.
const webIDBSchema = `
CREATE TABLE IF NOT EXISTS web_indexeddb (
	origin  TEXT NOT NULL,
	name    BLOB NOT NULL,
	version INTEGER NOT NULL,
	meta    TEXT NOT NULL,
	PRIMARY KEY (origin, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_indexeddb_records (
	origin     TEXT NOT NULL,
	name       BLOB NOT NULL,
	store      INTEGER NOT NULL,
	key        BLOB NOT NULL,
	value      BLOB NOT NULL,
	index_keys BLOB NOT NULL,
	PRIMARY KEY (origin, name, store, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_indexeddb_carried (
	origin TEXT NOT NULL,
	name   BLOB NOT NULL,
	PRIMARY KEY (origin, name)
) WITHOUT ROWID;
`

// carried says that what an older godeep has kept of a database is not to come
// back any more.
func carried(db *sqlite3.Conn, origin, name string) error {
	return eachRow(db, `INSERT OR IGNORE INTO web_indexeddb_carried(origin, name) SELECT origin, ? FROM web_idb_stores WHERE origin = ? AND db_name = ? LIMIT 1`,
		nil, []byte(name), origin, name)
}

type idbSaver struct {
	s   *Store
	ctx context.Context
}

// IDB keeps the databases of indexedDB in s until ctx ends.
func (s *Store) IDB(ctx context.Context) idb.Saver { return idbSaver{s, ctx} }

// eachRow runs a statement for its rows.
func eachRow(db *sqlite3.Conn, sql string, row func(*sqlite3.Stmt), args ...any) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		switch v := a.(type) {
		case string:
			err = st.BindText(i+1, v)
		case []byte:
			if v == nil {
				v = []byte{}
			}
			err = st.BindBlob(i+1, v)
		case int:
			err = st.BindInt64(i+1, int64(v))
		case int64:
			err = st.BindInt64(i+1, v)
		}
		if err != nil {
			return err
		}
	}
	for st.Step() {
		if row != nil {
			row(st)
		}
	}
	return st.Err()
}

// read is a transaction that only reads. It has nothing to read in a database
// that isn't there or doesn't have the tables yet.
func (b idbSaver) read(fn func(*sqlite3.Conn) error) error {
	err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		have := false
		if err := eachRow(db, `SELECT 1 FROM sqlite_schema WHERE name = 'web_indexeddb'`, func(*sqlite3.Stmt) { have = true }); err != nil || !have {
			return err
		}
		return fn(db)
	})
	if err == errNoDB {
		return nil
	}
	return err
}

func (b idbSaver) LoadIDB(origin, name string) (*idb.Saved, error) {
	var out *idb.Saved
	err := b.read(func(db *sqlite3.Conn) error {
		err := eachRow(db, `SELECT version, meta FROM web_indexeddb WHERE origin = ? AND name = ?`, func(st *sqlite3.Stmt) {
			out = &idb.Saved{Version: uint64(st.ColumnInt64(0)), Meta: st.ColumnText(1)}
		}, origin, []byte(name))
		if err != nil || out == nil {
			return err
		}
		return eachRow(db, `SELECT store, key, value, index_keys FROM web_indexeddb_records WHERE origin = ? AND name = ?`, func(st *sqlite3.Stmt) {
			out.Records = append(out.Records, idb.Record{Store: st.ColumnInt(0), Key: string(st.ColumnBlob(1, nil)), Value: string(st.ColumnBlob(2, nil)), IndexKeys: string(st.ColumnBlob(3, nil))})
		}, origin, []byte(name))
	})
	return out, err
}

func (b idbSaver) SaveIDB(origin, name string, c idb.Change) error {
	return b.s.tx(b.ctx, true, func(db *sqlite3.Conn) error {
		n := []byte(name)
		err := eachRow(db, `INSERT INTO web_indexeddb(origin, name, version, meta) VALUES(?, ?, ?, ?) ON CONFLICT(origin, name) DO UPDATE SET version = excluded.version, meta = excluded.meta`,
			nil, origin, n, int64(c.Version), c.Meta)
		if err == nil {
			err = siteChanged(db, origin)
		}
		if err == nil {
			err = carried(db, origin, name)
		}
		for _, s := range c.Dropped {
			if err == nil {
				err = eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ? AND store = ?`, nil, origin, n, s)
			}
		}
		for _, r := range c.Deleted {
			if err == nil {
				err = eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ? AND store = ? AND key = ?`, nil, origin, n, r.Store, []byte(r.Key))
			}
		}
		if err != nil || len(c.Put) == 0 {
			return err
		}
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO web_indexeddb_records(origin, name, store, key, value, index_keys) VALUES(?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, r := range c.Put {
			st.BindText(1, origin)
			st.BindBlob(2, n)
			st.BindInt(3, r.Store)
			st.BindBlob(4, []byte(r.Key))
			st.BindBlob(5, []byte(r.Value))
			st.BindBlob(6, []byte(r.IndexKeys))
			if err := st.Exec(); err != nil {
				return err
			}
		}
		return nil
	})
}

// OldIDB reads what an older godeep has kept.
func (b idbSaver) OldIDB(origin, name string) (map[string][]idb.Row, error) {
	var out map[string][]idb.Row
	err := b.s.tx(b.ctx, false, func(db *sqlite3.Conn) error {
		tables, over := 0, false
		if err := eachRow(db, `SELECT 1 FROM sqlite_schema WHERE name IN ('web_idb_records', 'web_indexeddb_carried')`, func(*sqlite3.Stmt) { tables++ }); err != nil || tables == 0 {
			return err
		}
		if tables == 2 {
			if err := eachRow(db, `SELECT 1 FROM web_indexeddb_carried WHERE origin = ? AND name = ?`, func(*sqlite3.Stmt) { over = true }, origin, []byte(name)); err != nil || over {
				return err
			}
		}
		return eachRow(db, `SELECT store_name, key, value FROM web_idb_records WHERE origin = ? AND db_name = ?`, func(st *sqlite3.Stmt) {
			if out == nil {
				out = map[string][]idb.Row{}
			}
			s := st.ColumnText(0)
			out[s] = append(out[s], idb.Row{Key: st.ColumnText(1), Value: st.ColumnText(2)})
		}, origin, name)
	})
	if err == errNoDB {
		err = nil
	}
	return out, err
}

func (b idbSaver) DeleteIDB(origin, name string) error {
	old, err := b.OldIDB(origin, name)
	if err != nil {
		return err
	}
	have := len(old) > 0
	if err := b.read(func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT 1 FROM web_indexeddb WHERE origin = ? AND name = ?`, func(*sqlite3.Stmt) { have = true }, origin, []byte(name))
	}); err != nil || !have {
		return err
	}
	return b.s.tx(b.ctx, true, func(db *sqlite3.Conn) error {
		if err := carried(db, origin, name); err != nil {
			return err
		}
		if err := eachRow(db, `DELETE FROM web_indexeddb_records WHERE origin = ? AND name = ?`, nil, origin, []byte(name)); err != nil {
			return err
		}
		return eachRow(db, `DELETE FROM web_indexeddb WHERE origin = ? AND name = ?`, nil, origin, []byte(name))
	})
}

func (b idbSaver) SizeIDB(origin string) (n int64, err error) {
	err = b.read(func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT total(length(key) + length(value)) FROM web_indexeddb_records WHERE origin = ?`, func(st *sqlite3.Stmt) { n = st.ColumnInt64(0) }, origin)
	})
	return n, err
}

func (b idbSaver) ListIDB(origin string) (map[string]uint64, error) {
	out := map[string]uint64{}
	err := b.read(func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT name, version FROM web_indexeddb WHERE origin = ?`, func(st *sqlite3.Stmt) {
			out[string(st.ColumnBlob(0, nil))] = uint64(st.ColumnInt64(1))
		}, origin)
	})
	return out, err
}
