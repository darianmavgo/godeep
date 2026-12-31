package settings

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// webSchema is appended as a migration in settings.go to store all browser
// state (cookies, localStorage, IndexedDB, bookmarks, downloads, autofill, and
// AES-256-GCM encrypted origin credentials) inside the single godeep.db.
const webSchema = `
CREATE TABLE IF NOT EXISTS web_cookies (
	domain      TEXT NOT NULL,
	path        TEXT NOT NULL,
	name        TEXT NOT NULL,
	value       TEXT NOT NULL,
	host_only   INTEGER NOT NULL,
	secure      INTEGER NOT NULL,
	http_only   INTEGER NOT NULL,
	same_site   INTEGER NOT NULL,
	expires_ms  INTEGER NOT NULL,
	created_ms  INTEGER NOT NULL,
	PRIMARY KEY (domain, path, name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_local_storage (
	origin TEXT NOT NULL,
	key    TEXT NOT NULL,
	value  TEXT NOT NULL,
	PRIMARY KEY (origin, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_autofill (
	name      TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 128),
	value     TEXT NOT NULL CHECK(length(value) > 0 AND length(value) <= 512),
	count     INTEGER NOT NULL DEFAULT 1,
	last_used INTEGER NOT NULL DEFAULT 0,
	source    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (name, value)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_web_autofill_name ON web_autofill(name, count DESC, last_used DESC);

CREATE TABLE IF NOT EXISTS web_bookmarks (
	url     TEXT PRIMARY KEY,
	title   TEXT NOT NULL,
	created INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_idb_stores (
	origin     TEXT NOT NULL,
	db_name    TEXT NOT NULL,
	store_name TEXT NOT NULL,
	key_path   TEXT NOT NULL DEFAULT '',
	version    INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (origin, db_name, store_name)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_idb_records (
	origin     TEXT NOT NULL,
	db_name    TEXT NOT NULL,
	store_name TEXT NOT NULL,
	key        TEXT NOT NULL,
	value      TEXT NOT NULL,
	PRIMARY KEY (origin, db_name, store_name, key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS web_downloads (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	url          TEXT NOT NULL,
	filename     TEXT NOT NULL,
	save_path    TEXT NOT NULL,
	bytes        INTEGER NOT NULL DEFAULT 0,
	mime         TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT 'completed',
	started_at   INTEGER NOT NULL,
	completed_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS web_secrets (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	origin       TEXT NOT NULL,
	username     TEXT NOT NULL,
	nonce        BLOB NOT NULL,
	ciphertext   BLOB NOT NULL,
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL,
	UNIQUE(origin, username)
);
CREATE INDEX IF NOT EXISTS idx_web_secrets_origin ON web_secrets(origin, updated_at DESC);
`

// webHistorySchema is appended as a migration in settings.go to store Gomium's
// persistent browsing history inside godeep.db.
const webHistorySchema = `
CREATE TABLE IF NOT EXISTS web_history (
	url         TEXT PRIMARY KEY,
	title       TEXT NOT NULL,
	visit_count INTEGER NOT NULL DEFAULT 1,
	visited_at  INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_web_history_visited ON web_history(visited_at DESC);
`

// webPartitionedSchema is appended as a migration in settings.go: cookies with
// the Partitioned attribute, which go back only in the partition they came
// from (pkg/web/cookies PartitionKey). They have a table of their own because
// an older godeep would send every cookie of web_cookies to any site's page.
const webPartitionedSchema = `
CREATE TABLE IF NOT EXISTS web_cookies_partitioned (
	partition_key TEXT NOT NULL,
	domain        TEXT NOT NULL,
	path          TEXT NOT NULL,
	name          TEXT NOT NULL,
	value         TEXT NOT NULL,
	host_only     INTEGER NOT NULL,
	secure        INTEGER NOT NULL,
	http_only     INTEGER NOT NULL,
	same_site     INTEGER NOT NULL,
	expires_ms    INTEGER NOT NULL,
	created_ms    INTEGER NOT NULL,
	PRIMARY KEY (partition_key, domain, path, name)
) WITHOUT ROWID;
`

// WebHistoryEntry is one visited URL recorded in web_history.
type WebHistoryEntry struct {
	URL        string
	Title      string
	VisitCount int
	VisitedAt  int64
}

// WebBookmark is a saved browser bookmark.
type WebBookmark struct {
	URL     string
	Title   string
	Created int64
}

// WebSecretMeta is non-sensitive credential metadata.
type WebSecretMeta struct {
	ID        int64  `json:"id"`
	Origin    string `json:"origin"`
	Username  string `json:"username"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// WebSecretCredential is a decrypted origin-scoped credential.
type WebSecretCredential struct {
	WebSecretMeta
	Password string `json:"-"`
}

// String has no password: it may end up in a log.
func (c WebSecretCredential) String() string { return "login at " + c.Origin }

// GoString is the same for %#v.
func (c WebSecretCredential) GoString() string { return c.String() }

// NormalizeWebOrigin canonicalizes a URL or host into "scheme://host".
func NormalizeWebOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("settings: empty origin")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("settings: invalid origin %q", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("settings: unsupported origin scheme %q", scheme)
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

// WebStorageGet returns a localStorage value for (origin, key).
func (s *Store) WebStorageGet(ctx context.Context, origin, key string) (string, bool, error) {
	items, err := s.webArea(ctx, origin)
	val, found := items[key]
	return val, found, err
}

// WebStorageSet stores a localStorage key/value for origin.
func (s *Store) WebStorageSet(ctx context.Context, origin, key, value string) error {
	return s.changeWebArea(ctx, origin, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			INSERT INTO web_local_storage(origin, key, value) VALUES(?, ?, ?)
			ON CONFLICT(origin, key) DO UPDATE SET value = excluded.value`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, key)
		st.BindText(3, value)
		if err := st.Exec(); err != nil {
			return err
		}
		return siteChanged(db, origin)
	}, func(items map[string]string) { items[key] = value })
}

// WebStorageList returns all localStorage key/value pairs for origin.
func (s *Store) WebStorageList(ctx context.Context, origin string) (map[string]string, error) {
	items, err := s.webArea(ctx, origin)
	return maps.Clone(items), err
}

// WebStorageDelete removes a localStorage key for origin.
func (s *Store) WebStorageDelete(ctx context.Context, origin, key string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_local_storage WHERE origin = ? AND key = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, key)
		return st.Exec()
	})
}

// WebStorageClear removes all localStorage keys for origin.
func (s *Store) WebStorageClear(ctx context.Context, origin string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_local_storage WHERE origin = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		return st.Exec()
	})
}

func (s *Store) WebIDBGet(ctx context.Context, origin, dbName, storeName, key string) (string, bool, error) {
	var val string
	var found bool
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT value FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ? AND key = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		st.BindText(4, key)
		if st.Step() {
			found = true
			val = st.ColumnText(0)
		}
		return st.Err()
	})
	return val, found, err
}

// WebBookmarks returns all saved bookmarks, newest first.
func (s *Store) WebBookmarks(ctx context.Context) ([]WebBookmark, error) {
	var out []WebBookmark
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT url, title, created FROM web_bookmarks ORDER BY created DESC, url ASC`)
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			out = append(out, WebBookmark{
				URL:     st.ColumnText(0),
				Title:   st.ColumnText(1),
				Created: st.ColumnInt64(2),
			})
		}
		return st.Err()
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, nil
	}
	return out, err
}

// WebBookmarkPut saves or updates a bookmark.
func (s *Store) WebBookmarkPut(ctx context.Context, rawURL, title string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("settings: empty bookmark url")
	}
	if strings.TrimSpace(title) == "" {
		title = rawURL
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT INTO web_bookmarks(url, title, created) VALUES(?, ?, ?) ON CONFLICT(url) DO UPDATE SET title = excluded.title`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, rawURL)
		st.BindText(2, title)
		st.BindInt64(3, time.Now().Unix())
		return st.Exec()
	})
}

// WebBookmarkDelete removes a saved bookmark.
func (s *Store) WebBookmarkDelete(ctx context.Context, rawURL string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_bookmarks WHERE url = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, strings.TrimSpace(rawURL))
		return st.Exec()
	})
}

// WebBookmarkHas reports whether rawURL is currently bookmarked.
func (s *Store) WebBookmarkHas(ctx context.Context, rawURL string) (bool, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false, nil
	}
	var found bool
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT 1 FROM web_bookmarks WHERE url = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, rawURL)
		if st.Step() {
			found = true
		}
		return st.Err()
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return false, nil
	}
	return found, err
}

// WebHistoryTitle changes the title of a page in web_history.
func (s *Store) WebHistoryTitle(ctx context.Context, rawURL, title string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`UPDATE web_history SET title = ? WHERE url = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, title)
		st.BindText(2, rawURL)
		return st.Exec()
	})
}

// WebHistoryPut records a visit to rawURL in web_history, incrementing
// visit_count and refreshing title and visited_at on repeat visits.
func (s *Store) WebHistoryPut(ctx context.Context, rawURL, title string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("settings: empty history url")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = rawURL
	}
	now := time.Now().Unix()
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			INSERT INTO web_history(url, title, visit_count, visited_at)
			VALUES(?, ?, 1, ?)
			ON CONFLICT(url) DO UPDATE SET
				title = CASE WHEN excluded.title <> '' THEN excluded.title ELSE web_history.title END,
				visit_count = web_history.visit_count + 1,
				visited_at = excluded.visited_at`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, rawURL)
		st.BindText(2, title)
		st.BindInt64(3, now)
		return st.Exec()
	})
}

// WebHistoryImport merges imported history entries in a single transaction,
// preserving existing titles and keeping the highest visit_count and latest
// visited_at timestamp so re-importing is idempotent.
func (s *Store) WebHistoryImport(ctx context.Context, entries []WebHistoryEntry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	added := 0
	err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			INSERT INTO web_history(url, title, visit_count, visited_at)
			VALUES(?, ?, ?, ?)
			ON CONFLICT(url) DO UPDATE SET
				title = CASE WHEN web_history.title = '' OR web_history.title = web_history.url THEN excluded.title ELSE web_history.title END,
				visit_count = max(web_history.visit_count, excluded.visit_count),
				visited_at = max(web_history.visited_at, excluded.visited_at)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, e := range entries {
			u := strings.TrimSpace(e.URL)
			if u == "" {
				continue
			}
			title := strings.TrimSpace(e.Title)
			if title == "" {
				title = u
			}
			visits := max(1, e.VisitCount)
			visitedAt := e.VisitedAt
			if visitedAt <= 0 {
				visitedAt = time.Now().Unix()
			}
			st.Reset()
			st.BindText(1, u)
			st.BindText(2, title)
			st.BindInt(3, visits)
			st.BindInt64(4, visitedAt)
			if err := st.Exec(); err != nil {
				return err
			}
			added++
		}
		return nil
	})
	return added, err
}

// WebHistoryList returns the most recently visited URLs, up to limit (default 500).
func (s *Store) WebHistoryList(ctx context.Context, limit int) ([]WebHistoryEntry, error) {
	if limit <= 0 {
		limit = 500
	}
	var out []WebHistoryEntry
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT url, title, visit_count, visited_at FROM web_history WHERE visit_count > 0 ORDER BY visited_at DESC, url ASC LIMIT ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt(1, limit)
		for st.Step() {
			out = append(out, WebHistoryEntry{
				URL:        st.ColumnText(0),
				Title:      st.ColumnText(1),
				VisitCount: st.ColumnInt(2),
				VisitedAt:  st.ColumnInt64(3),
			})
		}
		return st.Err()
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, nil
	}
	return out, err
}

// iconPagesSchema is appended as a migration in settings.go: the pages that
// have an icon of the cache "gomium.icons", as Chromium's icon_mapping.
const iconPagesSchema = `
CREATE TABLE IF NOT EXISTS web_icon_pages (
	page TEXT NOT NULL,
	icon TEXT NOT NULL,
	PRIMARY KEY (page, icon)
) WITHOUT ROWID;
`

// IconCache is the namespace of the cache table with the icons of sites.
const IconCache = "gomium.icons"

// WebIconPage notes that page has the icon at the address icon.
func (s *Store) WebIconPage(ctx context.Context, page, icon string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `INSERT OR IGNORE INTO web_icon_pages(page, icon) VALUES(?, ?)`, page, icon)
	})
}

// WebIcons are the addresses of the icons that page has, if any.
func (s *Store) WebIcons(ctx context.Context, page string) ([]string, error) {
	return s.webIcons(ctx, `SELECT icon FROM web_icon_pages WHERE page = ? ORDER BY icon`, page)
}

// WebIconsOfHost are those that any page of host has (with its port, if any).
func (s *Store) WebIconsOfHost(ctx context.Context, host string) ([]string, error) {
	return s.webIcons(ctx, `SELECT DISTINCT icon FROM web_icon_pages
		WHERE substr(page, 1, length(?1) + 8) = 'http://' || ?1 || '/' OR substr(page, 1, length(?1) + 9) = 'https://' || ?1 || '/' ORDER BY icon`, host)
}

func (s *Store) webIcons(ctx context.Context, query, of string) (icons []string, err error) {
	if s == nil {
		return nil, nil
	}
	err = s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(query)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.BindText(1, of); err != nil {
			return err
		}
		for st.Step() {
			icons = append(icons, st.ColumnText(0))
		}
		return st.Err()
	})
	return icons, err
}

// WebHistoryExpire forgets the pages last visited before the time given, and
// the icons that no page left has (Chromium's ExpireHistoryBackend). A page with
// a bookmark keeps its row and its icon, but counts as not visited. It returns
// how many pages it forgot.
func (s *Store) WebHistoryExpire(ctx context.Context, before time.Time) (forgot int, err error) {
	if before.Unix() <= 0 { // a clock that isn't set
		return 0, nil
	}
	err = s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := exec(db, `UPDATE web_history SET visit_count = 0
			WHERE visited_at < CAST(? AS INTEGER) AND visit_count > 0 AND url IN (SELECT url FROM web_bookmarks)`, strconv.FormatInt(before.Unix(), 10)); err != nil {
			return err
		}
		if err := exec(db, `DELETE FROM web_history
			WHERE visited_at < CAST(? AS INTEGER) AND url NOT IN (SELECT url FROM web_bookmarks)`, strconv.FormatInt(before.Unix(), 10)); err != nil {
			return err
		}
		forgot = int(db.Changes())
		if err := exec(db, `DELETE FROM web_icon_pages
			WHERE page NOT IN (SELECT url FROM web_history) AND page NOT IN (SELECT url FROM web_bookmarks)`); err != nil {
			return err
		}
		return exec(db, `DELETE FROM cache
			WHERE ns = ? AND updated < ? AND key NOT IN (SELECT icon FROM web_icon_pages)`, IconCache, before.UTC().Format(time.RFC3339))
	})
	if errors.Is(err, errNoDB) {
		return 0, nil
	}
	return forgot, err
}

// WebHistoryDelete removes urls from web_history, and which icons they have if
// they have no bookmark.
func (s *Store) WebHistoryDelete(ctx context.Context, urls ...string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, u := range urls {
			u = strings.TrimSpace(u)
			if err := exec(db, `DELETE FROM web_history WHERE url = ?`, u); err != nil {
				return err
			}
			if err := exec(db, `DELETE FROM web_icon_pages WHERE page = ?1 AND page NOT IN (SELECT url FROM web_bookmarks)`, u); err != nil {
				return err
			}
		}
		return nil
	})
}

// WebHistoryClear removes all rows from web_history.
func (s *Store) WebHistoryClear(ctx context.Context) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_history`)
		if err != nil {
			return err
		}
		defer st.Close()
		return st.Exec()
	})
}
