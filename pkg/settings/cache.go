package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// Cache is one namespace of the cache table: blobs an app fetched or made
// and can make again (gomium's HTTP responses), with JSON metadata of its
// own (headers, validators). Unlike settings, a cache may be emptied at
// any time: Prune evicts the least recently used entries.
//
//	c := st.Cache("http")
//	c.Put(ctx, url, body, meta)
//	e, ok, err := c.Get(ctx, url)
type Cache struct {
	s  *Store
	ns string
}

// Cache is namespace ns of the cache table.
func (s *Store) Cache(ns string) Cache { return Cache{s, ns} }

// CacheEntry is one cached blob.
type CacheEntry struct {
	Value   []byte
	Meta    json.RawMessage
	Updated time.Time // when it was Put
}

// useStamp is the LRU clock: unix nanoseconds, never repeating within a
// process, so the order of two uses is the order they happened in.
var lastUse = make(chan int64, 1)

func init() { lastUse <- 0 }

func useStamp() int64 {
	last := <-lastUse
	n := time.Now().UnixNano()
	if n <= last {
		n = last + 1
	}
	lastUse <- n
	return n
}

// Get returns key's entry and marks it used; false if there is none.
func (c Cache) Get(ctx context.Context, key string) (CacheEntry, bool, error) {
	var e CacheEntry
	found := false
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`UPDATE cache SET used = ? WHERE ns = ? AND key = ? RETURNING value, meta, updated`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt64(1, useStamp())
		st.BindText(2, c.ns)
		st.BindText(3, key)
		if st.Step() {
			found = true
			e.Value = append([]byte{}, st.ColumnRawBlob(0)...)
			e.Meta = json.RawMessage(st.ColumnText(1))
			e.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(2))
		}
		return st.Err()
	})
	return e, found, err
}

// Put stores value under key with meta (any JSON value; nil: {}),
// replacing what was there.
func (c Cache) Put(ctx context.Context, key string, value []byte, meta any) error {
	if c.ns == "" || key == "" {
		return errors.New("settings: cache: empty namespace or key")
	}
	m := []byte("{}")
	if meta != nil {
		var err error
		if m, err = json.Marshal(meta); err != nil {
			return err
		}
	}
	if value == nil {
		value = []byte{}
	}
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO cache (ns, key, value, meta, size, used, updated) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, c.ns)
		st.BindText(2, key)
		st.BindBlob(3, value)
		st.BindText(4, string(m))
		st.BindInt64(5, int64(len(value)))
		st.BindInt64(6, useStamp())
		st.BindText(7, time.Now().UTC().Format(time.RFC3339Nano))
		if err := st.Exec(); err != nil {
			return fmt.Errorf("settings: cache %s/%s: %w", c.ns, key, err)
		}
		return nil
	})
}

// Delete removes key (nothing there is not an error).
func (c Cache) Delete(ctx context.Context, key string) error {
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM cache WHERE ns = ? AND key = ?`, c.ns, key)
	})
}

// Keys lists the namespace's keys in order, without marking them used.
func (c Cache) Keys(ctx context.Context) ([]string, error) {
	var keys []string
	err := c.s.tx(ctx, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT key FROM cache WHERE ns = ? ORDER BY key`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, c.ns)
		for st.Step() {
			if err := ctx.Err(); err != nil {
				return err
			}
			keys = append(keys, st.ColumnText(0))
		}
		return st.Err()
	})
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil, nil
	}
	return keys, err
}

// Clear empties the namespace.
func (c Cache) Clear(ctx context.Context) error {
	return c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM cache WHERE ns = ?`, c.ns)
	})
}

// Prune evicts the least recently used entries until the namespace holds
// at most maxBytes, in one transaction, and returns how many it evicted.
func (c Cache) Prune(ctx context.Context, maxBytes int64) (int, error) {
	n := 0
	err := c.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		// Keep the newest entries whose running total fits; evict the rest.
		st, _, err := db.Prepare(`DELETE FROM cache WHERE ns = ?1 AND key IN (
			SELECT key FROM (
				SELECT key, sum(size) OVER (ORDER BY used DESC, key ROWS UNBOUNDED PRECEDING) AS total
				FROM cache WHERE ns = ?1)
			WHERE total > ?2)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, c.ns)
		st.BindInt64(2, maxBytes)
		if err := st.Exec(); err != nil {
			return err
		}
		n = int(db.Changes())
		return nil
	})
	return n, err
}

// CacheUsage is one namespace's share of the cache.
type CacheUsage struct {
	NS      string
	Entries int
	Bytes   int64
}

// CacheUsage lists the cache's namespaces and their sizes.
func (s *Store) CacheUsage(ctx context.Context) ([]CacheUsage, error) {
	var out []CacheUsage
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ns, count(*), sum(size) FROM cache GROUP BY ns ORDER BY ns`)
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			out = append(out, CacheUsage{st.ColumnText(0), st.ColumnInt(1), st.ColumnInt64(2)})
		}
		return st.Err()
	})
	return out, err
}
