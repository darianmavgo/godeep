package content

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"godeep/pkg/web/cookies"
	"github.com/darianmavgo/gomium/web/dom"
)

// What the developer tools read and change of localStorage and sessionStorage.

// Tree is p and the pages in its frames, and in theirs. Only the goroutine that
// has p may call it.
func (p *Page) Tree() []*Page {
	out := []*Page{p}
	p.eachFrame(func(_ *dom.Node, f *Page) { out = append(out, f.Tree()...) })
	return out
}

// CookieJar is where p's cookies are, or nil.
func (p *Page) CookieJar() *cookies.CookieJar {
	if p.fetcher == nil {
		return nil
	}
	return p.fetcher.Cookies
}

// PartitionOf is the partition of requests that p, the page of a tab, makes to u.
func (p *Page) PartitionOf(u *url.URL) string { return p.partition(u) }

// StorageKey is by what p's site keeps things, as Chromium writes it
// (blink::StorageKey::Serialize), or "" if p can't keep any.
func (p *Page) StorageKey() string {
	if p.storageKey() == "" || p.origin == "null" || p.opaque {
		return ""
	}
	return SerializedKey(p.storageKey())
}

// SerializedKey is a storage key of ours as Chromium writes it, and OwnKey the reverse.
func SerializedKey(key string) string {
	key, _ = cutBucket(key)
	origin, top, other := strings.Cut(key, "^")
	switch {
	case !other:
		return origin + "/"
	case top == siteOfOrigin(origin):
		return origin + "/^31" // the same site again below another one
	}
	return origin + "/^0" + top
}

func OwnKey(key string) string {
	origin, rest, other := strings.Cut(key, "/^")
	switch {
	case !other:
		return strings.TrimSuffix(key, "/")
	case rest == "31":
		return origin + "^" + siteOfOrigin(origin)
	}
	return origin + "^" + strings.TrimPrefix(rest, "0")
}

func siteOfOrigin(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return cookies.PartitionKey(u, u, false)
}

// StorageChange is what has become of localStorage or sessionStorage.
type StorageChange struct {
	Local    bool
	Key      string  // of the site, as StorageKey
	Name     *string // nil: all was cleared
	Old, New *string // nil: there was none, there is none now
}

// WatchStorage has tell called for each change that a page of p's profile makes, for
// sessionStorage one of p's tab, until stop is called. tell may be called on any
// goroutine and must return at once.
func (p *Page) WatchStorage(tell func(StorageChange)) (stop func()) {
	b := p.broadcast
	if b == nil {
		return func() {}
	}
	w := &storageWatcher{of: p, tab: p.place.top(), tell: tell}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stores = append(b.stores, w)
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.stores = slices.DeleteFunc(b.stores, func(o *storageWatcher) bool { return o == w })
	}
}

type storageWatcher struct {
	of   *Page
	tab  *tabWindow
	tell func(StorageChange)
}

// storageWatched reports whether anyone wants to know of changes.
func (b *BroadcastBus) storageWatched() bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.stores) > 0
}

// tellStorage tells the watchers of a change that by has made (nil: nobody's page, or all).
func (b *BroadcastBus) tellStorage(by *Page, c StorageChange) {
	if b == nil || c.Name != nil && c.Old == nil && c.New == nil || c.Old != nil && c.New != nil && *c.Old == *c.New {
		return
	}
	b.mu.RLock()
	l := slices.Clone(b.stores)
	b.mu.RUnlock()
	for _, w := range l {
		if c.Local || by == nil || by == w.of || by.place != nil && by.place.top() == w.tab {
			w.tell(c)
		}
	}
}

// wasStored is what name has in p's localStorage or sessionStorage, if anyone wants to know.
func (p *Page) wasStored(local bool, name string) *string {
	if !p.broadcast.storageWatched() {
		return nil
	}
	if local && p.store != nil && p.storageKey() != "" {
		if v, ok, err := p.store.WebStorageGet(p.ctxOrBG(), p.storageKey(), name); err == nil && ok {
			return &v
		}
		return nil
	}
	if v, ok := p.stored(local)[name]; ok {
		return &v
	}
	return nil
}

func (p *Page) stored(local bool) map[string]string {
	if local {
		return p.LocalStorageSnapshot()
	}
	return p.SessionStorageSnapshot()
}

// Stored lists what p's site has in localStorage or sessionStorage, by name.
func (p *Page) Stored(local bool) [][2]string {
	out := [][2]string{}
	for k, v := range p.stored(local) {
		out = append(out, [2]string{k, v})
	}
	slices.SortFunc(out, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return out
}

// Store changes p's localStorage or sessionStorage as a script of another page
// would: op is setItem, with a name and a value, removeItem, with a name, or clear.
func (p *Page) Store(local bool, op string, args ...string) error {
	kind := "session"
	if local {
		kind = "local"
	}
	if p.Runtime == nil {
		return errors.New("the page runs no scripts")
	}
	a := []any{kind, op}
	for _, s := range args {
		a = append(a, s)
	}
	why, err := p.Runtime.Call("__storageDo", a...)
	if err != nil {
		return err
	}
	if s, _ := why.(string); s != "" {
		return errors.New(s)
	}
	return nil
}

func (p *Page) changedStorage(local bool, name, was, now *string) {
	if p.broadcast.storageWatched() {
		p.broadcast.tellStorage(p, StorageChange{Local: local, Key: p.StorageKey(), Name: name, Old: was, New: now})
	}
}

// clearedStorage comes before it is cleared: nobody hears of nothing.
func (p *Page) clearedStorage(local bool) {
	if p.broadcast.storageWatched() && len(p.stored(local)) > 0 {
		p.broadcast.tellStorage(p, StorageChange{Local: local, Key: p.StorageKey()})
	}
}

// OriginOf is the origin in a storage key as Chromium writes it.
func OriginOf(key string) string {
	origin, _, _ := strings.Cut(key, "/^")
	return strings.TrimSuffix(origin, "/")
}
