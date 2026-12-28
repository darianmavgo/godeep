package content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"godeep/pkg/settings"
)

// What swHub keeps in godeep.db: registrations with their scripts, and caches,
// as Chromium does. The ones of an origin are read when a page of it first
// comes, the bodies in caches when they are asked for. Changes are written soon
// after, many at once, by a page's goroutine; a page that goes writes what is left.

// updateAfter is how long after a page has come its service worker's script is
// looked at for a new version (Chromium's soft update).
const updateAfter = time.Second

// keptReg is a registration in godeep.db.
type keptReg struct {
	Cache         string       `json:"cache"`
	Preload       bool         `json:"preload,omitempty"`
	PreloadHeader string       `json:"preload_header,omitempty"`
	Cookies       []cookieSub  `json:"cookies,omitempty"`
	Waiting       *keptVersion `json:"waiting,omitempty"`
	Active        *keptVersion `json:"active,omitempty"`
	Number        int          `json:"number,omitempty"`
}

type keptVersion struct {
	URL     string            `json:"url"`
	Module  bool              `json:"module,omitempty"`
	Source  string            `json:"source"`
	Header  http.Header       `json:"header,omitempty"`
	Imports map[string]string `json:"imports,omitempty"`
	Fetches bool              `json:"fetches,omitempty"`
	Number  int               `json:"number,omitempty"`
	Got     int64             `json:"got,omitempty"` // when it came, in Unix milliseconds
}

func (v *swVersion) kept() *keptVersion {
	if v == nil {
		return nil
	}
	return &keptVersion{v.url, v.module, v.source, v.header, v.imports, v.fetches, v.num, max(0, v.got.UnixMilli())}
}

// open gives h a store, that of the first page that has one, and reads what
// origin keeps there. It is called with mu held.
func (h *swHub) open(ctx context.Context, st *settings.Store, origin string) (come []*swReg) {
	if h.store == nil && st != nil {
		h.store, h.ctx = st, context.WithoutCancel(ctx) // other pages go on with it
		all, last, _ := st.WebWorkerSites(h.ctx)
		h.numbers, _, _ = swNumbersIn(st).Get(h.ctx, swNumbersKey)
		h.last = max(h.last, int(last), int(time.Now().UnixMicro())) // numbers in the database stay apart
		for _, s := range all {
			h.cached += int(s.Bytes)
		}
	}
	if h.store == nil || origin == "" || h.known[origin] {
		return nil
	}
	if h.known == nil {
		h.known = map[string]bool{}
	}
	h.known[origin] = true
	workers, caches, err := h.store.WebWorkers(h.ctx, siteOf(origin))
	if err != nil || len(workers)+len(caches) == 0 {
		return nil
	}
	for _, w := range workers {
		var k keptReg
		if json.Unmarshal([]byte(w.Data), &k) != nil {
			continue
		}
		h.last++
		reg := &swReg{id: h.last, origin: origin, scope: w.Scope, cache: k.Cache, preload: k.Preload, preloadHeader: k.PreloadHeader, saved: w.Data}
		reg.cookies.subs = k.Cookies
		version := func(k *keptVersion, state string) *swVersion {
			if k == nil {
				return nil
			}
			h.last++
			if k.Imports == nil {
				k.Imports = map[string]string{}
			}
			v := &swVersion{id: h.last, num: k.Number, reg: reg, url: k.URL, module: k.Module, source: k.Source, header: k.Header, imports: k.Imports, fetches: k.Fetches, state: state}
			if k.Got > 0 {
				v.got = time.UnixMilli(k.Got)
			}
			h.numbered(nil, v)
			return v
		}
		reg.waiting, reg.active = version(k.Waiting, "installed"), version(k.Active, "activated")
		reg.num = k.Number
		h.numbered(reg, nil)
		h.regs = append(h.regs, reg)
		come = append(come, reg)
	}
	if h.caches == nil {
		h.caches = map[int]*swCache{}
	}
	for _, c := range caches {
		n := &swCache{origin: origin, name: c.Name, users: map[*Page]bool{}}
		for _, e := range c.Entries {
			n.entries = append(n.entries, &cacheEntry{id: int(e.ID), url: e.URL, meta: e.Meta, size: int(e.Size), saved: true})
		}
		h.caches[int(c.ID)] = n
	}
	h.later(func(t *settings.WebWorkerTx) {
		t.DropHidden(siteOf(origin))
		t.Used(siteOf(origin), time.Now().UnixMilli())
	})
	return come
}

// later notes a change for the database. It is called with mu held.
func (h *swHub) later(change func(*settings.WebWorkerTx)) {
	if h.store == nil {
		return
	}
	h.changes = append(h.changes, change)
	if h.asked {
		return
	}
	for p, c := range h.clients {
		if c.kind == "window" && !p.inbox.closed() {
			h.asked = true
			p.spawn(func(context.Context) { h.save() })
			return
		}
	}
}

// save writes the changes that there are.
func (h *swHub) save() {
	h.saving.Lock()
	defer h.saving.Unlock()
	for {
		h.mu.Lock()
		changes, bodies := h.changes, h.bodies
		h.changes, h.bodies, h.asked = nil, nil, false
		h.mu.Unlock()
		if len(changes) == 0 {
			return
		}
		err := h.store.SaveWebWorkers(h.ctx, func(t *settings.WebWorkerTx) {
			for _, change := range changes {
				change(t)
			}
		})
		if err != nil {
			continue // what there is stays in memory
		}
		h.mu.Lock()
		for _, e := range bodies {
			if !e.gone {
				h.unsaved -= e.size
			}
			e.body, e.saved = "", true
		}
		h.mu.Unlock()
	}
}

// keep saves reg as it is now, if that is another way than before. It is called
// with mu held after each change.
func (h *swHub) keep(reg *swReg) {
	if h.store == nil {
		return
	}
	data := ""
	if k := (keptReg{reg.cache, reg.preload, reg.preloadHeader, reg.cookies.subs, reg.waiting.kept(), reg.active.kept(), reg.num}); !reg.gone && (k.Waiting != nil || k.Active != nil) {
		if a := reg.active; a != nil && a.state != "activated" { // its activate event comes again if this is the end
			if k.Waiting == nil {
				k.Waiting = k.Active
			}
			k.Active = nil
		}
		data = jsonOf(k)
	}
	if data == reg.saved {
		return
	}
	first := reg.saved == ""
	reg.saved = data
	of, scope := siteOf(reg.origin), reg.scope
	h.later(func(t *settings.WebWorkerTx) {
		t.PutWorker(of, scope, data)
		if first {
			t.Used(of, time.Now().UnixMilli())
		}
	})
}

// room makes room for n bytes more of p's site: the sites used longest ago, that have no
// page now, lose their caches, and with them the service workers that count on
// those, as in Chromium. It is called with mu held.
func (h *swHub) room(p *Page, n int) bool {
	if h.unsaved+n > maxCaches {
		return false
	}
	its := n
	for _, c := range h.caches {
		if siteOnly(c.origin) == p.storageKey() { // with its buckets
			for _, e := range c.entries {
				its += e.size
			}
		}
	}
	disk := &h.files.disk
	if int64(its) > disk.quota(h.ctx, h.store, p.storageKey(), p.fetcher.Mode().Get("limits.cache_storage_megabytes"), maxCaches) {
		return false
	}
	fits := func() bool { return (disk.known() || h.cached+n <= maxCaches) && disk.take(h.ctx, h.store, int64(n)) }
	if fits() {
		return true
	}
	if h.store == nil {
		return false
	}
	all, _, err := h.store.WebWorkerSites(h.ctx)
	if err != nil {
		return false
	}
	for _, s := range all {
		if fits() {
			return true
		}
		key := s.Key()
		if s.Bytes == 0 || len(h.audience(siteOnly(key))) > 0 {
			continue
		}
		of := s.WebWorkerSite
		if h.known[key] {
			for id, c := range h.caches {
				if c.origin == key {
					h.forgetCache(id)
				}
			}
			h.regs = slices.DeleteFunc(h.regs, func(r *swReg) bool { return r.origin == key })
		} else {
			h.cached -= int(s.Bytes)
			disk.take(h.ctx, h.store, -s.Bytes)
			if h.known == nil {
				h.known = map[string]bool{}
			}
			h.known[key] = true // it has nothing left to read
		}
		h.later(func(t *settings.WebWorkerTx) { t.Forget(of) })
	}
	return fits()
}

// bodyOf is the body of an entry, in base64.
func (h *swHub) bodyOf(e *cacheEntry) string {
	if !e.saved {
		return e.body
	}
	b, err := h.store.WebCacheBody(h.ctx, int64(e.id))
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

// lookAgain has a page's service worker looked at for a new version, after a while.
func (h *swHub) lookAgain(p *Page, reg *swReg) {
	p = h.host(p)
	p.spawn(func(ctx context.Context) {
		wait := time.NewTimer(updateAfter)
		defer wait.Stop()
		select {
		case <-ctx.Done():
		case <-wait.C:
			if !p.inbox.closed() && !h.isGone(reg) {
				h.update(p, reg, func(any, error) {})
			}
		}
	})
}
