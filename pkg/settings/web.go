package settings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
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

// webHistorySchema is appended as a migration in settings.go to store GoFar's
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

// WebDownload records a downloaded file.
type WebDownload struct {
	ID          int64
	URL         string
	Filename    string
	SavePath    string
	Bytes       int64
	Mime        string
	Status      string
	StartedAt   int64
	CompletedAt int64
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

var (
	webMasterMu   sync.Mutex
	webMasterKeys = map[*Store][]byte{}
)

// SetWebSecretsMasterKey overrides the 32-byte AES-256 master key for this Store.
func (s *Store) SetWebSecretsMasterKey(key []byte) error {
	if len(key) != 32 {
		return errors.New("settings: web master key must be 32 bytes")
	}
	cp := make([]byte, 32)
	copy(cp, key)
	webMasterMu.Lock()
	webMasterKeys[s] = cp
	webMasterMu.Unlock()
	return nil
}

func (s *Store) webMasterKey(ctx context.Context) ([]byte, error) {
	webMasterMu.Lock()
	if k := webMasterKeys[s]; len(k) == 32 {
		webMasterMu.Unlock()
		return k, nil
	}
	webMasterMu.Unlock()

	// Persist a per-DB 32-byte master key in the secrets namespace of godeep.db
	// if one does not exist yet (works identically on bare metal and hosted).
	raw, ok, err := s.Secret(ctx, "GODEEP_WEB_VAULT_KEY")
	if err == nil && ok && raw != "" {
		if k, derr := hex.DecodeString(strings.TrimSpace(raw)); derr == nil && len(k) == 32 {
			webMasterMu.Lock()
			webMasterKeys[s] = k
			webMasterMu.Unlock()
			return k, nil
		}
	}
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, err
	}
	if err := s.PutSecret(ctx, "GODEEP_WEB_VAULT_KEY", hex.EncodeToString(k), "web-vault"); err != nil {
		return nil, err
	}
	webMasterMu.Lock()
	webMasterKeys[s] = k
	webMasterMu.Unlock()
	return k, nil
}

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

// WebSecretSet encrypts and stores (or updates) a password for (origin, username).
func (s *Store) WebSecretSet(ctx context.Context, rawOrigin, username, password string) error {
	origin, err := NormalizeWebOrigin(rawOrigin)
	if err != nil {
		return err
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return errors.New("settings: username and password required")
	}
	master, err := s.webMasterKey(ctx)
	if err != nil {
		return err
	}
	subKey, err := hkdf.Key(sha256.New, master, []byte("godeep-web-secrets-v1"), origin, 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(subKey)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	aad := []byte(origin + "\x00" + username)
	ct := gcm.Seal(nil, nonce, []byte(password), aad)
	now := time.Now().Unix()

	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			INSERT INTO web_secrets(origin, username, nonce, ciphertext, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(origin, username) DO UPDATE SET
				nonce = excluded.nonce,
				ciphertext = excluded.ciphertext,
				updated_at = excluded.updated_at`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, username)
		st.BindBlob(3, nonce)
		st.BindBlob(4, ct)
		st.BindInt64(5, now)
		st.BindInt64(6, now)
		return st.Exec()
	})
}

// WebSecretGet decrypts the credential for (origin, username).
func (s *Store) WebSecretGet(ctx context.Context, rawOrigin, username string) (*WebSecretCredential, bool, error) {
	origin, err := NormalizeWebOrigin(rawOrigin)
	if err != nil {
		return nil, false, err
	}
	username = strings.TrimSpace(username)
	var out WebSecretCredential
	var nonce, ct []byte
	var found bool
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT id, origin, username, nonce, ciphertext, created_at, updated_at FROM web_secrets WHERE origin = ? AND username = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, username)
		if st.Step() {
			found = true
			out.ID = st.ColumnInt64(0)
			out.Origin = st.ColumnText(1)
			out.Username = st.ColumnText(2)
			nonce = append([]byte(nil), st.ColumnRawBlob(3)...)
			ct = append([]byte(nil), st.ColumnRawBlob(4)...)
			out.CreatedAt = st.ColumnInt64(5)
			out.UpdatedAt = st.ColumnInt64(6)
		}
		return st.Err()
	})
	if err != nil || !found {
		return nil, false, err
	}
	master, err := s.webMasterKey(ctx)
	if err != nil {
		return nil, false, err
	}
	subKey, err := hkdf.Key(sha256.New, master, []byte("godeep-web-secrets-v1"), origin, 32)
	if err != nil {
		return nil, false, err
	}
	block, err := aes.NewCipher(subKey)
	if err != nil {
		return nil, false, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false, err
	}
	aad := []byte(origin + "\x00" + username)
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, false, fmt.Errorf("settings: decrypt web secret: %w", err)
	}
	out.Password = string(plain)
	return &out, true, nil
}

// WebStorageGet returns a localStorage value for (origin, key).
func (s *Store) WebStorageGet(ctx context.Context, origin, key string) (string, bool, error) {
	var val string
	var found bool
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT value FROM web_local_storage WHERE origin = ? AND key = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, key)
		if st.Step() {
			found = true
			val = st.ColumnText(0)
		}
		return st.Err()
	})
	return val, found, err
}

// WebStorageSet stores a localStorage key/value for origin.
func (s *Store) WebStorageSet(ctx context.Context, origin, key, value string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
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
		return st.Exec()
	})
}

// WebStorageList returns all localStorage key/value pairs for origin.
func (s *Store) WebStorageList(ctx context.Context, origin string) (map[string]string, error) {
	out := map[string]string{}
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT key, value FROM web_local_storage WHERE origin = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		for st.Step() {
			out[st.ColumnText(0)] = st.ColumnText(1)
		}
		return st.Err()
	})
	return out, err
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

// WebIDBStoreInfo describes an IndexedDB object store.
type WebIDBStoreInfo struct {
	Name    string `json:"name"`
	KeyPath string `json:"keyPath"`
	Version int    `json:"version"`
}

func (s *Store) WebIDBStores(ctx context.Context, origin, dbName string) ([]WebIDBStoreInfo, error) {
	var out []WebIDBStoreInfo
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT store_name, key_path, version FROM web_idb_stores WHERE origin = ? AND db_name = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		for st.Step() {
			out = append(out, WebIDBStoreInfo{Name: st.ColumnText(0), KeyPath: st.ColumnText(1), Version: st.ColumnInt(2)})
		}
		return st.Err()
	})
	return out, err
}

func (s *Store) WebIDBCreateStore(ctx context.Context, origin, dbName, storeName, keyPath string, version int) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT INTO web_idb_stores(origin, db_name, store_name, key_path, version) VALUES(?, ?, ?, ?, ?) ON CONFLICT(origin, db_name, store_name) DO UPDATE SET key_path = excluded.key_path, version = excluded.version`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		st.BindText(4, keyPath)
		st.BindInt(5, version)
		return st.Exec()
	})
}

func (s *Store) WebIDBDeleteStore(ctx context.Context, origin, dbName, storeName string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, q := range []string{
			`DELETE FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ?`,
			`DELETE FROM web_idb_stores WHERE origin = ? AND db_name = ? AND store_name = ?`,
		} {
			st, _, err := db.Prepare(q)
			if err != nil {
				return err
			}
			st.BindText(1, origin)
			st.BindText(2, dbName)
			st.BindText(3, storeName)
			err = st.Exec()
			st.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) WebIDBDeleteDB(ctx context.Context, origin, dbName string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, q := range []string{
			`DELETE FROM web_idb_records WHERE origin = ? AND db_name = ?`,
			`DELETE FROM web_idb_stores WHERE origin = ? AND db_name = ?`,
		} {
			st, _, err := db.Prepare(q)
			if err != nil {
				return err
			}
			st.BindText(1, origin)
			st.BindText(2, dbName)
			err = st.Exec()
			st.Close()
			if err != nil {
				return err
			}
		}
		return nil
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

func (s *Store) WebIDBPut(ctx context.Context, origin, dbName, storeName, key, value string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT INTO web_idb_records(origin, db_name, store_name, key, value) VALUES(?, ?, ?, ?, ?) ON CONFLICT(origin, db_name, store_name, key) DO UPDATE SET value = excluded.value`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		st.BindText(4, key)
		st.BindText(5, value)
		return st.Exec()
	})
}

func (s *Store) WebIDBDelete(ctx context.Context, origin, dbName, storeName, key string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ? AND key = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		st.BindText(4, key)
		return st.Exec()
	})
}

func (s *Store) WebIDBClear(ctx context.Context, origin, dbName, storeName string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		return st.Exec()
	})
}

func (s *Store) WebIDBGetAll(ctx context.Context, origin, dbName, storeName string) ([]string, error) {
	var out []string
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT value FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ? ORDER BY key`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		for st.Step() {
			out = append(out, st.ColumnText(0))
		}
		return st.Err()
	})
	return out, err
}

// WebIDBKeys returns all keys in an IndexedDB object store.
func (s *Store) WebIDBKeys(ctx context.Context, origin, dbName, storeName string) ([]string, error) {
	var out []string
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT key FROM web_idb_records WHERE origin = ? AND db_name = ? AND store_name = ? ORDER BY key`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, origin)
		st.BindText(2, dbName)
		st.BindText(3, storeName)
		for st.Step() {
			out = append(out, st.ColumnText(0))
		}
		return st.Err()
	})
	return out, err
}

// WebCookie is one persisted RFC 6265 cookie row in godeep.db's web_cookies
// table, or in web_cookies_partitioned if it has a PartitionKey.
type WebCookie struct {
	Domain    string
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
}

// WebCookiesLoad returns all non-expired persistent cookies, partitioned ones too.
func (s *Store) WebCookiesLoad(ctx context.Context, nowMS int64) ([]WebCookie, error) {
	var out []WebCookie
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`
			SELECT domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms, '' FROM web_cookies WHERE expires_ms = 0 OR expires_ms > ?1
			UNION ALL
			SELECT domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms, partition_key FROM web_cookies_partitioned WHERE expires_ms = 0 OR expires_ms > ?1`)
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
			})
		}
		return st.Err()
	})
	return out, err
}

// WebCookiePut stores or replaces a cookie.
func (s *Store) WebCookiePut(ctx context.Context, c WebCookie) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		table, column, value, key := "web_cookies", "", "", ""
		if c.PartitionKey != "" {
			table, column, value, key = "web_cookies_partitioned", ", partition_key", ", ?", "partition_key, "
		}
		st, _, err := db.Prepare(`
			INSERT INTO ` + table + `(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms` + column + `)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?` + value + `)
			ON CONFLICT(` + key + `domain, path, name) DO UPDATE SET
				value = excluded.value,
				host_only = excluded.host_only,
				secure = excluded.secure,
				http_only = excluded.http_only,
				same_site = excluded.same_site,
				expires_ms = excluded.expires_ms,
				created_ms = excluded.created_ms`)
		if err != nil {
			return err
		}
		defer st.Close()
		b2i := func(b bool) int {
			if b {
				return 1
			}
			return 0
		}
		st.BindText(1, c.Domain)
		st.BindText(2, c.Path)
		st.BindText(3, c.Name)
		st.BindText(4, c.Value)
		st.BindInt(5, b2i(c.HostOnly))
		st.BindInt(6, b2i(c.Secure))
		st.BindInt(7, b2i(c.HttpOnly))
		st.BindInt(8, c.SameSite)
		st.BindInt64(9, c.ExpiresMS)
		st.BindInt64(10, c.CreatedMS)
		if c.PartitionKey != "" {
			st.BindText(11, c.PartitionKey)
		}
		return st.Exec()
	})
}

// WebCookieDelete removes one cookie, of a partition unless that is "".
func (s *Store) WebCookieDelete(ctx context.Context, domain, path, name, partition string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		q := `DELETE FROM web_cookies WHERE domain = ? AND path = ? AND name = ?`
		if partition != "" {
			q = `DELETE FROM web_cookies_partitioned WHERE domain = ? AND path = ? AND name = ? AND partition_key = ?`
		}
		st, _, err := db.Prepare(q)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, domain)
		st.BindText(2, path)
		st.BindText(3, name)
		if partition != "" {
			st.BindText(4, partition)
		}
		return st.Exec()
	})
}

// WebCookiePrune removes expired cookies.
func (s *Store) WebCookiePrune(ctx context.Context, nowMS int64) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		for _, table := range []string{"web_cookies", "web_cookies_partitioned"} {
			st, _, err := db.Prepare(`DELETE FROM ` + table + ` WHERE expires_ms > 0 AND expires_ms <= ?`)
			if err != nil {
				return err
			}
			st.BindInt64(1, nowMS)
			err = errors.Join(st.Exec(), st.Close())
			if err != nil {
				return err
			}
		}
		return nil
	})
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

// WebHistoryList returns the most recently visited URLs, up to limit (default 500).
func (s *Store) WebHistoryList(ctx context.Context, limit int) ([]WebHistoryEntry, error) {
	if limit <= 0 {
		limit = 500
	}
	var out []WebHistoryEntry
	err := s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT url, title, visit_count, visited_at FROM web_history ORDER BY visited_at DESC, url ASC LIMIT ?`)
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

// WebHistoryDelete removes one URL from web_history.
func (s *Store) WebHistoryDelete(ctx context.Context, rawURL string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`DELETE FROM web_history WHERE url = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, strings.TrimSpace(rawURL))
		return st.Exec()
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
