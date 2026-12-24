package content

import (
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

// storageUsage is what p's site keeps, by the members of StorageUsageDetails, or
// nothing if it can't have any.
func (p *Page) storageUsage() string {
	if p.origin == "" || p.origin == "null" || p.opaque {
		return ""
	}
	var u struct {
		Caches  int   `json:"caches,omitempty"`
		Files   int64 `json:"fileSystem,omitempty"`
		IDB     int64 `json:"indexedDB,omitempty"`
		Workers int   `json:"serviceWorkerRegistrations,omitempty"`
	}
	h := p.swHub()
	h.mu.Lock()
	for _, c := range h.caches {
		if c.origin == p.origin && !c.gone {
			for _, e := range c.entries {
				u.Caches += e.counted()
			}
		}
	}
	for _, r := range h.regs {
		if r.origin != p.origin || r.gone {
			continue
		}
		for _, v := range []*swVersion{r.installing, r.waiting, r.active} {
			if v == nil {
				continue
			}
			u.Workers += len(v.source)
			for _, s := range v.imports {
				u.Workers += len(s)
			}
		}
	}
	h.mu.Unlock()
	if s, err := h.files.site(p); err == nil {
		s.mu.Lock()
		for _, f := range s.files {
			u.Files += f.size
		}
		s.mu.Unlock()
	}
	u.IDB = p.idbHub().Usage(p.origin)
	return jsonOf(u)
}
