package content

import (
	"cmp"
	"slices"
)

// TabInfo is what the developer tools of one tab know of another.
type TabInfo struct {
	ID          string
	URL, Title  string
	Opener      string // the tab whose page opened it, also if its scripts aren't to know that; "": none, or gone
	OpenerFrame string // the frame there that did
	KnowsOpener bool   // its scripts do
}

// TabWatcher is told of the other tabs of a window, those that there are first. Its
// functions run at once, on any goroutine, and may ask nothing of tabs.
type TabWatcher struct {
	Came, Changed func(TabInfo)
	Went          func(id string)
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
	ws := own.ws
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
		if w.tab == nil {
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
	i := TabInfo{ID: w.named(), URL: w.url, Title: cmp.Or(w.title, w.url), OpenerFrame: w.openedBy.frame, KnowsOpener: w.ws.all[w.opener] != nil}
	if o := w.openedBy.tab; o != nil && w.ws.all[o.id] == o {
		i.Opener = o.named()
	}
	return i
}

// tell tells the developer tools of other tabs what has become of w.
func (w *Window) tell(what func(*TabWatcher) func(TabInfo)) {
	if w.tab != nil || w.ws.all[w.id] != w {
		return
	}
	for _, t := range w.ws.watch {
		if t.own != w {
			what(t.TabWatcher)(w.info())
		}
	}
}

func (w *Window) tellCame()    { w.tell(func(t *TabWatcher) func(TabInfo) { return t.Came }) }
func (w *Window) tellChanged() { w.tell(func(t *TabWatcher) func(TabInfo) { return t.Changed }) }

func (w *Window) tellWent() {
	for _, t := range w.ws.watch {
		if t.own != w && w.tab == nil {
			t.Went(w.named())
		}
	}
}

// OtherTab is the tab with an ID, if that is in the window of p, or a service worker of the
// profile controls something in it. Else it is nil.
func (p *Page) OtherTab(id string) *Window {
	if p.win != nil {
		ws := p.win.ws
		ws.mu.Lock()
		for _, w := range ws.tabs() {
			if w.named() == id {
				ws.mu.Unlock()
				return w
			}
		}
		ws.mu.Unlock()
	}
	return p.clientTab(id)
}

// Tabs describes the tabs beside that of p.
func (p *Page) Tabs() (l []TabInfo) {
	p.WatchTabs(&TabWatcher{Came: func(i TabInfo) { l = append(l, i) }})()
	return l
}
