package settings

import (
	"context"
	"math"
	"net/url"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webChangedSchema is the migration for when a site last changed what it keeps
// (localStorage, indexedDB, files, service workers and caches), to within a
// minute. A site that isn't in it has changed nothing since the table is there.
const webChangedSchema = `
CREATE TABLE IF NOT EXISTS web_site_changed (
	origin  TEXT PRIMARY KEY,
	changed INTEGER NOT NULL -- Unix seconds
) WITHOUT ROWID;
`

// siteChanged notes that origin changes what it keeps, in the same transaction.
func siteChanged(db *sqlite3.Conn, origin string) error {
	now := time.Now().Unix()
	return eachRow(db, `INSERT INTO web_site_changed(origin, changed) VALUES(?1, ?2)
		ON CONFLICT(origin) DO UPDATE SET changed = ?2 WHERE changed NOT BETWEEN ?2 - 30 AND ?2`, nil, origin, now)
}

// since is t for a column of Unix seconds. The zero time is before everything.
func since(t time.Time) int64 {
	if t.IsZero() {
		return math.MinInt64
	}
	return t.Unix()
}

// WebKept is what the browser keeps of a time, for the dialog that deletes it.
type WebKept struct {
	Visited   []string // hosts, the last visited first
	Origins   []string // that changed what they keep
	Cached    int64    // bytes
	Downloads int
	Sites     int // with an answer to a question
}

// WebKeptSince says, for each of the times, what the browser keeps from then to
// now. Of the hash table it counts the keys that begin with prefix.
func (s *Store) WebKeptSince(ctx context.Context, prefix string, times ...time.Time) ([]WebKept, error) {
	out := make([]WebKept, len(times))
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		for i, t := range times {
			k, from := &out[i], since(t)
			seen := map[string]bool{}
			err := eachRow(db, `SELECT url FROM web_history WHERE visit_count > 0 AND visited_at >= ? ORDER BY visited_at DESC`, func(st *sqlite3.Stmt) {
				if u, err := url.Parse(st.ColumnText(0)); err == nil && u.Hostname() != "" && !seen[u.Hostname()] {
					seen[u.Hostname()] = true
					k.Visited = append(k.Visited, u.Hostname())
				}
			}, from)
			if err != nil {
				return err
			}
			if k.Origins, err = origins(db, t); err != nil {
				return err
			}
			for sql, n := range map[string]*int{
				`SELECT count(*) FROM web_downloads WHERE started_at >= ?`:                 &k.Downloads,
				`SELECT count(DISTINCT site) FROM web_site_settings WHERE changed_at >= ?`: &k.Sites,
			} {
				if err := eachRow(db, sql, func(st *sqlite3.Stmt) { *n = st.ColumnInt(0) }, from); err != nil {
					return err
				}
			}
		}
		return eachRow(db, `SELECT used, size FROM hash WHERE substr(key, 1, length(?1)) = ?1`, func(st *sqlite3.Stmt) {
			for i, t := range times {
				if used := st.ColumnInt64(0); t.IsZero() || used >= t.UnixMilli()-touchEvery {
					out[i].Cached += st.ColumnInt64(1)
				}
			}
		}, prefix)
	})
	if err == errNoDB || noTable(err) {
		return out, nil
	}
	return out, err
}

func origins(db *sqlite3.Conn, t time.Time) (out []string, err error) {
	row := func(st *sqlite3.Stmt) { out = append(out, st.ColumnText(0)) }
	if !t.IsZero() {
		return out, eachRow(db, `SELECT origin FROM web_site_changed WHERE changed >= ? - 30 ORDER BY origin`, row, t.Unix())
	}
	err = eachRow(db, `SELECT origin FROM web_local_storage UNION SELECT origin FROM web_indexeddb UNION SELECT origin FROM web_idb_stores
		UNION SELECT origin FROM web_idb_records UNION SELECT origin FROM web_files UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_service_workers
		UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_caches UNION SELECT iif(top = '', origin, origin || '^' || top) FROM web_worker_sites ORDER BY 1`, row)
	return out, err
}

// WebOrigins lists the sites (by WebWorkerSite.Key) that changed what they keep since t; for the zero
// time all that keep something.
func (s *Store) WebOrigins(ctx context.Context, t time.Time) (out []string, err error) {
	err = s.tx(ctx, false, func(db *sqlite3.Conn) (err error) {
		out, err = origins(db, t)
		return err
	})
	if err == errNoDB || noTable(err) {
		return nil, nil
	}
	return out, err
}

// WebOriginsForget forgets which sites those were.
func (s *Store) WebOriginsForget(ctx context.Context, t time.Time) error {
	return s.forgetRows(ctx, func(db *sqlite3.Conn) error {
		if t.IsZero() {
			return exec(db, `DELETE FROM web_site_changed`)
		}
		return eachRow(db, `DELETE FROM web_site_changed WHERE changed >= ? - 30`, nil, t.Unix())
	})
}

// forgetRows is a transaction that deletes; where there is nothing it is done.
func (s *Store) forgetRows(ctx context.Context, fn func(*sqlite3.Conn) error) error {
	if err := s.tx(ctx, true, fn); err != nil && err != errNoDB {
		return err
	}
	return nil
}

// WebHistoryForget forgets the pages last visited since t, with the icons that
// no page left has. A page with a bookmark counts as not visited. Of a page
// visited before too only the last visit is known, so that it goes with that.
func (s *Store) WebHistoryForget(ctx context.Context, t time.Time) error {
	from := since(t)
	return s.forgetRows(ctx, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `UPDATE web_history SET visit_count = 0 WHERE visited_at >= ? AND url IN (SELECT url FROM web_bookmarks)`, nil, from); err != nil {
			return err
		}
		if err := eachRow(db, `DELETE FROM web_history WHERE visited_at >= ? AND url NOT IN (SELECT url FROM web_bookmarks)`, nil, from); err != nil {
			return err
		}
		if err := exec(db, `DELETE FROM web_icon_pages WHERE page NOT IN (SELECT url FROM web_history) AND page NOT IN (SELECT url FROM web_bookmarks)`); err != nil {
			return err
		}
		updated := ""
		if !t.IsZero() {
			updated = t.UTC().Format(time.RFC3339)
		}
		return exec(db, `DELETE FROM cache WHERE ns = ? AND updated >= ? AND key NOT IN (SELECT icon FROM web_icon_pages)`, IconCache, updated)
	})
}

// WebDownloadsForget takes the downloads since t off the list. The files stay.
func (s *Store) WebDownloadsForget(ctx context.Context, t time.Time) error {
	return s.forgetRows(ctx, func(db *sqlite3.Conn) error {
		if err := eachRow(db, `DELETE FROM web_downloads WHERE started_at >= ?`, nil, since(t)); err != nil {
			return err
		}
		return exec(db, `DELETE FROM web_download_sites WHERE id NOT IN (SELECT id FROM web_downloads)`)
	})
}

// WebSiteSettingsForget forgets what sites were told since t.
func (s *Store) WebSiteSettingsForget(ctx context.Context, t time.Time) error {
	return s.forgetRows(ctx, func(db *sqlite3.Conn) error {
		return eachRow(db, `DELETE FROM web_site_settings WHERE changed_at >= ?`, nil, since(t))
	})
}

// Forget deletes the entries used since t whose key begins with prefix.
func (c HashCache) Forget(ctx context.Context, prefix string, t time.Time) error {
	return c.s.forgetRows(ctx, func(db *sqlite3.Conn) error { return hashForgetIn(db, prefix, t) })
}

func hashForgetIn(db *sqlite3.Conn, prefix string, t time.Time) error {
	from := int64(math.MinInt64)
	if !t.IsZero() {
		from = t.UnixMilli() - touchEvery
	}
	const which = ` FROM hash WHERE used >= ?2 AND substr(key, 1, length(?1)) = ?1`
	var n, size int64
	if err := eachRow(db, `SELECT count(*), coalesce(sum(size), 0)`+which, func(st *sqlite3.Stmt) { n, size = st.ColumnInt64(0), st.ColumnInt64(1) }, prefix, from); err != nil {
		return err
	}
	if err := eachRow(db, `DELETE`+which, nil, prefix, from); err != nil {
		return err
	}
	_, err := addTotal(db, -n, -size)
	return err
}

type hashForget struct {
	prefix string
	since  time.Time
	done   chan error // has room
}

// Forget deletes the entries used since t whose key begins with prefix, also
// those not written yet. It waits for Write.
func (f *HashFile) Forget(ctx context.Context, prefix string, t time.Time) error {
	g := &hashForget{prefix, t, make(chan error, 1)}
	f.write(hashWrite{forget: g})
	select {
	case err := <-g.done:
		return err
	case <-f.done:
		return f.c.Forget(ctx, prefix, t)
	case <-ctx.Done():
		return ctx.Err()
	}
}
