package settings

import (
	"context"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// webWorkersSchema is the migration for the service workers and caches of
// sites. top is the site of the page in the address bar when that is another
// one than origin's (a frame's storage is kept apart by it), else "". A cache
// without a name has been deleted while a page had it open.
const webWorkersSchema = `
CREATE TABLE IF NOT EXISTS web_service_workers (
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	scope  TEXT NOT NULL,
	data   TEXT NOT NULL,
	PRIMARY KEY (top, origin, scope)
);
CREATE TABLE IF NOT EXISTS web_caches (
	id     INTEGER PRIMARY KEY,
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	name   TEXT
);
CREATE INDEX IF NOT EXISTS web_caches_site ON web_caches(origin, top);
CREATE TABLE IF NOT EXISTS web_cache_entries (
	id    INTEGER PRIMARY KEY,
	cache INTEGER NOT NULL,
	url   TEXT NOT NULL,
	meta  TEXT NOT NULL,
	size  INTEGER NOT NULL,
	body  BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS web_cache_entries_cache ON web_cache_entries(cache, size);
CREATE TABLE IF NOT EXISTS web_worker_sites (
	top    TEXT NOT NULL,
	origin TEXT NOT NULL,
	used   INTEGER NOT NULL,
	PRIMARY KEY (top, origin)
);
DROP VIEW IF EXISTS web_caches_list;
CREATE VIEW web_caches_list AS
	SELECT c.origin, c.top, c.name, count(e.id) AS entries, coalesce(sum(e.size), 0) AS size
	FROM web_caches c LEFT JOIN web_cache_entries e ON e.cache = c.id
	WHERE c.name IS NOT NULL GROUP BY c.id;
`

// WebWorkerSite is whose service workers and caches they are.
type WebWorkerSite struct{ Top, Origin string }

// Key is how the other tables name it: the origin, with the site around it
// after a "^", which neither can have.
func (s WebWorkerSite) Key() string {
	if s.Top == "" {
		return s.Origin
	}
	return s.Origin + "^" + s.Top
}

// WebWorkerSiteOf is the site with that key.
func WebWorkerSiteOf(key string) WebWorkerSite {
	origin, top, _ := strings.Cut(key, "^")
	return WebWorkerSite{Origin: origin, Top: top}
}

// WebWorkerUse is how much a site has in its caches, and when it was last used.
type WebWorkerUse struct {
	WebWorkerSite
	Bytes, Used int64 // Used: milliseconds since 1970
}

// WebServiceWorker is a registration; Data is for the browser to read.
type WebServiceWorker struct{ Scope, Data string }

// WebCache is a cache of a site, by the name its scripts gave it.
type WebCache struct {
	ID      int64
	Name    string
	Entries []WebCacheEntry // in the order they were put
}

// WebCacheEntry is a request and its answer. Its body is read by itself.
type WebCacheEntry struct {
	ID        int64
	URL, Meta string
	Size      int64
}

// webWorkers reads, if there are tables to read.
func (s *Store) webWorkers(ctx context.Context, fn func(*sqlite3.Conn) error) error {
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		have := false
		if err := eachRow(db, `SELECT 1 FROM sqlite_schema WHERE name = 'web_worker_sites'`, func(*sqlite3.Stmt) { have = true }); err != nil || !have {
			return err
		}
		return fn(db)
	})
	if err == errNoDB {
		return nil
	}
	return err
}

// WebWorkerSites gives all sites that have any, the least recently used first,
// and the highest number a cache or an entry has.
func (s *Store) WebWorkerSites(ctx context.Context) (all []WebWorkerUse, last int64, err error) {
	err = s.webWorkers(ctx, func(db *sqlite3.Conn) error {
		err := eachRow(db, `SELECT max(coalesce((SELECT max(id) FROM web_caches), 0), coalesce((SELECT max(id) FROM web_cache_entries), 0))`, func(st *sqlite3.Stmt) { last = st.ColumnInt64(0) })
		if err != nil {
			return err
		}
		return eachRow(db, `SELECT u.top, u.origin, u.used,
				coalesce((SELECT sum(e.size) FROM web_caches c JOIN web_cache_entries e ON e.cache = c.id WHERE c.origin = u.origin AND c.top = u.top), 0)
			FROM web_worker_sites u ORDER BY u.used`, func(st *sqlite3.Stmt) {
			all = append(all, WebWorkerUse{WebWorkerSite{st.ColumnText(0), st.ColumnText(1)}, st.ColumnInt64(3), st.ColumnInt64(2)})
		})
	})
	return all, last, err
}

// WebWorkers gives the service workers and caches of a site.
func (s *Store) WebWorkers(ctx context.Context, of WebWorkerSite) (workers []WebServiceWorker, caches []WebCache, err error) {
	err = s.webWorkers(ctx, func(db *sqlite3.Conn) error {
		err := eachRow(db, `SELECT scope, data FROM web_service_workers WHERE origin = ? AND top = ? ORDER BY rowid`, func(st *sqlite3.Stmt) {
			workers = append(workers, WebServiceWorker{st.ColumnText(0), st.ColumnText(1)})
		}, of.Origin, of.Top)
		if err != nil {
			return err
		}
		at := map[int64]int{}
		err = eachRow(db, `SELECT id, name FROM web_caches WHERE origin = ? AND top = ? AND name IS NOT NULL ORDER BY id`, func(st *sqlite3.Stmt) {
			at[st.ColumnInt64(0)] = len(caches)
			caches = append(caches, WebCache{ID: st.ColumnInt64(0), Name: st.ColumnText(1)})
		}, of.Origin, of.Top)
		if err != nil || len(caches) == 0 {
			return err
		}
		return eachRow(db, `SELECT e.id, e.cache, e.url, e.meta, e.size FROM web_caches c JOIN web_cache_entries e ON e.cache = c.id
			WHERE c.origin = ? AND c.top = ? AND c.name IS NOT NULL ORDER BY e.id`, func(st *sqlite3.Stmt) {
			c := &caches[at[st.ColumnInt64(1)]]
			c.Entries = append(c.Entries, WebCacheEntry{st.ColumnInt64(0), st.ColumnText(2), st.ColumnText(3), st.ColumnInt64(4)})
		}, of.Origin, of.Top)
	})
	return workers, caches, err
}

// WebCacheBody reads the body of an entry.
func (s *Store) WebCacheBody(ctx context.Context, id int64) (body []byte, err error) {
	err = s.webWorkers(ctx, func(db *sqlite3.Conn) error {
		return eachRow(db, `SELECT body FROM web_cache_entries WHERE id = ?`, func(st *sqlite3.Stmt) { body = st.ColumnBlob(0, nil) }, id)
	})
	return body, err
}

// WebWorkerTx is a transaction of SaveWebWorkers. After an error the rest
// does nothing.
type WebWorkerTx struct {
	db  *sqlite3.Conn
	err error
}

// SaveWebWorkers makes the changes of fn, all or none.
func (s *Store) SaveWebWorkers(ctx context.Context, fn func(*WebWorkerTx)) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		t := &WebWorkerTx{db: db}
		fn(t)
		return t.err
	})
}

func (t *WebWorkerTx) do(sql string, args ...any) {
	if t.err == nil {
		t.err = eachRow(t.db, sql, nil, args...)
	}
}

// Used notes that a site has been used.
func (t *WebWorkerTx) Used(of WebWorkerSite, ms int64) {
	t.do(`INSERT INTO web_worker_sites(top, origin, used) VALUES(?, ?, ?) ON CONFLICT(top, origin) DO UPDATE SET used = excluded.used`, of.Top, of.Origin, ms)
}

// PutWorker keeps a registration, and with no data deletes it.
func (t *WebWorkerTx) PutWorker(of WebWorkerSite, scope, data string) {
	if data == "" {
		t.do(`DELETE FROM web_service_workers WHERE top = ? AND origin = ? AND scope = ?`, of.Top, of.Origin, scope)
		return
	}
	t.do(`INSERT INTO web_service_workers(top, origin, scope, data) VALUES(?, ?, ?, ?) ON CONFLICT(top, origin, scope) DO UPDATE SET data = excluded.data`, of.Top, of.Origin, scope, data)
	t.changed(of.Key())
}

func (t *WebWorkerTx) changed(key string) {
	if t.err == nil {
		t.err = siteChanged(t.db, key)
	}
}

// PutCache makes a cache.
func (t *WebWorkerTx) PutCache(of WebWorkerSite, id int64, name string) {
	t.do(`INSERT INTO web_caches(id, top, origin, name) VALUES(?, ?, ?, ?)`, id, of.Top, of.Origin, name)
	t.changed(of.Key())
}

// HideCache takes the name of a cache that a page still has open.
func (t *WebWorkerTx) HideCache(id int64) {
	t.do(`UPDATE web_caches SET name = NULL WHERE id = ?`, id)
}

// DeleteCache deletes a cache with all in it.
func (t *WebWorkerTx) DeleteCache(id int64) {
	t.do(`DELETE FROM web_cache_entries WHERE cache = ?`, id)
	t.do(`DELETE FROM web_caches WHERE id = ?`, id)
}

// PutEntry keeps an entry of a cache.
func (t *WebWorkerTx) PutEntry(cache int64, e WebCacheEntry, body []byte) {
	if body == nil {
		body = []byte{}
	}
	t.do(`INSERT INTO web_cache_entries(id, cache, url, meta, size, body) VALUES(?, ?, ?, ?, ?, ?)`, e.ID, cache, e.URL, e.Meta, e.Size, body)
	if t.err == nil {
		var of string
		t.err = eachRow(t.db, `SELECT iif(top = '', origin, origin || '^' || top) FROM web_caches WHERE id = ?`, func(st *sqlite3.Stmt) { of = st.ColumnText(0) }, cache)
		if of != "" {
			t.changed(of)
		}
	}
}

// DeleteEntry deletes an entry.
func (t *WebWorkerTx) DeleteEntry(id int64) { t.do(`DELETE FROM web_cache_entries WHERE id = ?`, id) }

// DropHidden deletes the caches of a site that no page can have open any more.
func (t *WebWorkerTx) DropHidden(of WebWorkerSite) {
	t.do(`DELETE FROM web_cache_entries WHERE cache IN (SELECT id FROM web_caches WHERE origin = ? AND top = ? AND name IS NULL)`, of.Origin, of.Top)
	t.do(`DELETE FROM web_caches WHERE origin = ? AND top = ? AND name IS NULL`, of.Origin, of.Top)
}

// Forget deletes all that a site has.
func (t *WebWorkerTx) Forget(of WebWorkerSite) {
	t.do(`DELETE FROM web_cache_entries WHERE cache IN (SELECT id FROM web_caches WHERE origin = ? AND top = ?)`, of.Origin, of.Top)
	t.do(`DELETE FROM web_caches WHERE origin = ? AND top = ?`, of.Origin, of.Top)
	t.do(`DELETE FROM web_service_workers WHERE origin = ? AND top = ?`, of.Origin, of.Top)
	t.do(`DELETE FROM web_worker_sites WHERE origin = ? AND top = ?`, of.Origin, of.Top)
}
