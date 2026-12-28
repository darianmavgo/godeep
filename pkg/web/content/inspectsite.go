package content

import (
	"slices"
	"sync"
)

// What the developer tools are told of databases and caches.

// SiteEvent is what has happened to a site.
type SiteEvent int

const (
	SiteBucketMade    SiteEvent = iota // it has begun to keep something
	SiteDatabaseList                   // a database is there, gone or of another size
	SiteDatabaseStore                  // the entries of a store have changed
	SiteCacheList                      // a cache is there or gone
	SiteCacheEntries                   // the entries of a cache have changed
	SiteBucketGone                     // a bucket has been deleted
)

// SiteChange says what has become of what a site keeps.
type SiteChange struct {
	What            SiteEvent
	Key             string // of the site, as Chromium writes it
	Bucket          int
	Info            BucketInfo // of SiteBucketMade
	Database, Store string
	Cache           string
}

// siteWatch has the numbers of the buckets, of which each site has one without a name, and
// who wants to know of changes.
type siteWatch struct {
	saving  sync.Mutex
	mu      sync.Mutex
	buckets map[string]int           // those without a name
	named   map[string][]*siteBucket // the others of a site, once it was looked for them
	last    int
	tell    []*func(SiteChange)
}

// use notes that a site keeps something, and gives the number of its bucket.
func (w *siteWatch) use(key string) int {
	w.mu.Lock()
	if site, name := cutBucket(key); name != "" {
		defer w.mu.Unlock()
		for _, b := range w.named[site] {
			if b.Name == name {
				return b.id
			}
		}
		return 0
	}
	id, tell := w.buckets[key], w.tell
	made := id == 0
	if made {
		if w.buckets == nil {
			w.buckets = map[string]int{}
		}
		w.last++
		id = w.last
		w.buckets[key] = id
	}
	w.mu.Unlock()
	if made {
		for _, t := range tell {
			(*t)(SiteChange{What: SiteBucketMade, Key: SerializedKey(key), Bucket: id, Info: BucketInfo{ID: id}})
		}
	}
	return id
}

// changed tells of c, whose Key is one of ours.
func (w *siteWatch) changed(c SiteChange) {
	c.Bucket = w.use(c.Key)
	c.Key = SerializedKey(c.Key)
	w.mu.Lock()
	tell := w.tell
	w.mu.Unlock()
	for _, t := range tell {
		(*t)(c)
	}
}

// WatchSites has tell called for each change in p's profile until stop is called. tell may
// be called on any goroutine, must return at once and may not ask p anything.
func (p *Page) WatchSites(tell func(SiteChange)) (stop func()) {
	p.swHub() // which makes the bus if there is none
	w, t := &p.broadcast.sites, &tell
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tell = append(slices.Clone(w.tell), t)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.tell = slices.DeleteFunc(slices.Clone(w.tell), func(o *func(SiteChange)) bool { return o == t })
	}
}

// SiteBucket is the number of the bucket in which a site keeps databases, caches, files
// and service workers, by its storage key as Chromium writes it, or 0 if it has none.
func (p *Page) SiteBucket(key string) int {
	key = OwnKey(key)
	h := p.swHub()
	w := &p.broadcast.sites
	w.mu.Lock()
	id := w.buckets[key]
	w.mu.Unlock()
	if id != 0 {
		return id
	}
	h.mu.Lock()
	has := slices.ContainsFunc(h.regs, func(r *swReg) bool { return r.origin == key && !r.gone })
	for _, c := range h.caches {
		has = has || c.origin == key && !c.gone
	}
	h.mu.Unlock()
	if list, err := p.idbHub().List(key); err == nil && len(list) > 0 {
		has = true
	}
	if s, err := h.files.siteOf(p, key); err == nil {
		s.mu.Lock()
		has = has || len(s.files) > 0
		s.mu.Unlock()
	}
	if !has {
		return 0
	}
	return w.use(key)
}
