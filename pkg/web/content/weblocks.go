package content

import (
	"fmt"
	"slices"
	"sync"
)

// Web Locks: the pages and workers of an origin take turns by them. The script
// side is prelude/46_live.js.

type webLock struct {
	page               *Page
	id                 int // of page
	origin, name, mode string
	client             string
}

type lockHub struct {
	mu            sync.Mutex
	held, waiting []*webLock // in order
}

// free reports whether l may be had. It is called with mu held.
func (h *lockHub) free(l *webLock) bool {
	return !slices.ContainsFunc(h.held, func(o *webLock) bool {
		return o.origin == l.origin && o.name == l.name && (o.mode != "shared" || l.mode != "shared")
	})
}

func (l *webLock) tell(fn string, args ...any) {
	l.page.post(func() { _, _ = l.page.Runtime.Call(fn, append([]any{l.id}, args...)...) })
}

// pump gives the locks of a name to those whose turn it is.
func (h *lockHub) pump(origin, name string) {
	blocked := false
	h.waiting = slices.DeleteFunc(h.waiting, func(l *webLock) bool {
		if blocked || l.origin != origin || l.name != name {
			return false
		}
		if blocked = !h.free(l); blocked {
			return false
		}
		h.held = append(h.held, l)
		l.tell("__lockGot", true)
		return true
	})
}

// has reports whether p has a lock or waits for one.
func (h *lockHub) has(p *Page) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	of := func(l *webLock) bool { return l.page == p }
	return slices.ContainsFunc(h.held, of) || slices.ContainsFunc(h.waiting, of)
}

// leave gives up all that p has or waits for.
func (h *lockHub) leave(p *Page) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var had []*webLock
	drop := func(l *webLock) bool {
		if l.page == p {
			had = append(had, l)
		}
		return l.page == p
	}
	h.held = slices.DeleteFunc(h.held, drop)
	h.waiting = slices.DeleteFunc(h.waiting, drop)
	for _, l := range had {
		h.pump(l.origin, l.name)
	}
}

// lockHost is what scripts ask about locks.
func (p *Page) lockHost(a []any) any {
	if len(a) == 0 || p.storageKey() == "" || p.opaque {
		return nil
	}
	sw := p.swHub()
	sw.mu.Lock()
	client := ""
	if c := sw.clients[p]; c != nil {
		client = c.id
	}
	sw.mu.Unlock()
	h := &sw.locks
	h.mu.Lock()
	defer h.mu.Unlock()
	switch a[0] {
	case "may":
		return true
	case "ask": // id, name, mode, how
		if len(a) < 5 {
			return nil
		}
		l := &webLock{page: p, id: toIntAny(a[1]), origin: p.storageKey(), name: fmt.Sprint(a[2]), mode: fmt.Sprint(a[3]), client: client}
		same := func(o *webLock) bool { return o.origin == l.origin && o.name == l.name }
		switch a[4] {
		case "steal":
			h.held = slices.DeleteFunc(h.held, func(o *webLock) bool {
				if same(o) {
					o.tell("__lockLost")
				}
				return same(o)
			})
			h.held = append(h.held, l)
			l.tell("__lockGot", true)
			return nil
		case "ifAvailable":
			if !h.free(l) || slices.ContainsFunc(h.waiting, same) {
				l.tell("__lockGot", false)
				return nil
			}
		}
		h.waiting = append(h.waiting, l)
		h.pump(l.origin, l.name)
	case "done", "drop": // id
		if len(a) < 2 {
			return nil
		}
		list := &h.held
		if a[0] == "drop" {
			list = &h.waiting
		}
		id := toIntAny(a[1])
		i := slices.IndexFunc(*list, func(l *webLock) bool { return l.page == p && l.id == id })
		if i < 0 {
			return false
		}
		l := (*list)[i]
		*list = slices.Delete(*list, i, i+1)
		h.pump(l.origin, l.name)
		return true
	case "list":
		view := func(list []*webLock) []map[string]string {
			out := []map[string]string{}
			for _, l := range list {
				if l.origin == p.storageKey() {
					out = append(out, map[string]string{"name": l.name, "mode": l.mode, "clientId": l.client})
				}
			}
			return out
		}
		return jsonOf(map[string]any{"held": view(h.held), "pending": view(h.waiting)})
	}
	return nil
}
