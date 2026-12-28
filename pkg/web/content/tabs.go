package content

import (
	"cmp"
	"slices"
)

// TabInfo is what the developer tools of one tab know of another.
type TabInfo struct {
	ID          string
	URL, Title  string // empty for a tab that has had no page yet
	Goes        bool   // URL is where it goes first: no page is there yet
	Opener      string // the tab whose page opened it, also if its scripts aren't to know that; "": none, or gone
	OpenerFrame string // the frame there that did
	KnowsOpener bool   // its scripts do
	Held        bool   // it waits with its first page: see TabWatcher.Holds
}

// TabWatcher is told of the other tabs of a window, those that there are first. Its
// functions run at once, on any goroutine, and may ask nothing of tabs.
type TabWatcher struct {
	Came, Changed func(TabInfo)
	Went          func(id string)
	// Holds, if set, is asked of a tab that is new, before Came is told of it. If it says
	// yes, the tab waits with its first page until Window.Resume, which the watcher owes it.
	Holds func(TabInfo) bool
}

// openedFrom is who has opened a window.
type openedFrom struct {
	tab   *Window
	frame string
}

// WatchTabs tells t of the tabs beside that of p until stop is called.
func (p *Page) WatchTabs(t *TabWatcher) (stop func()) {
	if p.win == nil {
		return func() {}
	}
	own := p.win.top()
	return own.ws.watchBy(own, t)
}

// Watch tells t of all tabs until stop is called.
func (ws *Windows) Watch(t *TabWatcher) (stop func()) { return ws.watchBy(nil, t) }

func (ws *Windows) watchBy(own *Window, t *TabWatcher) (stop func()) {
	w := &tabWatch{own, t}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	ws.watch = append(slices.Clone(ws.watch), w)
	for _, o := range ws.tabs() {
		if o != own {
			t.Came(o.info())
		}
	}
	return func() {
		ws.mu.Lock()
		defer ws.mu.Unlock()
		ws.watch = slices.DeleteFunc(slices.Clone(ws.watch), func(o *tabWatch) bool { return o == w })
	}
}

type tabWatch struct {
	own *Window
	*TabWatcher
}

// tabs are those there are, the oldest first. The lock is held, as in what follows.
func (ws *Windows) tabs() (l []*Window) {
	for _, w := range ws.all {
		if w.tab == nil && !w.aside {
			l = append(l, w)
		}
	}
	slices.SortFunc(l, func(a, b *Window) int { return cmp.Compare(a.id, b.id) })
	return l
}

func (w *Window) named() string {
	if w.target == "" {
		w.target = newTargetID()
	}
	return w.target
}

func (w *Window) info() TabInfo {
	i := TabInfo{ID: w.named(), OpenerFrame: w.openedBy.frame, KnowsOpener: w.ws.all[w.opener] != nil, Held: w.holds > 0}
	if w.going != "" {
		i.URL, i.Goes = w.going, true
	} else if w.shown && w.holds <= 0 {
		i.URL, i.Title = w.url, w.title
	}
	if o := w.openedBy.tab; o != nil && w.ws.all[o.id] == o {
		i.Opener = o.named()
	}
	return i
}

// tell tells the developer tools of other tabs what has become of w.
func (w *Window) tell(what func(*TabWatcher) func(TabInfo)) {
	if w.tab != nil || w.aside || w.ws.all[w.id] != w {
		return
	}
	for _, t := range w.ws.watch {
		if t.own != w {
			what(t.TabWatcher)(w.info())
		}
	}
}

// tellCame tells of a new tab, once it is known who wants to hold it.
func (w *Window) tellCame() {
	for _, t := range w.ws.watch {
		if t.own != w && t.Holds != nil && t.Holds(w.info()) {
			w.holds++
		}
	}
	w.tell(func(t *TabWatcher) func(TabInfo) { return t.Came })
}

// Resume lets the tab go on that was held for a watcher.
func (w *Window) Resume() {
	w.ws.mu.Lock()
	w.holds--
	var goes func()
	if w.holds <= 0 {
		w.freed()
		if goes, w.goes = w.goes, nil; goes == nil && w.shown {
			w.tellChanged()
		}
	}
	w.ws.mu.Unlock()
	if goes != nil {
		goes()
	}
}

// HoldToo has one more hold the tab, who owes a Resume then. It reports false if nobody does.
func (w *Window) HoldToo() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.holds <= 0 {
		return false
	}
	w.holds++
	return true
}

// WhenFree has load run once nobody holds the tab, at once if that is so. It is for what
// the browser loads in a new tab; load runs on any goroutine, and not at all if the tab is
// closed first.
func (w *Window) WhenFree(load func()) {
	w.ws.mu.Lock()
	if w.holds > 0 {
		w.goes, load = load, nil
	}
	w.ws.mu.Unlock()
	if load != nil {
		load()
	}
}

// Goes says where the tab, which is new, goes first: watchers have that as its address
// until a page is there.
func (w *Window) Goes(address string) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	w.going = address
}

// Held reports whether somebody holds the tab.
func (w *Window) Held() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.holds > 0
}

// Tab describes the tab that p is in. ok is false for a page that is in none.
func (p *Page) Tab() (i TabInfo, ok bool) {
	if p.win == nil {
		return i, false
	}
	return p.win.Info(), true
}

// Tab is the tab with an ID, or nil.
func (ws *Windows) Tab(id string) *Window {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for _, w := range ws.tabs() {
		if w.named() == id {
			return w
		}
	}
	return nil
}

// tellChanged tells of another page, address or title, but not while the tab is held or
// on its way to its first page.
func (w *Window) tellChanged() {
	if w.holds <= 0 && w.going == "" {
		w.tell(func(t *TabWatcher) func(TabInfo) { return t.Changed })
	}
}

func (w *Window) tellWent() {
	for _, t := range w.ws.watch {
		if t.own != w && w.tab == nil && !w.aside {
			t.Went(w.named())
		}
	}
}

// OtherTab is the tab with an ID, if that is in the window of p, or a service worker of the
// profile controls something in it. Else it is nil.
func (p *Page) OtherTab(id string) *Window {
	if p.win != nil {
		if w := p.win.ws.Tab(id); w != nil {
			return w
		}
	}
	return p.clientTab(id)
}

// Tabs describes the tabs beside that of p.
func (p *Page) Tabs() (l []TabInfo) {
	p.WatchTabs(&TabWatcher{Came: func(i TabInfo) { l = append(l, i) }})()
	return l
}

// Below are the workers and the frames of other sites in the tab's page. Any goroutine may
// call it.
func (w *Window) Below() []*Inspected {
	w.ws.mu.Lock()
	p := w.page
	w.ws.mu.Unlock()
	if p == nil {
		return nil
	}
	return p.targets.shows()
}

// NewAside is a tab that the person doesn't see as one, and that nobody hears of.
func (ws *Windows) NewAside() *Window {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	ws.group++
	return ws.add(&Window{group: ws.group, aside: true, session: map[string]map[string]string{}})
}
