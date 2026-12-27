package content

import (
	"context"
	"encoding/json"
	"hash/maphash"
)

// What navigator.storage.estimate says that a site keeps: the bytes of its data,
// where Chromium counts the files that have it.

// padding is the most that an answer counts of which a page may not know the size.
const padding = 14431 << 10 // kPaddingRange, storage/common/quota/padding_key.cc

var paddingSeed = maphash.MakeSeed()

// counted is the size of e that its site may know. An answer of another site
// that scripts can't read has a made up one, which says nothing of the real.
func (e *cacheEntry) counted() int {
	var m struct {
		R struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"r"`
	}
	if _ = json.Unmarshal([]byte(e.meta), &m); m.R.Type != "opaque" {
		return e.size
	}
	return int(maphash.String(paddingSeed, m.R.URL+" "+e.url) % padding)
}

// SiteUsage are the bytes that a site keeps, by the members of StorageUsageDetails.
type SiteUsage struct {
	Caches  int64 `json:"caches,omitempty"`
	Files   int64 `json:"fileSystem,omitempty"`
	IDB     int64 `json:"indexedDB,omitempty"`
	Workers int64 `json:"serviceWorkerRegistrations,omitempty"`
}

// storageUsage is what p's site keeps, as JSON, or nothing if it can't have any.
func (p *Page) storageUsage() string {
	if p.StorageKey() == "" {
		return ""
	}
	return jsonOf(p.SiteUsage(p.StorageKey()))
}

// SiteUsage is what a site keeps in p's profile, by its storage key as Chromium writes it.
func (p *Page) SiteUsage(key string) (u SiteUsage) {
	key = OwnKey(key)
	u = p.usageOf(key)
	for _, b := range p.SiteBuckets(SerializedKey(key)) {
		in := p.usageOf(inBucket(key, b.Name))
		u.IDB += in.IDB
		u.Caches += in.Caches
	}
	return u
}

// usageOf is what there is by a storage key of ours.
func (p *Page) usageOf(key string) (u SiteUsage) {
	h := p.swHub()
	h.mu.Lock()
	if _, name := cutBucket(key); name != "" {
		h.open(p.ctxOrBG(), p.store, key) // else the site's pages have done it
	}
	for _, c := range h.caches {
		if c.origin == key && !c.gone {
			for _, e := range c.entries {
				u.Caches += int64(e.counted())
			}
		}
	}
	for _, r := range h.regs {
		if r.origin != key || r.gone {
			continue
		}
		for _, v := range []*swVersion{r.installing, r.waiting, r.active} {
			if v == nil {
				continue
			}
			u.Workers += int64(len(v.source))
			for _, s := range v.imports {
				u.Workers += int64(len(s))
			}
		}
	}
	h.mu.Unlock()
	if s, err := h.files.siteOf(p, key); err == nil {
		s.mu.Lock()
		for _, f := range s.files {
			u.Files += f.size
		}
		s.mu.Unlock()
	}
	u.IDB = p.idbHub().Usage(key)
	return u
}

// SiteQuota is how much a site may keep, and whether SetSiteQuota says so.
func (p *Page) SiteQuota(key string) (n int64, set bool) {
	d := &p.swHub().files.disk
	_, set = d.override(OwnKey(key))
	return d.quota(p.ctxOrBG(), p.store, OwnKey(key), "", maxSiteFiles), set
}

// SetSiteQuota makes n the most that a site may keep, by its storage key as Chromium writes
// it. With less than 0 it is what the disk allows again.
func (p *Page) SetSiteQuota(key string, n int64) { p.swHub().files.disk.setOverride(OwnKey(key), n) }

// ClearSite deletes what a site keeps in p's profile, by its storage key as Chromium writes it.
func (p *Page) ClearSite(key string, what SiteData) {
	p.swHub() // which makes the bus if there is none
	p.broadcast.forgetThese(context.WithoutCancel(p.ctxOrBG()), p.store, OwnKey(key), what)
}
