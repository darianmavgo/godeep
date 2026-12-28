package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/idb"
	"github.com/darianmavgo/gomium/web/js"
)

// IndexedDB is the databases of a site
// (blink/renderer/modules/indexeddb/inspector_indexed_db_agent.cc).

func init() { Register("IndexedDB", newIndexedDB) }

type indexedDB struct{ s *Session }

func newIndexedDB(s *Session) Part {
	d := &indexedDB{s}
	nothing := func(*Call) (any, error) { return nil, nil }
	forget := func(*Call) (any, error) {
		if s.run != nil && s.run.w != nil {
			s.run.w.release(shownEntries)
		}
		return nil, nil
	}
	return Part{Commands: s.inBuckets(Commands{
		"enable":                   nothing,
		"disable":                  forget,
		"requestDatabaseNames":     d.names,
		"requestDatabase":          d.database,
		"requestData":              d.data,
		"getMetadata":              d.metadata,
		"deleteDatabase":           d.delete,
		"clearObjectStore":         d.clear,
		"deleteObjectStoreEntries": d.deleteEntries,
	})}
}

// shownEntries is the group that the objects of entries are in.
const shownEntries = "indexeddb"

// bucketOf is Storage.StorageBucket.
type bucketOf struct {
	StorageKey string  `json:"storageKey"`
	Name       *string `json:"name,omitempty"`
}

// inBuckets has the commands end what enterBucket has begun.
func (s *Session) inBuckets(l Commands) Commands {
	for name, do := range l {
		l[name] = func(c *Call) (any, error) {
			defer func() {
				if s.inBucket != nil {
					s.inBucket.LeaveBucket()
					s.inBucket = nil
				}
			}()
			return do(c)
		}
	}
	return l
}

// enterBucket has the rest of the command work with a bucket of p's site.
func (s *Session) enterBucket(p *content.Page, name string) error {
	if !p.EnterBucket(name) {
		return errors.New("Couldn't retrieve bucket")
	}
	s.inBucket = p
	return nil
}

type databaseCall struct {
	SecurityOrigin  *string        `json:"securityOrigin"`
	StorageKey      *string        `json:"storageKey"`
	StorageBucket   *bucketOf      `json:"storageBucket"`
	DatabaseName    string         `json:"databaseName"`
	ObjectStoreName string         `json:"objectStoreName"`
	KeyRange        *shownKeyRange `json:"keyRange"`
}

// at reads c and finds the page, of the tab or in one of its frames, that it is for.
func (d *indexedDB) at(c *Call) (*databaseCall, *content.Page, error) {
	in := &databaseCall{}
	if err := c.Bind(in); err != nil {
		return nil, nil, err
	}
	p, err := d.s.pageWith(in.SecurityOrigin, in.StorageKey, in.StorageBucket)
	return in, p, err
}

// pageWith finds the page with an origin, a storage key or a bucket, of which there must
// be exactly one.
func (s *Session) pageWith(origin, key *string, bucket *bucketOf) (*content.Page, error) {
	n := 0
	for _, has := range []bool{origin != nil, key != nil, bucket != nil} {
		if has {
			n++
		}
	}
	if n != 1 {
		return nil, invalid("At least and at most one of security_origin, storage_key, and storage_bucket must be specified.")
	}
	if bucket != nil {
		key = &bucket.StorageKey
	}
	if s.page != nil {
		for _, p := range s.page.Tree() {
			if p.StorageKey() == "" || key != nil && p.StorageKey() != *key || key == nil && content.OriginOf(p.StorageKey()) != *origin {
				continue
			}
			if bucket != nil && bucket.Name != nil {
				return p, s.enterBucket(p, *bucket.Name)
			}
			return p, nil
		}
	}
	return nil, errors.New("No document for given frame found")
}

func (d *indexedDB) names(c *Call) (any, error) {
	_, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	names, err := p.DatabaseNames()
	if err != nil {
		return nil, err
	}
	return map[string]any{"databaseNames": names}, nil
}

func shownKeyPath(path any) map[string]any {
	switch path := path.(type) {
	case string:
		return map[string]any{"type": "string", "string": path}
	case []any:
		return map[string]any{"type": "array", "array": path}
	}
	return map[string]any{"type": "null"}
}

func (d *indexedDB) database(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	answer := c.Later()
	p.OpenDatabase(in.DatabaseName, func(db *content.Database, err error) {
		if err != nil {
			answer(nil, err)
			return
		}
		stores := []any{}
		for _, o := range db.Stores {
			indexes := []any{}
			for _, x := range o.Indexes {
				indexes = append(indexes, map[string]any{"name": x.Name, "keyPath": shownKeyPath(x.Path), "unique": x.Unique, "multiEntry": x.Multi})
			}
			stores = append(stores, map[string]any{"name": o.Name, "keyPath": shownKeyPath(o.Path), "autoIncrement": o.Auto, "indexes": indexes})
		}
		answer(map[string]any{"databaseWithObjectStores": map[string]any{"name": in.DatabaseName, "version": db.Version, "objectStores": stores}}, nil)
	})
	return nil, nil
}

// do has fn use the store that c names, and answers with what result has then.
func (d *indexedDB) do(c *Call, in *databaseCall, p *content.Page, write bool, fn func(h *idb.Hub, tx int, s *idb.Object) error, result func() any) (any, error) {
	answer := c.Later()
	p.OpenDatabase(in.DatabaseName, func(db *content.Database, err error) {
		if err != nil {
			answer(nil, err)
			return
		}
		db.Do(in.ObjectStoreName, write, func(tx int, s *idb.Object) error { return fn(p.Databases(), tx, s) }, func(err error) {
			if err != nil {
				answer(nil, err)
				return
			}
			answer(result(), nil)
		})
	})
	return nil, nil
}

// data gives some of the entries of a store, or of one of its indexes.
func (d *indexedDB) data(c *Call) (any, error) {
	var part struct {
		IndexName *string `json:"indexName"`
		SkipCount *int    `json:"skipCount"`
		PageSize  *int    `json:"pageSize"`
	}
	if err := c.Bind(&part); err != nil {
		return nil, err
	}
	if part.SkipCount == nil || part.PageSize == nil {
		return nil, invalid("Invalid parameters")
	}
	in, p, err := d.at(c)
	if in == nil {
		return nil, err
	}
	var r idb.Range
	if in.KeyRange != nil {
		var ok bool
		if r, ok = in.KeyRange.keys(); !ok {
			return nil, errors.New("Can not parse key range.")
		}
	}
	if err != nil {
		return nil, err
	}
	size := *part.PageSize
	var rows []idb.Row
	return d.do(c, in, p, false, func(h *idb.Hub, tx int, s *idb.Object) (err error) {
		q := idb.Query{Tx: tx, Store: s.ID, Range: r, Skip: *part.SkipCount, Values: true}
		if size >= 0 {
			q.Limit = size + 1
		}
		if part.IndexName != nil {
			for _, x := range s.Indexes {
				if x.Name == *part.IndexName {
					q.Index = x.ID
				}
			}
			if q.Index == 0 {
				return errors.New("Could not get index")
			}
		}
		if q.Skip < 0 { // more than there can be
			return nil
		}
		rows, err = h.Find(q)
		return err
	}, func() any {
		more := size >= 0 && len(rows) > size
		if more {
			rows = rows[:size]
		}
		return map[string]any{"objectStoreDataEntries": d.entries(rows), "hasMore": more}
	})
}

// entries tells of records as objects of the page's scripts.
func (d *indexedDB) entries(rows []idb.Row) []any {
	out := []any{}
	w, err := d.s.run.world()
	if err != nil {
		return out
	}
	_ = w.page.ForTools(func(rt *js.Runtime) {
		rt.Do(false, 0, func(ctx context.Context) {
			for _, r := range rows {
				row, err := rt.DatabaseRow(ctx, r.Key, r.Primary, r.Value)
				if err != nil {
					continue
				}
				entry := map[string]any{}
				for i, name := range []string{"key", "primaryKey", "value"} {
					if entry[name], err = w.remote(row[i], shownEntries, withPreview); err != nil {
						break
					}
				}
				if err == nil {
					out = append(out, entry)
				}
			}
		})
	})
	return out
}

func none() any { return nil }

func (d *indexedDB) metadata(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	var n int
	var next float64
	return d.do(c, in, p, false, func(h *idb.Hub, tx int, s *idb.Object) (err error) {
		if n, err = h.Count(tx, s.ID, 0, idb.Range{}); err == nil {
			next, err = h.Generator(tx, s.ID)
		}
		if err != nil {
			return errors.New("Failed to get meta data of object store.")
		}
		return nil
	}, func() any { return map[string]any{"entriesCount": n, "keyGeneratorValue": next} })
}

func (d *indexedDB) delete(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	return nil, p.DropDatabase(in.DatabaseName)
}

func (d *indexedDB) clear(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	return d.do(c, in, p, true, func(h *idb.Hub, tx int, s *idb.Object) error { return h.Remove(tx, s.ID, idb.Range{}) }, none)
}

func (d *indexedDB) deleteEntries(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	r, ok := in.KeyRange.keys()
	if !ok {
		return nil, errors.New("Can not parse key range")
	}
	return d.do(c, in, p, true, func(h *idb.Hub, tx int, s *idb.Object) error {
		if h.Remove(tx, s.ID, r) != nil {
			return errors.New("Failed to delete specified entries")
		}
		return nil
	}, none)
}

type shownKeyRange struct {
	Lower     *shownKey `json:"lower"`
	Upper     *shownKey `json:"upper"`
	LowerOpen bool      `json:"lowerOpen"`
	UpperOpen bool      `json:"upperOpen"`
}

type shownKey struct {
	Type   string          `json:"type"`
	Number *float64        `json:"number"`
	String json.RawMessage `json:"string"`
	Date   *float64        `json:"date"`
	Array  []shownKey      `json:"array"`
}

// keys is r as the databases have it, if it is one.
func (r *shownKeyRange) keys() (out idb.Range, ok bool) {
	if r == nil || r.Lower == nil && r.Upper == nil {
		return out, false
	}
	out.LowerOpen, out.UpperOpen = r.LowerOpen, r.UpperOpen
	if r.Lower != nil {
		if out.Lower, ok = r.Lower.key(); !ok {
			return out, false
		}
	}
	if r.Upper != nil {
		if out.Upper, ok = r.Upper.key(); !ok {
			return out, false
		}
	}
	return out, true
}

func (k *shownKey) key() (string, bool) {
	switch {
	case k.Type == "number" && k.Number != nil:
		return idb.NumberKey(*k.Number), true
	case k.Type == "date" && k.Date != nil:
		return idb.DateKey(*k.Date), true
	case k.Type == "string" && k.String != nil:
		units, ok := unitsOf(k.String)
		return idb.StringKey(units), ok
	case k.Type == "array":
		var l []string
		for i := range k.Array {
			s, ok := k.Array[i].key()
			if !ok {
				return "", false
			}
			l = append(l, s)
		}
		return idb.ArrayKey(l), true
	}
	return "", false
}

// unitsOf is the UTF-16 of a string in JSON, also where it has halves of pairs.
func unitsOf(raw json.RawMessage) ([]uint16, bool) {
	s := string(raw)
	if len(s) < 2 || s[0] != '"' {
		return nil, false
	}
	var out []uint16
	for s = s[1 : len(s)-1]; s != ""; {
		if strings.HasPrefix(s, `\u`) && len(s) >= 6 {
			if n, err := strconv.ParseUint(s[2:6], 16, 16); err == nil {
				out, s = append(out, uint16(n)), s[6:]
				continue
			}
		}
		if s[0] == '\\' && len(s) > 1 {
			var one string
			if json.Unmarshal([]byte(`"`+s[:2]+`"`), &one) != nil {
				return nil, false
			}
			out, s = append(out, utf16.Encode([]rune(one))...), s[2:]
			continue
		}
		r, n := utf8.DecodeRuneInString(s)
		out, s = utf16.AppendRune(out, r), s[n:]
	}
	return out, true
}
