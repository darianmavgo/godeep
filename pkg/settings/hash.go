package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// The hash table is a blob cache shaped after Chromium's disk cache (its
// "simple" backend), kept in godeep.db instead of in files: gomium's HTTP
// cache. The logic, not the code, is Chromium's:
//
//   - An entry is found by a 64-bit hash of its key (Chromium names each
//     entry's file by one). The hash is FNV-1a: a few ns a key, stable
//     across runs and builds, unlike maphash; MD5 or SHA-1 would cost more
//     and a cache key gains nothing from them. The key is kept too: a
//     collision reads as a miss and the newer entry wins the slot.
//   - Least recently used goes first. The use time is a clock in
//     milliseconds that a write always moves past the newest entry's, so
//     entries written in the same moment still leave in the order they came
//     (never by hash). A hit writes it again only once a minute, as
//     Chromium's index keeps it coarse, so a hit is a read, not a write.
//   - Over the high watermark, entries are evicted down to the low one,
//     95% of it (Chromium evicts a twentieth of the cache at a time), so a
//     full cache doesn't evict on every write.
//   - An entry over an eighth of the cache isn't kept (Chromium's largest
//     entry is a fraction of the cache too).
//
// The value is the row's last column: SQLite reads a row's columns in
// order, so the LRU and size queries never read a body. hash_total is
// the entry count and byte total, updated in the transaction that changes
// a row (O(1) to check, like Chromium's in-memory index); Evict sums the
// table again before it evicts, which also mends a total that drifted.

// HashCache is godeep.db's hash table.
type HashCache struct{ s *Store }

// Hash is the store's hash table.
func (s *Store) Hash() HashCache { return HashCache{s} }

// HashEntry is one cached value.
type HashEntry struct {
	Key     string
	Value   []byte
	Meta    json.RawMessage
	Used    time.Time
	Updated time.Time
}

// touchEvery is how stale an entry's use time gets before a hit writes it.
const touchEvery = 60_000 // milliseconds

// KeyHash is FNV-1a (64-bit) of key, as SQLite's signed integer.
func KeyHash(key string) int64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(key); i++ {
		h ^= uint64(key[i])
		h *= 1099511628211
	}
	return int64(h)
}

// Get returns key's entry; false if there is none. It marks the entry
// used when its use time is over a minute old.
func (c HashCache) Get(ctx context.Context, key string) (HashEntry, bool, error) {
	var e HashEntry
	found := false
	var used int64
	h := KeyHash(key)
	err := c.s.read(ctx, func(db *sqlite3.Conn) (err error) {
		st, _, err := db.Prepare(hashGetSQL)
		if err != nil {
			return err
		}
		defer st.Close()
		e, used, found, err = hashGetIn(st, h, key)
		return err
	})
	if err != nil && noTable(err) {
		return e, false, nil // a godeep.db from before the hash table
	}
	if err != nil || !found {
		return e, found, err
	}
	if time.Now().UnixMilli()-used >= touchEvery {
		// A failed touch only makes the entry look older.
		_ = c.s.tx(ctx, true, func(db *sqlite3.Conn) error { return hashTouchIn(db, h) })
	}
	return e, true, nil
}

const hashGetSQL = `SELECT key, meta, used, updated, value FROM hash WHERE hash = ?`

// hashGetIn reads the entry at h with st, which is hashGetSQL.
func hashGetIn(st *sqlite3.Stmt, h int64, key string) (e HashEntry, used int64, found bool, err error) {
	st.BindInt64(1, h)
	if st.Step() && st.ColumnText(0) == key {
		found = true
		e.Key = key
		e.Meta = json.RawMessage(st.ColumnText(1))
		used = st.ColumnInt64(2)
		e.Used = time.UnixMilli(used)
		e.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(3))
		e.Value = append([]byte{}, st.ColumnRawBlob(4)...)
	}
	return e, used, found, st.Reset()
}

func hashTouchIn(db *sqlite3.Conn, h int64) error {
	return execInts(db, `UPDATE hash SET used = max(?, (SELECT ifnull(max(used), 0) + 1 FROM hash)) WHERE hash = ?`, time.Now().UnixMilli(), h)
}

// HashTotal is the table's size.
type HashTotal struct {
	Entries int64
	Bytes   int64
}

// Put stores value under key with meta (any JSON value; nil: {}),
// replacing what was there (or what collided with it), and returns the
// table's new total. The size counted is the key's, meta's and value's.
func (c HashCache) Put(ctx context.Context, key string, value []byte, meta any) (HashTotal, error) {
	var total HashTotal
	if key == "" {
		return total, errors.New("settings: hash: empty key")
	}
	m := []byte("{}")
	if meta != nil {
		var err error
		if m, err = json.Marshal(meta); err != nil {
			return total, err
		}
	}
	if value == nil {
		value = []byte{}
	}
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) (err error) {
		total, err = hashPutIn(db, KeyHash(key), key, m, value)
		return err
	})
	return total, err
}

func hashPutIn(db *sqlite3.Conn, h int64, key string, m, value []byte) (total HashTotal, err error) {
	size := int64(len(key) + len(m) + len(value))
	old, had, err := rowSize(db, h)
	if err != nil {
		return total, err
	}
	// used: now, or just past the newest entry (hash_lru makes that a
	// seek), so the order of writes is the LRU order.
	st, _, err := db.Prepare(`INSERT INTO hash (hash, key, meta, size, used, updated, value)
		VALUES (?, ?, ?, ?, max(?, (SELECT ifnull(max(used), 0) + 1 FROM hash)), ?, ?)
		ON CONFLICT (hash) DO UPDATE SET key = excluded.key, meta = excluded.meta, size = excluded.size,
			used = excluded.used, updated = excluded.updated, value = excluded.value`)
	if err != nil {
		return total, err
	}
	defer st.Close()
	st.BindInt64(1, h)
	st.BindText(2, key)
	st.BindText(3, string(m))
	st.BindInt64(4, size)
	st.BindInt64(5, time.Now().UnixMilli())
	st.BindText(6, time.Now().UTC().Format(time.RFC3339Nano))
	st.BindBlob(7, value)
	if err := st.Exec(); err != nil {
		return total, fmt.Errorf("settings: hash %s: %w", key, err)
	}
	dn := int64(1)
	if had {
		dn = 0
	}
	return addTotal(db, dn, size-old)
}

// SetMeta replaces key's meta and marks it used, leaving its value as it
// is (Chromium rewrites an entry's headers, not its body, after a 304).
// false: key isn't there.
func (c HashCache) SetMeta(ctx context.Context, key string, meta any) (bool, error) {
	m, err := json.Marshal(meta)
	if err != nil {
		return false, err
	}
	found := false
	err = c.s.tx(ctx, true, func(db *sqlite3.Conn) (err error) {
		found, err = hashSetMetaIn(db, KeyHash(key), key, m)
		return err
	})
	return found, err
}

func hashSetMetaIn(db *sqlite3.Conn, h int64, key string, m []byte) (found bool, err error) {
	var old int64
	if err := each(db, fmt.Sprintf(`SELECT length(CAST(meta AS BLOB)) FROM hash WHERE hash = %d AND key = %s`, h, quoteText(key)), func(st *sqlite3.Stmt) {
		found, old = true, st.ColumnInt64(0)
	}); err != nil || !found {
		return false, err
	}
	st, _, err := db.Prepare(`UPDATE hash SET meta = ?, size = size + ?, used = max(?, (SELECT ifnull(max(used), 0) + 1 FROM hash)) WHERE hash = ?`)
	if err != nil {
		return false, err
	}
	defer st.Close()
	delta := int64(len(m)) - old
	st.BindText(1, string(m))
	st.BindInt64(2, delta)
	st.BindInt64(3, time.Now().UnixMilli())
	st.BindInt64(4, h)
	if err := st.Exec(); err != nil {
		return false, err
	}
	_, err = addTotal(db, 0, delta)
	return true, err
}

// rowSize is the size of the row at h, if there is one.
func rowSize(db *sqlite3.Conn, h int64) (int64, bool, error) {
	st, _, err := db.Prepare(`SELECT size FROM hash WHERE hash = ?`)
	if err != nil {
		return 0, false, err
	}
	defer st.Close()
	st.BindInt64(1, h)
	if st.Step() {
		return st.ColumnInt64(0), true, nil
	}
	return 0, false, st.Err()
}

// addTotal moves hash_total by entries and bytes and returns it.
func addTotal(db *sqlite3.Conn, entries, bytes int64) (HashTotal, error) {
	var t HashTotal
	st, _, err := db.Prepare(`UPDATE hash_total SET entries = entries + ?, bytes = bytes + ? WHERE id = 0 RETURNING entries, bytes`)
	if err != nil {
		return t, err
	}
	defer st.Close()
	st.BindInt64(1, entries)
	st.BindInt64(2, bytes)
	if st.Step() {
		t = HashTotal{st.ColumnInt64(0), st.ColumnInt64(1)}
	}
	return t, st.Err()
}

// Delete removes key (nothing there is not an error).
func (c HashCache) Delete(ctx context.Context, key string) error {
	h := KeyHash(key)
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		size, had, err := rowSize(db, h)
		if err != nil || !had {
			return err
		}
		st, _, err := db.Prepare(`DELETE FROM hash WHERE hash = ? AND key = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt64(1, h)
		st.BindText(2, key)
		if err := st.Exec(); err != nil {
			return err
		}
		if db.Changes() == 0 {
			return nil // the slot holds a colliding key
		}
		_, err = addTotal(db, -1, -size)
		return err
	})
}

// hashDropIn removes the entries whose key which picks, and says which slots
// are free now.
func hashDropIn(db *sqlite3.Conn, which func(key string) bool) (went []int64, err error) {
	size := int64(0)
	// The key comes before the value in a row, which isn't read.
	if err := each(db, "SELECT hash, key, size FROM hash", func(st *sqlite3.Stmt) {
		if which(st.ColumnText(1)) {
			went = append(went, st.ColumnInt64(0))
			size += st.ColumnInt64(2)
		}
	}); err != nil || len(went) == 0 {
		return nil, err
	}
	for _, h := range went {
		if err := execInts(db, "DELETE FROM hash WHERE hash = ?", h); err != nil {
			return nil, err
		}
	}
	_, err = addTotal(db, -int64(len(went)), -size)
	return went, err
}

// Clear empties the table.
func (c HashCache) Clear(ctx context.Context) error {
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if err := exec(db, `DELETE FROM hash`); err != nil {
			return err
		}
		return exec(db, `UPDATE hash_total SET entries = 0, bytes = 0 WHERE id = 0`)
	})
}

// Total is the table's entry count and size.
func (c HashCache) Total(ctx context.Context) (HashTotal, error) {
	var t HashTotal
	err := c.s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT entries, bytes FROM hash_total WHERE id = 0`)
		if err != nil {
			return err
		}
		defer st.Close()
		if st.Step() {
			t = HashTotal{st.ColumnInt64(0), st.ColumnInt64(1)}
		}
		return st.Err()
	})
	if err != nil && noTable(err) {
		return HashTotal{}, nil
	}
	return t, err
}

// evictBatch is how many entries an eviction step looks at.
const evictBatch = 256

// Evict brings the table under high: when it holds more, it evicts the
// least recently used entries until it holds at most low, in one
// transaction. It returns how many it evicted.
func (c HashCache) Evict(ctx context.Context, high, low int64) (int, error) {
	n := 0
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		// The exact total, which also mends a drifted hash_total.
		var t HashTotal
		if err := each(db, `SELECT count(*), coalesce(sum(size), 0) FROM hash`, func(st *sqlite3.Stmt) {
			t = HashTotal{st.ColumnInt64(0), st.ColumnInt64(1)}
		}); err != nil {
			return err
		}
		if t.Bytes > high {
			for t.Bytes > low {
				var hs []int64
				var sizes []int64
				if err := each(db, fmt.Sprintf(`SELECT hash, size FROM hash ORDER BY used, hash LIMIT %d`, evictBatch), func(st *sqlite3.Stmt) {
					hs = append(hs, st.ColumnInt64(0))
					sizes = append(sizes, st.ColumnInt64(1))
				}); err != nil {
					return err
				}
				if len(hs) == 0 {
					break
				}
				var del []string
				for i, h := range hs {
					if t.Bytes <= low {
						break
					}
					del = append(del, fmt.Sprint(h))
					t.Bytes -= sizes[i]
					t.Entries--
				}
				if err := exec(db, `DELETE FROM hash WHERE hash IN (`+strings.Join(del, ",")+`)`); err != nil {
					return err
				}
				n += len(del)
			}
		}
		return execInts(db, `UPDATE hash_total SET entries = ?, bytes = ? WHERE id = 0`, t.Entries, t.Bytes)
	})
	return n, err
}

// quoteText is s as a SQL string literal.
func quoteText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// execInts runs sql with integer args.
func execInts(db *sqlite3.Conn, sql string, args ...int64) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		st.BindInt64(i+1, a)
	}
	return st.Exec()
}

// each runs q and calls row for every row.
func each(db *sqlite3.Conn, q string, row func(*sqlite3.Stmt)) error {
	st, _, err := db.Prepare(q)
	if err != nil {
		return err
	}
	defer st.Close()
	for st.Step() {
		row(st)
	}
	return st.Err()
}

// MaxCacheFile is the most a cache in godeep.db may hold on the store's
// volume: want, or less on FAT, whose files end at 4 GiB, and godeep.db
// holds more than the cache.
func (s *Store) MaxCacheFile(want int64) int64 {
	if strings.HasPrefix(s.vol.Type(), "FAT") {
		return min(want, 3<<30)
	}
	return want
}
