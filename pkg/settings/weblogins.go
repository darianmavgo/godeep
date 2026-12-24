package settings

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/board/osvault"
)

// webLoginsSchema is the migration for the passwords of sites (Chromium's Login
// Data): web_secrets has them, encrypted with a key of the vault; web_logins
// what else is known of each; web_logins_never the sites that no password is to
// be saved for; web_vault_keys the vault's keys, encrypted by the operating
// system where it can (board/osvault). They are the machine's own: nothing
// copies them to another one, unlike the namespace "secrets".
const webLoginsSchema = `
CREATE TABLE IF NOT EXISTS web_logins (
	origin           TEXT NOT NULL,
	username         TEXT NOT NULL,
	action_url       TEXT NOT NULL DEFAULT '',
	username_element TEXT NOT NULL DEFAULT '',
	password_element TEXT NOT NULL DEFAULT '',
	times_used       INTEGER NOT NULL DEFAULT 0,
	last_used        INTEGER NOT NULL DEFAULT 0, -- Unix milliseconds
	PRIMARY KEY (origin, username)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS web_logins_never (
	origin     TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS web_vault_keys (
	id         INTEGER PRIMARY KEY,
	kind       TEXT NOT NULL,
	key        BLOB NOT NULL,
	created_at INTEGER NOT NULL
);
DROP VIEW IF EXISTS web_passwords;
CREATE VIEW web_passwords AS
	SELECT s.id, s.origin, s.username, coalesce(l.action_url, '') AS action_url, coalesce(l.times_used, 0) AS times_used,
		datetime(l.last_used / 1000, 'unixepoch') AS last_used, datetime(s.created_at, 'unixepoch') AS created, datetime(s.updated_at, 'unixepoch') AS updated
	FROM web_secrets s LEFT JOIN web_logins l ON l.origin = s.origin AND l.username = s.username;
`

// oldVaultKey is the secret that had the vault's key as it is, until December
// 2026. It went with the other secrets to every machine and into its image.
const oldVaultKey = "GODEEP_WEB_VAULT_KEY"

// WebLogin is a site's password with what is known of it.
type WebLogin struct {
	WebSecretCredential
	Action                       string // where the form was sent
	UsernameField, PasswordField string // the names of its fields
	Used                         int
	LastUsed                     int64 // Unix milliseconds
}

// vaultCipher is for the passwords of one origin.
func vaultCipher(key []byte, origin string) (cipher.AEAD, error) {
	sub, err := hkdf.Key(sha256.New, key, []byte("godeep-web-secrets-v1"), origin, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(sub)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealed(key []byte, origin, username, password string) (nonce, text []byte, err error) {
	gcm, err := vaultCipher(key, origin)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	return nonce, gcm.Seal(nil, nonce, []byte(password), []byte(origin+"\x00"+username)), nil
}

// unsealed is a password, by the one of the keys that fits.
func unsealed(keys [][]byte, origin, username string, nonce, text []byte) (string, bool) {
	for _, k := range keys {
		gcm, err := vaultCipher(k, origin)
		if err != nil || len(nonce) != gcm.NonceSize() {
			continue
		}
		if p, err := gcm.Open(nil, nonce, text, []byte(origin+"\x00"+username)); err == nil {
			return string(p), true
		}
	}
	return "", false
}

type vaultKey struct {
	id   int64
	kind string
	key  []byte
}

// vaultKeys are the keys that can be used here, the newest first; the old one
// has no id. good says that the first is as it should be and the only one.
func vaultKeys(db *sqlite3.Conn) (keys []vaultKey, good bool, err error) {
	if err := eachRow(db, `SELECT id, kind, key FROM web_vault_keys ORDER BY id DESC`, func(st *sqlite3.Stmt) {
		k := vaultKey{id: st.ColumnInt64(0), kind: st.ColumnText(1)}
		if key, err := osvault.Unwrap(k.kind, st.ColumnBlob(2, nil)); err == nil && len(key) == 32 {
			k.key = key
			keys = append(keys, k)
		}
	}); err != nil && !noTable(err) {
		return nil, false, err
	}
	good = len(keys) == 1 && keys[0].kind == osvault.Kind()
	err = eachRow(db, `SELECT value FROM settings_all WHERE ns = ? AND key = ?`, func(st *sqlite3.Stmt) {
		var v Secret
		if json.Unmarshal([]byte(st.ColumnText(0)), &v) != nil {
			return
		}
		if key, err := hex.DecodeString(strings.TrimSpace(v.Value)); err == nil && len(key) == 32 {
			keys, good = append(keys, vaultKey{key: key}), false
		}
	}, Secrets, oldVaultKey)
	return keys, good, err
}

// vault is the key to encrypt with. If there is none that the system protects,
// it makes one, encrypts with it what the others have encrypted, and deletes those.
func vault(db *sqlite3.Conn) ([]byte, error) {
	keys, good, err := vaultKeys(db)
	if err != nil {
		return nil, err
	}
	if good {
		return keys[0].key, nil
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	wrapped, err := osvault.Wrap(key)
	if err != nil {
		return nil, fmt.Errorf("settings: the system doesn't encrypt the key of the passwords: %w", err)
	}
	var old [][]byte
	for _, k := range keys {
		old = append(old, k.key)
	}
	type row struct {
		id           int64
		origin, user string
		nonce, text  []byte
	}
	var rows []row
	if err := eachRow(db, `SELECT id, origin, username, nonce, ciphertext FROM web_secrets`, func(st *sqlite3.Stmt) {
		rows = append(rows, row{st.ColumnInt64(0), st.ColumnText(1), st.ColumnText(2), st.ColumnBlob(3, nil), st.ColumnBlob(4, nil)})
	}); err != nil {
		return nil, err
	}
	if err := db.Exec(`PRAGMA secure_delete = ON`); err != nil { // what goes is written over
		return nil, err
	}
	for _, r := range rows {
		p, ok := unsealed(old, r.origin, r.user, r.nonce, r.text)
		if !ok {
			continue // of a key that isn't here: it stays as it is
		}
		nonce, text, err := sealed(key, r.origin, r.user, p)
		if err != nil {
			return nil, err
		}
		if err := eachRow(db, `UPDATE web_secrets SET nonce = ?, ciphertext = ? WHERE id = ?`, nil, nonce, text, r.id); err != nil {
			return nil, err
		}
	}
	for _, k := range keys {
		if k.id != 0 {
			err = eachRow(db, `DELETE FROM web_vault_keys WHERE id = ?`, nil, k.id)
		} else if err = eachRow(db, `DELETE FROM settings WHERE ns = ? AND key = ?`, nil, Secrets, oldVaultKey); err == nil {
			err = eachRow(db, `DELETE FROM settings_for WHERE ns = ? AND key = ?`, nil, Secrets, oldVaultKey)
		}
		if err != nil {
			return nil, err
		}
	}
	return key, eachRow(db, `INSERT INTO web_vault_keys(kind, key, created_at) VALUES(?, ?, ?)`, nil, osvault.Kind(), wrapped, time.Now().Unix())
}

// WebSecretSet encrypts and keeps the password of username at an origin.
func (s *Store) WebSecretSet(ctx context.Context, rawOrigin, username, password string) error {
	if strings.TrimSpace(username) == "" {
		return errors.New("settings: username and password required")
	}
	return s.WebLoginSave(ctx, WebLogin{WebSecretCredential: WebSecretCredential{WebSecretMeta: WebSecretMeta{Origin: rawOrigin, Username: username}, Password: password}})
}

// WebLoginSave keeps l, in the place of the one that has the same origin and user name.
func (s *Store) WebLoginSave(ctx context.Context, l WebLogin) error {
	origin, err := NormalizeWebOrigin(l.Origin)
	if err != nil {
		return err
	}
	if l.Password == "" {
		return errors.New("settings: no password")
	}
	user, now := strings.TrimSpace(l.Username), time.Now()
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		key, err := vault(db)
		if err != nil {
			return err
		}
		nonce, text, err := sealed(key, origin, user, l.Password)
		if err != nil {
			return err
		}
		if err := eachRow(db, `INSERT INTO web_secrets(origin, username, nonce, ciphertext, created_at, updated_at) VALUES(?1, ?2, ?3, ?4, ?5, ?5)
			ON CONFLICT(origin, username) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`, nil,
			origin, user, nonce, text, now.Unix()); err != nil {
			return err
		}
		return eachRow(db, `INSERT INTO web_logins(origin, username, action_url, username_element, password_element, times_used, last_used) VALUES(?1, ?2, ?3, ?4, ?5, ?6, ?7)
			ON CONFLICT(origin, username) DO UPDATE SET action_url = iif(?3 = '', action_url, ?3), username_element = iif(?4 = '', username_element, ?4),
				password_element = iif(?5 = '', password_element, ?5), times_used = max(times_used, ?6), last_used = max(last_used, ?7)`, nil,
			origin, user, l.Action, l.UsernameField, l.PasswordField, l.Used, l.LastUsed)
	})
}

// webLogins reads those of an origin, or of all with "", the last used first.
func webLogins(db *sqlite3.Conn, origin string) (out []WebLogin, texts [][2][]byte, err error) {
	err = eachRow(db, `SELECT s.id, s.origin, s.username, s.created_at, s.updated_at, coalesce(l.action_url, ''), coalesce(l.username_element, ''),
			coalesce(l.password_element, ''), coalesce(l.times_used, 0), coalesce(l.last_used, 0), s.nonce, s.ciphertext
		FROM web_secrets s LEFT JOIN web_logins l ON l.origin = s.origin AND l.username = s.username
		WHERE ?1 = '' OR s.origin = ?1 ORDER BY max(coalesce(l.last_used, 0), s.created_at * 1000) DESC, s.id DESC`, func(st *sqlite3.Stmt) {
		out = append(out, WebLogin{
			WebSecretCredential: WebSecretCredential{WebSecretMeta: WebSecretMeta{ID: st.ColumnInt64(0), Origin: st.ColumnText(1), Username: st.ColumnText(2),
				CreatedAt: st.ColumnInt64(3), UpdatedAt: st.ColumnInt64(4)}},
			Action: st.ColumnText(5), UsernameField: st.ColumnText(6), PasswordField: st.ColumnText(7), Used: st.ColumnInt(8), LastUsed: st.ColumnInt64(9)})
		texts = append(texts, [2][]byte{st.ColumnBlob(10, nil), st.ColumnBlob(11, nil)})
	}, origin)
	return out, texts, err
}

// readLogins is a transaction for webLogins. A database that an older godeep
// made gets the tables first.
func (s *Store) readLogins(ctx context.Context, write bool, fn func(*sqlite3.Conn) error) error {
	err := s.tx(ctx, write, fn)
	if noTable(err) && !write {
		err = s.tx(ctx, true, fn)
	}
	if err == errNoDB {
		return nil
	}
	return err
}

// WebLoginList is every login without its password.
func (s *Store) WebLoginList(ctx context.Context) (out []WebLogin, err error) {
	err = s.readLogins(ctx, false, func(db *sqlite3.Conn) (err error) {
		out, _, err = webLogins(db, "")
		return err
	})
	return out, err
}

// WebSecretList says which accounts rawOrigin has a password for, the last used first.
func (s *Store) WebSecretList(ctx context.Context, rawOrigin string) (out []WebSecretMeta, err error) {
	origin, err := NormalizeWebOrigin(rawOrigin)
	if err != nil {
		return nil, err
	}
	err = s.readLogins(ctx, false, func(db *sqlite3.Conn) error {
		all, _, err := webLogins(db, origin)
		out = nil
		for _, l := range all {
			out = append(out, l.WebSecretMeta)
		}
		return err
	})
	return out, err
}

// WebLoginsOf are the logins of an origin with their passwords, the last used
// first, but for those that another machine or person has encrypted.
func (s *Store) WebLoginsOf(ctx context.Context, rawOrigin string) ([]WebLogin, error) {
	origin, err := NormalizeWebOrigin(rawOrigin)
	if err != nil {
		return nil, err
	}
	var out []WebLogin
	stale := false
	read := func(db *sqlite3.Conn) error {
		all, texts, err := webLogins(db, origin)
		out = nil
		if err != nil || len(all) == 0 {
			return err
		}
		keys, good, err := vaultKeys(db)
		if err != nil {
			return err
		}
		stale = !good && len(keys) > 0
		var plain [][]byte
		for _, k := range keys {
			plain = append(plain, k.key)
		}
		for i, l := range all {
			if p, ok := unsealed(plain, l.Origin, l.Username, texts[i][0], texts[i][1]); ok {
				l.Password = p
				out = append(out, l)
			}
		}
		return nil
	}
	if err := s.readLogins(ctx, false, read); err != nil {
		return nil, err
	}
	if stale { // the key isn't protected: what was read is right in any case
		_ = s.tx(ctx, true, func(db *sqlite3.Conn) error { _, err := vault(db); return err })
	}
	return out, nil
}

// WebSecretGet is the login of username at an origin.
func (s *Store) WebSecretGet(ctx context.Context, rawOrigin, username string) (*WebSecretCredential, bool, error) {
	all, err := s.WebLoginsOf(ctx, rawOrigin)
	if err != nil {
		return nil, false, err
	}
	for i := range all {
		if all[i].Username == strings.TrimSpace(username) {
			return &all[i].WebSecretCredential, true, nil
		}
	}
	return nil, false, nil
}

// WebLoginUsed notes that somebody signed in with a login.
func (s *Store) WebLoginUsed(ctx context.Context, origin, username string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return eachRow(db, `INSERT INTO web_logins(origin, username, times_used, last_used) VALUES(?1, ?2, 1, ?3)
			ON CONFLICT(origin, username) DO UPDATE SET times_used = times_used + 1, last_used = ?3`, nil, origin, username, time.Now().UnixMilli())
	})
}

// WebLoginDelete deletes the login with an ID.
func (s *Store) WebLoginDelete(ctx context.Context, id int64) error {
	return s.forgetRows(ctx, func(db *sqlite3.Conn) error {
		if err := db.Exec(`PRAGMA secure_delete = ON`); err != nil {
			return err
		}
		if err := eachRow(db, `DELETE FROM web_logins WHERE (origin, username) IN (SELECT origin, username FROM web_secrets WHERE id = ?)`, nil, id); err != nil {
			return err
		}
		return eachRow(db, `DELETE FROM web_secrets WHERE id = ?`, nil, id)
	})
}

// WebLoginNever keeps whether passwords of an origin are never to be saved.
func (s *Store) WebLoginNever(ctx context.Context, rawOrigin string, never bool) error {
	origin, err := NormalizeWebOrigin(rawOrigin)
	if err != nil {
		return err
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if !never {
			return eachRow(db, `DELETE FROM web_logins_never WHERE origin = ?`, nil, origin)
		}
		return eachRow(db, `INSERT OR IGNORE INTO web_logins_never(origin, created_at) VALUES(?, ?)`, nil, origin, time.Now().Unix())
	})
}

// WebLoginNevers are the origins that no password is to be saved for.
func (s *Store) WebLoginNevers(ctx context.Context) (out []string, err error) {
	err = s.readLogins(ctx, false, func(db *sqlite3.Conn) error {
		out = nil
		return eachRow(db, `SELECT origin FROM web_logins_never ORDER BY origin`, func(st *sqlite3.Stmt) { out = append(out, st.ColumnText(0)) })
	})
	return out, err
}
