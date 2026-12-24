package settings

import (
	"context"
	"errors"

	"github.com/ncruces/go-sqlite3"
)

// webJarSchema is the browser's cookies with all that Chromium keeps of them
// (net/extras/sqlite/sqlite_persistent_cookie_store.cc), times in
// milliseconds since 1970. host_key starts with a dot for a cookie that the
// hosts below get too, which is another one than that of the host alone.
//
// Builds before 2026-12-24 know web_cookies and web_cookies_partitioned only.
// Those are still written, so that such a build has the cookies too, and
// what it changes there is taken over (WebCookiesAdopt).
const webJarSchema = `
CREATE TABLE IF NOT EXISTS web_cookie_jar (
	host_key                TEXT NOT NULL,
	top_frame_site_key      TEXT NOT NULL,
	has_cross_site_ancestor INTEGER NOT NULL,
	name                    TEXT NOT NULL,
	path                    TEXT NOT NULL,
	source_scheme           INTEGER NOT NULL, -- 0 not known, 1 http, 2 https
	source_port             INTEGER NOT NULL, -- -1 not known
	value                   TEXT NOT NULL,
	created_ms              INTEGER NOT NULL,
	expires_ms              INTEGER NOT NULL, -- 0: with the session
	last_access_ms          INTEGER NOT NULL,
	last_update_ms          INTEGER NOT NULL,
	is_secure               INTEGER NOT NULL,
	is_httponly             INTEGER NOT NULL,
	samesite                INTEGER NOT NULL, -- as net/http: 1 not said, 2 Lax, 3 Strict, 4 None
	priority                INTEGER NOT NULL, -- 0 low, 1 medium, 2 high
	source_type             INTEGER NOT NULL, -- 0 not known, 1 a server, 2 a script, 3 else
	PRIMARY KEY (host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port)
) WITHOUT ROWID;
`

// CookiePriority is what a site says of a cookie's worth, with Priority=.
type CookiePriority int

const (
	CookieMedium CookiePriority = iota // if it says nothing
	CookieLow
	CookieHigh
)

// column is what Chromium writes for p.
func (p CookiePriority) column() int {
	return [...]int{CookieLow: 0, CookieMedium: 1, CookieHigh: 2}[p]
}

func priorityOf(column int) CookiePriority {
	switch column {
	case 0:
		return CookieLow
	case 2:
		return CookieHigh
	}
	return CookieMedium
}

// WebCookie is one persisted cookie.
type WebCookie struct {
	Domain    string // without a dot before it
	Path      string
	Name      string
	Value     string
	HostOnly  bool
	Secure    bool
	HttpOnly  bool
	SameSite  int
	ExpiresMS int64
	CreatedMS int64

	PartitionKey string // of a Partitioned cookie: pkg/web/cookies PartitionKey

	Priority     CookiePriority
	LastAccessMS int64 // 0: when it was made
	LastUpdateMS int64 // 0: when it was made
	SourceScheme int   // as in web_cookie_jar
	SourcePort   int   // 0: not known
	SourceType   int
}

// crossSiteSuffix ends the PartitionKey of a cookie with another site between
// it and the page in the address bar (pkg/web/cookies/partition.go).
const crossSiteSuffix = " cross-site"

// These two are the cookies of the older tables, as web_cookie_jar has them.
const (
	olderCookies = `(SELECT CASE WHEN host_only THEN '' ELSE '.' END || domain AS host_key, '' AS top, 0 AS crossed, * , '' AS partition_key FROM web_cookies
		UNION ALL
		SELECT CASE WHEN host_only THEN '' ELSE '.' END || domain, replace(partition_key, '` + crossSiteSuffix + `', ''), partition_key LIKE '%` + crossSiteSuffix + `',
			domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms, partition_key FROM web_cookies_partitioned)`
	sameCookie = `ltrim(jar.host_key, '.') = older.domain AND jar.top_frame_site_key = older.top AND jar.has_cross_site_ancestor = older.crossed AND jar.name = older.name AND jar.path = older.path`
)

func bindAll(st *sqlite3.Stmt, args ...any) {
	for i, a := range args {
		switch a := a.(type) {
		case string:
			st.BindText(i+1, a)
		case int:
			st.BindInt(i+1, a)
		case int64:
			st.BindInt64(i+1, a)
		case bool:
			n := 0
			if a {
				n = 1
			}
			st.BindInt(i+1, n)
		}
	}
}

func execWith(db *sqlite3.Conn, q string, args ...any) error {
	st, _, err := db.Prepare(q)
	if err != nil {
		return err
	}
	bindAll(st, args...)
	return errors.Join(st.Exec(), st.Close())
}

// WebCookiesAdopt takes over what a build from before web_cookie_jar, or a
// tool, has changed in the older tables. All cookies of the jar are there
// too, so what is missing there was deleted, and what differs was set anew.
func (s *Store) WebCookiesAdopt(ctx context.Context, nowMS int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := execWith(db, `DELETE FROM web_cookie_jar AS jar WHERE NOT EXISTS (SELECT 1 FROM `+olderCookies+` AS older WHERE `+sameCookie+`)`); err != nil {
			return err
		}
		if err := execWith(db, `
			UPDATE web_cookie_jar AS jar SET value = older.value, created_ms = older.created_ms, expires_ms = older.expires_ms, last_access_ms = ?1,
				last_update_ms = older.created_ms, is_secure = older.secure, is_httponly = older.http_only, samesite = older.same_site
			FROM `+olderCookies+` AS older WHERE `+sameCookie+` AND jar.host_key = older.host_key AND
				(jar.value, jar.expires_ms, jar.is_secure, jar.is_httponly, jar.samesite) IS NOT (older.value, older.expires_ms, older.secure, older.http_only, older.same_site)`, nowMS); err != nil {
			return err
		}
		return execWith(db, `
			INSERT INTO web_cookie_jar(host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port, value,
				created_ms, expires_ms, last_access_ms, last_update_ms, is_secure, is_httponly, samesite, priority, source_type)
			SELECT host_key, top, crossed, name, path, 0, -1, value, created_ms, expires_ms, ?1, created_ms, secure, http_only, same_site, 1, 0
			FROM `+olderCookies+` AS older WHERE NOT EXISTS (SELECT 1 FROM web_cookie_jar AS jar WHERE `+sameCookie+` AND jar.host_key = older.host_key)`, nowMS)
	})
}

// WebCookiesLoad returns all non-expired persistent cookies, partitioned ones too.
func (s *Store) WebCookiesLoad(ctx context.Context, nowMS int64) ([]WebCookie, error) {
	if err := s.WebCookiesAdopt(ctx, nowMS); err != nil {
		return nil, err
	}
	var out []WebCookie
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			SELECT ltrim(host_key, '.'), path, name, value, substr(host_key, 1, 1) <> '.', is_secure, is_httponly, samesite, expires_ms, created_ms,
				top_frame_site_key || CASE WHEN has_cross_site_ancestor THEN '` + crossSiteSuffix + `' ELSE '' END,
				priority, last_access_ms, last_update_ms, source_scheme, max(source_port, 0), source_type
			FROM web_cookie_jar WHERE expires_ms = 0 OR expires_ms > ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt64(1, nowMS)
		for st.Step() {
			out = append(out, WebCookie{
				Domain:    st.ColumnText(0),
				Path:      st.ColumnText(1),
				Name:      st.ColumnText(2),
				Value:     st.ColumnText(3),
				HostOnly:  st.ColumnInt(4) != 0,
				Secure:    st.ColumnInt(5) != 0,
				HttpOnly:  st.ColumnInt(6) != 0,
				SameSite:  st.ColumnInt(7),
				ExpiresMS: st.ColumnInt64(8),
				CreatedMS: st.ColumnInt64(9),

				PartitionKey: st.ColumnText(10),

				Priority:     priorityOf(st.ColumnInt(11)),
				LastAccessMS: st.ColumnInt64(12),
				LastUpdateMS: st.ColumnInt64(13),
				SourceScheme: st.ColumnInt(14),
				SourcePort:   st.ColumnInt(15),
				SourceType:   st.ColumnInt(16),
			})
		}
		return st.Err()
	})
	return out, err
}

// place is where c is in web_cookie_jar, but for its source.
func (c *WebCookie) place() (host, top string, crossed bool) {
	host, top = c.Domain, c.PartitionKey
	if !c.HostOnly {
		host = "." + host
	}
	if n := len(top) - len(crossSiteSuffix); n >= 0 && top[n:] == crossSiteSuffix {
		return host, top[:n], true
	}
	return host, top, false
}

// WebCookiePut stores c in place of the one there was.
func (s *Store) WebCookiePut(ctx context.Context, c WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := deleteFromJar(db, &c); err != nil {
			return err
		}
		host, top, crossed := c.place()
		access, update, port := c.LastAccessMS, c.LastUpdateMS, c.SourcePort
		if access == 0 {
			access = c.CreatedMS
		}
		if update == 0 {
			update = c.CreatedMS
		}
		if port == 0 {
			port = -1
		}
		return errors.Join(execWith(db, `
			INSERT INTO web_cookie_jar(host_key, top_frame_site_key, has_cross_site_ancestor, name, path, source_scheme, source_port, value,
				created_ms, expires_ms, last_access_ms, last_update_ms, is_secure, is_httponly, samesite, priority, source_type)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			host, top, crossed, c.Name, c.Path, c.SourceScheme, port, c.Value, c.CreatedMS, c.ExpiresMS, access, update,
			c.Secure, c.HttpOnly, c.SameSite, c.Priority.column(), c.SourceType), putOlder(db, &c))
	})
}

// putOlder writes c into the table of the builds before web_cookie_jar.
func putOlder(db *sqlite3.Conn, c *WebCookie) error {
	table, column, value := "web_cookies", "", ""
	args := []any{c.Domain, c.Path, c.Name, c.Value, c.HostOnly, c.Secure, c.HttpOnly, c.SameSite, c.ExpiresMS, c.CreatedMS}
	if c.PartitionKey != "" {
		table, column, value = "web_cookies_partitioned", ", partition_key", ", ?"
		args = append(args, c.PartitionKey)
	}
	return execWith(db, `INSERT OR REPLACE INTO `+table+`(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms`+column+`)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?`+value+`)`, args...)
}

func deleteFromJar(db *sqlite3.Conn, c *WebCookie) error {
	host, top, crossed := c.place()
	return execWith(db, `DELETE FROM web_cookie_jar WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`,
		host, top, crossed, c.Name, c.Path)
}

// WebCookieDelete removes the cookie with the domain, path, name, HostOnly and
// PartitionKey of c.
func (s *Store) WebCookieDelete(ctx context.Context, c WebCookie) error {
	return s.WebCookiesDelete(ctx, []WebCookie{c})
}

// WebCookiesDelete removes many, or with an error none.
func (s *Store) WebCookiesDelete(ctx context.Context, all []WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, c := range all {
			if err := deleteCookie(db, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func deleteCookie(db *sqlite3.Conn, c WebCookie) error {
	if err := deleteFromJar(db, &c); err != nil {
		return err
	}
	// The older tables have one row for the cookie of the host alone and
	// that of the hosts below it: the other one, if it is there, stays.
	q, args := `DELETE FROM web_cookies WHERE domain = ? AND path = ? AND name = ?`, []any{c.Domain, c.Path, c.Name}
	if c.PartitionKey != "" {
		q, args = `DELETE FROM web_cookies_partitioned WHERE domain = ? AND path = ? AND name = ? AND partition_key = ?`, append(args, c.PartitionKey)
	}
	if err := execWith(db, q, args...); err != nil {
		return err
	}
	other := c
	other.HostOnly = !c.HostOnly
	host, top, crossed := other.place()
	st, _, err := db.Prepare(`SELECT value, is_secure, is_httponly, samesite, expires_ms, created_ms FROM web_cookie_jar
		WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	bindAll(st, host, top, crossed, c.Name, c.Path)
	if !st.Step() {
		return st.Err()
	}
	other.Value, other.Secure, other.HttpOnly, other.SameSite = st.ColumnText(0), st.ColumnInt(1) != 0, st.ColumnInt(2) != 0, st.ColumnInt(3)
	other.ExpiresMS, other.CreatedMS = st.ColumnInt64(4), st.ColumnInt64(5)
	return putOlder(db, &other)
}

// WebCookiesUsed notes when these cookies were last used (LastAccessMS).
func (s *Store) WebCookiesUsed(ctx context.Context, used []WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for i := range used {
			host, top, crossed := used[i].place()
			if err := execWith(db, `UPDATE web_cookie_jar SET last_access_ms = ? WHERE host_key = ? AND top_frame_site_key = ? AND has_cross_site_ancestor = ? AND name = ? AND path = ?`,
				used[i].LastAccessMS, host, top, crossed, used[i].Name, used[i].Path); err != nil {
				return err
			}
		}
		return nil
	})
}

// WebCookiePrune removes expired cookies.
func (s *Store) WebCookiePrune(ctx context.Context, nowMS int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, table := range []string{"web_cookies", "web_cookies_partitioned", "web_cookie_jar"} {
			if err := execWith(db, `DELETE FROM `+table+` WHERE expires_ms > 0 AND expires_ms <= ?`, nowMS); err != nil {
				return err
			}
		}
		return nil
	})
}
