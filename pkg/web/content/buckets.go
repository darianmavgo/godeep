package content

import (
	"context"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// Storage buckets: what a site keeps apart from the rest, by a name, with databases,
// caches and files of its own (navigator.storageBuckets; content/browser/buckets).
// The script side is prelude/50_buckets.js.
//
// The databases and caches of a bucket are by the storage key of its site with the name
// behind it, its files below "/bucket:name" of the site's.

// siteBucket is a bucket as godeep.db has it.
type siteBucket struct {
	Name      string  `json:"name"`
	Expires   float64 `json:"expires,omitempty"` // milliseconds since 1970, 0 for never
	Quota     int64   `json:"quota,omitempty"`   // 0 if the site gave none
	Persisted bool    `json:"persisted,omitempty"`

	id int
}

// typicalBucket is how much Chromium takes a bucket to need, which limits how many a site
// may have (kTypicalBucketUsage).
const typicalBucket = 20 << 20

// bucketsIn has the buckets by the storage key of their site.
func bucketsIn(st *settings.Store) settings.Table[[]siteBucket] {
	return settings.ForPackage[[]siteBucket](st, "godeep/pkg/web/content/buckets")
}

// inBucket is the storage key of a bucket of the site with that key.
func inBucket(key, name string) string {
	if name == "" {
		return key
	}
	if !strings.Contains(key, "^") {
		key += "^"
	}
	return key + "^" + name
}

// cutBucket is the reverse of inBucket.
func cutBucket(key string) (site, name string) {
	l := strings.SplitN(key, "^", 3)
	if len(l) < 3 {
		return key, ""
	}
	if l[1] == "" {
		return l[0], l[2]
	}
	return l[0] + "^" + l[1], l[2]
}

func siteOnly(key string) string { site, _ := cutBucket(key); return site }

func bucketRoot(name string) string { return "/bucket:" + name }

// placeKey is by what p's scripts keep something now: storageKey, or that of a bucket.
func (p *Page) placeKey() string { return inBucket(p.storageKey(), p.bucket) }

// EnterBucket has what follows work with a bucket of p's site in place of what has no name,
// until LeaveBucket. It reports whether there is one. Only the goroutine that has p may call it.
func (p *Page) EnterBucket(name string) bool {
	if name != "" {
		if _, ok := p.bucketNamed(name); !ok {
			return false
		}
		h := p.swHub()
		h.mu.Lock()
		h.open(p.ctxOrBG(), p.store, inBucket(p.storageKey(), name)) // its caches
		h.mu.Unlock()
	}
	p.bucket = name
	return true
}

func (p *Page) LeaveBucket() { p.bucket = "" }

// SiteFile is a file or a directory that a site has.
type SiteFile struct {
	Name     string
	Dir      bool
	Modified int64 // milliseconds since 1970
	Size     int64
}

// SiteFolder is what is in a directory of p's site or bucket, by the names from the root on.
func (p *Page) SiteFolder(names []string) ([]SiteFile, error) {
	s, err := p.swHub().files.site(p)
	if err != nil {
		return nil, err
	}
	at := strings.Join(names, "/")
	if p.bucket != "" {
		at = strings.TrimSuffix(bucketRoot(p.bucket)+"/"+at, "/")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.at(at, true); err != nil && (len(names) > 0 || p.bucket == "") {
		return nil, err
	}
	l := []SiteFile{}
	for full, f := range s.files {
		if full != at && parentOf(full) == at {
			l = append(l, SiteFile{path.Base(full), f.dir, f.modified, f.size})
		}
	}
	slices.SortFunc(l, func(a, b SiteFile) int { return strings.Compare(b.Name, a.Name) }) // the last first
	return l, nil
}

// list gives the buckets of a site. It is called with w.mu held, and what it gives is
// changed only then.
func (w *siteWatch) list(ctx context.Context, st *settings.Store, key string) []*siteBucket {
	l, ok := w.named[key]
	if !ok {
		if st != nil {
			kept, _, _ := bucketsIn(st).Get(ctx, key)
			for _, b := range kept {
				w.last++
				b.id = w.last
				l = append(l, &b)
			}
		}
		if w.named == nil {
			w.named = map[string][]*siteBucket{}
		}
		w.named[key] = l
	}
	return l
}

// keepBuckets writes the buckets of a site.
func (w *siteWatch) keepBuckets(ctx context.Context, st *settings.Store, key string) {
	if st == nil {
		return
	}
	w.saving.Lock()
	defer w.saving.Unlock()
	w.mu.Lock()
	var l []siteBucket
	for _, b := range w.named[key] {
		l = append(l, *b)
	}
	w.mu.Unlock()
	if len(l) == 0 {
		_ = bucketsIn(st).Delete(ctx, key)
		return
	}
	_ = bucketsIn(st).Put(ctx, key, l)
}

func (b *siteBucket) over() bool { return b.Expires != 0 && b.Expires <= nowMs() }

func nowMs() float64 { return float64(time.Now().UnixMicro()) / 1000 }

// tellBucket tells that a bucket is there, or has been asked for again.
func (w *siteWatch) tellBucket(key string, b siteBucket) {
	w.mu.Lock()
	tell := w.tell
	w.mu.Unlock()
	for _, t := range tell {
		(*t)(SiteChange{What: SiteBucketMade, Key: SerializedKey(key), Bucket: b.id, Info: b.shown()})
	}
}

// BucketInfo is a storage bucket. The one that every site has is without a name.
type BucketInfo struct {
	ID        int
	Name      string
	Expires   float64 // milliseconds since 1970, 0 for never
	Quota     int64
	Persisted bool
}

func (b siteBucket) shown() BucketInfo {
	return BucketInfo{b.id, b.Name, b.Expires, b.Quota, b.Persisted}
}

// SiteBuckets are the buckets of a site that have a name, by its storage key as Chromium
// writes it.
func (p *Page) SiteBuckets(key string) (l []BucketInfo) {
	p.swHub() // which makes the bus if there is none
	w := &p.broadcast.sites
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range w.list(p.ctxOrBG(), p.store, OwnKey(key)) {
		l = append(l, b.shown())
	}
	return l
}

func (p *Page) bucketNamed(name string) (b siteBucket, ok bool) {
	p.swHub()
	w := &p.broadcast.sites
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range w.list(p.ctxOrBG(), p.store, p.storageKey()) {
		if b.Name == name {
			return *b, true
		}
	}
	return b, false
}

// DropBucket deletes a bucket of a site with all that is in it, by the site's storage key as
// Chromium writes it.
func (p *Page) DropBucket(key, name string) {
	h := p.swHub()
	b, ctx := p.broadcast, context.WithoutCancel(p.ctxOrBG())
	key = OwnKey(key)
	w := &b.sites
	w.mu.Lock()
	id := 0
	l := w.list(ctx, p.store, key)
	if i := slices.IndexFunc(l, func(b *siteBucket) bool { return b.Name == name }); i >= 0 {
		id = l[i].id
		w.named[key] = slices.Delete(slices.Clone(l), i, i+1)
	}
	tell := w.tell
	w.mu.Unlock()
	if id == 0 {
		return
	}
	w.keepBuckets(ctx, p.store, key)
	b.forgetThese(ctx, p.store, inBucket(key, name), SiteDatabases|SiteCaches)
	if s, err := h.files.siteOf(p, key); err == nil {
		s.empty(bucketRoot(name))
	}
	for _, t := range tell {
		(*t)(SiteChange{What: SiteBucketGone, Key: SerializedKey(key), Bucket: id})
	}
}

// empty deletes at and all in it, also what is open.
func (s *siteFiles) empty(at string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.locks = slices.DeleteFunc(s.locks, func(l fileLock) bool { return under(l.path, at) })
	_ = s.remove(at, true)
}

// forgetBuckets is forgetThese for the buckets of a site. They end if all is to go.
func (b *BroadcastBus) forgetBuckets(ctx context.Context, st *settings.Store, key string, what SiteData) {
	const all = SiteDatabases | SiteCaches | SiteFiles
	if what &= all; what == 0 {
		return
	}
	if _, name := cutBucket(key); name != "" {
		return
	}
	w := &b.sites
	w.mu.Lock()
	l, tell := w.list(ctx, st, key), w.tell
	if len(l) > 0 && what == all {
		w.named[key] = nil
	}
	w.mu.Unlock()
	if len(l) == 0 {
		return
	}
	if what != all {
		tell = nil
	}
	w.keepBuckets(ctx, st, key)
	for _, o := range l {
		b.forgetThese(ctx, st, inBucket(key, o.Name), what&^SiteFiles)
		for _, t := range tell {
			(*t)(SiteChange{What: SiteBucketGone, Key: SerializedKey(key), Bucket: o.id})
		}
	}
}

// scriptInBucket is a host call that a script makes on a bucket: its name, and the call.
func (p *Page) scriptInBucket(a []any) (any, error) {
	if len(a) < 2 {
		return nil, nil
	}
	name, _ := a[0].(string)
	if !p.EnterBucket(name) {
		if a[1] == "idb" || a[1] == "files" {
			return "!UnknownError:Internal error.", nil
		}
		return nil, nil
	}
	defer p.LeaveBucket()
	return p.hostCall(a[1:])
}

// bucketHost is what scripts ask about buckets. An error is a string that begins with "!".
func (p *Page) bucketHost(a []any) any {
	if len(a) == 0 || p.storageKey() == "" || p.opaque {
		return nil
	}
	str := func(i int) string {
		if i < len(a) {
			if s, ok := a[i].(string); ok {
				return s
			}
		}
		return ""
	}
	h := p.swHub()
	w, key, ctx := &p.broadcast.sites, p.storageKey(), context.WithoutCancel(p.ctxOrBG())
	granted := func() bool {
		return p.sitePermissionState(DurableStorage, "site_permission.durable-storage") == "granted"
	}
	switch a[0] {
	case "may":
		return true
	case "keys":
		w.mu.Lock()
		l := slices.Clone(w.list(ctx, p.store, key))
		w.mu.Unlock()
		names := []string{}
		for _, b := range l {
			if b.over() {
				p.DropBucket(SerializedKey(key), b.Name)
				continue
			}
			names = append(names, b.Name)
		}
		slices.Sort(names)
		return jsonOf(names)
	case "drop": // name
		p.DropBucket(SerializedKey(key), str(1))
		return nil
	case "open": // name, persisted, quota, expires; null for what isn't said
		want := siteBucket{Name: str(1)}
		if len(a) > 3 && a[3] != nil {
			want.Quota = int64(min(toFloatAny(a[3]), math.MaxInt64/2))
		}
		if len(a) > 4 && a[4] != nil {
			if want.Expires = math.Floor(toFloatAny(a[4])*1000) / 1000; want.Expires <= nowMs() {
				return "!expired"
			}
		}
		if b, ok := p.bucketNamed(want.Name); ok && b.over() {
			p.DropBucket(SerializedKey(key), want.Name)
		}
		most := max(1, h.files.disk.quota(ctx, p.store, key, "", maxSiteFiles)/typicalBucket)
		w.mu.Lock()
		l := w.list(ctx, p.store, key)
		i := slices.IndexFunc(l, func(b *siteBucket) bool { return b.Name == want.Name })
		var b *siteBucket
		if i < 0 {
			if int64(len(l)) >= most {
				w.mu.Unlock()
				return "!many"
			}
			w.last++
			want.id = w.last
			b = &want
			w.named[key] = append(slices.Clone(l), b)
		} else if b = l[i]; want.Expires != 0 {
			b.Expires = want.Expires
		}
		if len(a) > 2 && a[2] != nil && granted() {
			b.Persisted = a[2] == true
		}
		now := *b
		w.mu.Unlock()
		w.keepBuckets(ctx, p.store, key)
		w.tellBucket(key, now)
		return float64(now.id)
	}
	// The others are of a bucket that has been opened: its number.
	id := 0
	if len(a) > 1 {
		id = toIntAny(a[1])
	}
	w.mu.Lock()
	l := w.list(ctx, p.store, key)
	i := slices.IndexFunc(l, func(b *siteBucket) bool { return b.id == id })
	if i < 0 {
		w.mu.Unlock()
		return "!gone"
	}
	b := l[i]
	changed := false
	switch a[0] {
	case "persist":
		if !b.Persisted && granted() {
			b.Persisted, changed = true, true
		}
	case "expire":
		if len(a) > 2 {
			b.Expires, changed = math.Floor(toFloatAny(a[2])*1000)/1000, true
		}
	}
	now := *b
	w.mu.Unlock()
	if changed {
		w.keepBuckets(ctx, p.store, key)
		w.tellBucket(key, now)
	}
	switch a[0] {
	case "persist", "persisted":
		return now.Persisted
	case "expires":
		if now.Expires == 0 {
			return nil
		}
		return now.Expires
	case "estimate": // [the bytes that it has, that it may have]
		quota := now.Quota
		if most := h.files.disk.quota(ctx, p.store, key, "", maxSiteFiles); quota == 0 || quota > most {
			quota = most
		}
		return jsonOf([]int64{p.bucketUsage(key, now.Name), quota})
	}
	return nil
}

// bucketUsage are the bytes that a bucket has.
func (p *Page) bucketUsage(key, name string) int64 {
	u := p.usageOf(inBucket(key, name))
	n := u.IDB + u.Caches
	if s, err := p.swHub().files.siteOf(p, key); err == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		for at, f := range s.files {
			if under(at, bucketRoot(name)) {
				n += f.size
			}
		}
	}
	return n
}
