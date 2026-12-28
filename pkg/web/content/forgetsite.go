package content

import (
	"context"
	"maps"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
)

// ClearsFor has the answers that f gets delete what their site keeps in b and
// st, if they ask for it with Clear-Site-Data: "storage".
func (b *BroadcastBus) ClearsFor(f *fetch.Fetcher, st *settings.Store) {
	f.OnClearStorage(func(ctx context.Context, origin, partition string) {
		b.forget(context.WithoutCancel(ctx), st, cookies.StorageKey(origin, partition)) // all of it, whoever asked
	})
}

// SiteData are kinds of what a site keeps.
type SiteData uint

const (
	SiteLocalStorage SiteData = 1 << iota
	SiteSessionStorage
	SiteDatabases
	SiteCaches
	SiteFiles
	SiteWorkers

	AllSiteData = 1<<iota - 1
)

// forget deletes all that is kept by a storage key in the profile: localStorage,
// sessionStorage in every tab, indexedDB, caches, private files and service
// workers. It returns when no page can read any of it. A service worker that
// controls a page stays until that page is gone, as after unregister().
func (b *BroadcastBus) forget(ctx context.Context, st *settings.Store, key string) {
	b.forgetThese(ctx, st, key, AllSiteData)
}

// forgetThese is forget for some kinds only.
func (b *BroadcastBus) forgetThese(ctx context.Context, st *settings.Store, key string, what SiteData) {
	if key == "" || key == "null" {
		return
	}
	has := func(kind SiteData) bool { return what&kind != 0 }
	if what == AllSiteData {
		b.endKept(key)
	}
	b.forgetBuckets(ctx, st, key, what)
	if st != nil && has(SiteLocalStorage) {
		_ = st.WebStorageClear(ctx, key)
	}
	b.mu.RLock()
	all := make([]*Page, 0, len(b.pages))
	for p := range b.pages {
		all = append(all, p)
	}
	databases := b.idb
	b.mu.RUnlock()
	for _, local := range []bool{true, false} {
		if local && has(SiteLocalStorage) || !local && has(SiteSessionStorage) {
			defer b.tellStorage(nil, StorageChange{Local: local, Key: SerializedKey(key)})
		}
	}

	var its *Page
	if has(SiteSessionStorage) {
		sessionMu.Lock()
		for _, p := range all {
			delete(p.sessionStorage, key) // the tab's, whatever it shows now
		}
		sessionMu.Unlock()
	}
	for _, p := range all {
		if p.storageKey() != key {
			continue
		}
		its = p
		p.post(func() {
			if has(SiteLocalStorage) {
				clear(p.localStorage)
			}
			if p.Runtime == nil {
				return
			}
			switch {
			case has(SiteLocalStorage) && has(SiteSessionStorage):
				_, _ = p.Runtime.Call("__storageGone")
			case has(SiteLocalStorage):
				_, _ = p.Runtime.Call("__localGone")
			case has(SiteSessionStorage):
				_, _ = p.Runtime.Call("__sessionGone")
			}
		})
	}

	if !has(SiteDatabases) {
	} else if databases != nil {
		_ = databases.Forget(key)
	} else if st != nil {
		saved := st.IDB(ctx)
		if list, err := saved.ListIDB(key); err == nil {
			for name := range list {
				_ = saved.DeleteIDB(key, name)
			}
		}
	}

	h := b.serviceWorkers()
	if has(SiteFiles) {
		h.files.forgetSite(ctx, st, key)
	}
	if !has(SiteCaches) && !has(SiteWorkers) {
		return
	}
	h.mu.Lock()
	h.open(ctx, st, key)
	for id, c := range h.caches {
		if c.origin == key && !c.gone && has(SiteCaches) {
			c.gone = true
			defer b.sites.changed(SiteChange{What: SiteCacheList, Key: key})
			c.remove(h, c.ids()) // also for those who have it open
			if len(c.users) == 0 {
				h.dropCache(id)
			} else {
				h.later(func(t *settings.WebWorkerTx) { t.HideCache(int64(id)) })
			}
		}
	}
	var ended, idle []*swReg
	for _, r := range h.regs {
		if r.origin == key && !r.gone && has(SiteWorkers) {
			r.gone, r.saved = true, ""
			h.informOfReg(r)
			h.later(func(t *settings.WebWorkerTx) { t.PutWorker(siteOf(key), r.scope, "") })
			ended = append(ended, r)
			if !h.used(r.active) {
				idle = append(idle, r)
			}
		}
	}
	if has(SiteCaches) && has(SiteWorkers) {
		h.later(func(t *settings.WebWorkerTx) { t.Forget(siteOf(key)) })
	}
	h.mu.Unlock()
	h.save()
	for _, r := range ended {
		r.cookies.end()
	}
	for _, r := range idle {
		if its != nil {
			its.spawn(func(context.Context) { h.clear(r) })
		} else {
			h.clear(r)
		}
	}
}

func (c *swCache) ids() []int {
	out := make([]int, len(c.entries))
	for i, e := range c.entries {
		out[i] = e.id
	}
	return out
}

// forgetSite deletes the files of an origin, open ones too.
func (h *fileHub) forgetSite(ctx context.Context, st *settings.Store, origin string) {
	h.mu.Lock()
	s := h.sites[origin]
	h.mu.Unlock()
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.locks = nil
		_ = s.remove("", true)
		for at := range maps.Clone(s.files) { // what is apart, and the buckets
			if parentOf(at) == "/" {
				_ = s.remove(at, true)
			}
		}
		return
	}
	if st == nil {
		return
	}
	list, err := st.WebFiles(ctx, origin)
	if err != nil || len(list) == 0 {
		return
	}
	gone := make([]string, len(list))
	for i, f := range list {
		gone[i] = f.Path
	}
	_ = st.SaveWebFiles(ctx, origin, gone, nil)
}

// ForgetSite deletes what one site keeps in the profile, embedded in others too.
func (b *BroadcastBus) ForgetSite(ctx context.Context, st *settings.Store, origin string) error {
	keys := map[string]bool{origin: true}
	var err error
	if st != nil {
		var list []string
		list, err = st.WebOrigins(ctx, time.Time{})
		for _, o := range list {
			keys[o] = keys[o] || settings.WebWorkerSiteOf(o).Origin == origin
		}
	}
	b.mu.RLock()
	for p := range b.pages {
		if o := p.storageKey(); settings.WebWorkerSiteOf(o).Origin == origin {
			keys[o] = true
		}
	}
	b.mu.RUnlock()
	for o, its := range keys {
		if its {
			b.forget(ctx, st, o)
		}
	}
	return err
}

// Forget deletes what sites keep in the profile, for those that changed it since
// t, or with the zero time for all; and sessionStorage in every tab, whenever it
// was written, as Chromium does.
func (b *BroadcastBus) Forget(ctx context.Context, st *settings.Store, t time.Time) error {
	sites := map[string]bool{}
	var err error
	if st != nil {
		var list []string
		list, err = st.WebOrigins(ctx, t)
		for _, o := range list {
			sites[o] = true
		}
		if t.IsZero() { // those with empty buckets
			kept, _ := bucketsIn(st).Map(ctx)
			for o := range kept {
				sites[o] = true
			}
		}
	}
	b.mu.RLock()
	all := make([]*Page, 0, len(b.pages))
	for p := range b.pages {
		all = append(all, p)
		if t.IsZero() || st == nil {
			sites[p.storageKey()] = true
		}
	}
	b.mu.RUnlock()
	for o := range sites {
		b.forget(ctx, st, o)
	}
	sessionMu.Lock()
	for _, p := range all {
		clear(p.sessionStorage)
	}
	sessionMu.Unlock()
	for _, p := range all {
		p.post(func() {
			if p.Runtime != nil {
				_, _ = p.Runtime.Call("__sessionGone")
			}
		})
	}
	if st == nil || err != nil {
		return err
	}
	return st.WebOriginsForget(ctx, t)
}
