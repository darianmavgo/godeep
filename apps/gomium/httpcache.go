package gomium

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

// The HTTP cache on disk: the files that pages are made of are kept in
// godeep.db's hash table (settings.HashCache), the way Chromium keeps them in
// its disk cache. What is kept, and how long it is used without asking, is
// pkg/web/fetch's (kept.go). Least recently used goes first past MaxBytes, down
// to 95% of it; an entry over an eighth of MaxBytes isn't kept.

// CacheConfig is gomium's cache setting, kept in godeep.db as
// settings.ForPackage[CacheConfig](st, ConfigPackage), key "cache".
type CacheConfig struct {
	MaxBytes int64 `json:"max_bytes"` // evict least recently used past this; 0: the mode's cache.megabytes (less on a FAT volume: settings.Store.MaxCacheFile)
}

// ConfigPackage is the import path gomium's settings are kept under.
const ConfigPackage = "godeep/apps/gomium"

// KeyPrefix keeps the answers apart from what else is in the hash table.
const KeyPrefix = "http "

// diskGzipMagic marks gzip-compressed bodies stored in godeep.db's hash table.
// Storing the tag on the body rather than in meta keeps 304 SetMeta updates
// lossless and lets existing uncompressed entries read without migration.
var diskGzipMagic = []byte{0x00, 'G', 'D', 'Z'}

const diskGzipMinBytes = 1024

type diskCache struct{ f *settings.HashFile }

func (d diskCache) Get(ctx context.Context, key string) (meta, body []byte, ok bool) {
	e, ok := d.f.Get(ctx, KeyPrefix+key)
	if !ok {
		return nil, nil, false
	}
	if bytes.HasPrefix(e.Value, diskGzipMagic) {
		body, ok = gunzipBody(e.Value[len(diskGzipMagic):])
		if !ok {
			return nil, nil, false
		}
		return e.Meta, body, true
	}
	return e.Meta, e.Value, true
}

func (d diskCache) Put(key string, meta, body []byte) {
	d.f.Put(KeyPrefix+key, maybeGzipBody(body), meta)
}

func maybeGzipBody(body []byte) []byte {
	hasMagic := bytes.HasPrefix(body, diskGzipMagic)
	if len(body) < diskGzipMinBytes && !hasMagic {
		return body
	}
	var buf bytes.Buffer
	buf.Write(diskGzipMagic)
	w, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return body
	}
	if _, err := w.Write(body); err != nil {
		return body
	}
	if err := w.Close(); err != nil {
		return body
	}
	if !hasMagic && buf.Len() >= len(body) {
		return body
	}
	return buf.Bytes()
}

func gunzipBody(data []byte) ([]byte, bool) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer r.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, false
	}
	return out, true
}

// Forget deletes the answers used since t.
func (d diskCache) Forget(ctx context.Context, t time.Time) error {
	return d.f.Forget(ctx, KeyPrefix, t)
}

func (d diskCache) SetMeta(key string, meta []byte) { d.f.SetMeta(KeyPrefix+key, meta) }

func (d diskCache) Drop(which func(key string) bool) {
	d.f.Drop(func(key string) bool {
		key, ours := strings.CutPrefix(key, KeyPrefix)
		return ours && which(key)
	})
}

// KeepOnDisk has f keep what it fetches in st. start runs a function on a
// goroutine of the process. stop, once f makes no more requests, has the rest
// written; the channel it returns is closed after that.
func KeepOnDisk(f *fetch.Fetcher, st *settings.Store, start func(name string, fn func(context.Context))) (stop func() <-chan struct{}) {
	file := st.Hash().File(func(ctx context.Context) int64 { return cacheBytes(ctx, f, st) })
	start("gomium-cache-read", file.Read)
	start("gomium-cache-write", file.Write)
	f.Keeper, f.Start = diskCache{file}, start
	return func() <-chan struct{} {
		file.Close()
		return file.Done()
	}
}

// cacheBytes is the configured cache size, within what the volume allows.
func cacheBytes(ctx context.Context, f *fetch.Fetcher, st *settings.Store) int64 {
	want := int64(f.Mode().Int("cache.megabytes")) << 20
	if cfg, ok, err := settings.ForPackage[CacheConfig](st, ConfigPackage).Get(ctx, "cache"); err == nil && ok && cfg.MaxBytes > 0 {
		want = cfg.MaxBytes
	}
	want = st.MaxCacheFile(want)
	if _, left, err := st.Room(ctx); err == nil {
		if has, err := st.Hash().Total(ctx); err == nil {
			want = min(want, preferredCache(left+has.Bytes, want))
		}
	}
	return want
}

// preferredCache is how much of the bytes available the cache takes, if it
// would take want of plenty: PreferredCacheSize in Chromium's
// net/disk_cache/cache_util.cc.
func preferredCache(available, want int64) int64 {
	const (
		small  = 80 << 20 // kDefaultCacheSize
		plenty = small * 5 / 2
	)
	var size int64
	switch {
	case available < small*10/8:
		size = available * 8 / 10
	case available < small*10:
		size = small
	case available < small*25:
		size = available / 10
	default:
		size = plenty
	}
	if size < available/5 {
		size = min(size*max(want, plenty)/plenty, available/5)
	}
	return size
}
