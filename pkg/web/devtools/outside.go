package devtools

import (
	"errors"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/mode"
)

// What a client from outside needs of the browser besides a session with it: the list of
// targets that /json gives, a connection with one of them, and what it says of itself
// (content/browser/devtools/devtools_http_handler.cc in Chromium).

// WindowList is the tabs of a profile, as content.Windows has them.
type WindowList interface {
	Tab(id string) *content.Window
	Watch(*content.TabWatcher) (stop func())
}

// Outer is a Host that says more of itself. Its functions are called as those of Host.
type Outer interface {
	// Used says when the person last had a tab before them.
	Used(*content.Window) time.Time
	// Quit closes all windows, without a word of their pages.
	Quit()
}

// Known is what /json says of a target.
type Known struct {
	ID, Kind, Title, URL string
	Below                []Known // see Inspectable
	used                 time.Time
}

// Identity is what the browser says of itself.
type Identity struct{ Product, UserAgent, Revision, V8 string }

// IdentityOf is that of a browser in a mode, which sends agent.
func IdentityOf(m *mode.Mode, agent string) Identity {
	version := ""
	if m != nil {
		version = m.Get("browser_identity.version")
	}
	if version == "" {
		_, version, _ = strings.Cut(agent, "Chrome/")
		version, _, _ = strings.Cut(version, " ")
	}
	major, _, _ := strings.Cut(version, ".")
	js := map[string]string{"162": "16.2.67"}[major] // V8's v8-version.h
	if js == "" && len(major) > 1 {
		js = major[:len(major)-1] + "." + major[len(major)-1:]
	}
	return Identity{Product: "Chrome/" + version, UserAgent: agent, Revision: "@" + strings.Repeat("0", 40), V8: js}
}

func init() {
	Join("Browser", func(s *Session) Part {
		if s.whole() == nil {
			return Part{}
		}
		return Part{Commands: Commands{"close": s.quit}}
	})
}

// quit is Browser.close.
func (s *Session) quit(c *Call) (any, error) {
	b := s.whole()
	o, ok := b.host.(Outer)
	if !ok {
		return nil, errors.New("Not supported")
	}
	b.host.Do(o.Quit) // after the answer
	return nil, nil
}

// endsWith is what attach does for a session with a worker.
func (s *Session) endsWith(i *content.Inspected) {
	s.detach = i.Attach(func(stopped bool) {
		i.Do(func(p *content.Page) {
			if stopped && !s.over && !s.crashed {
				s.crashed = true
				if s.onCrash != nil {
					s.onCrash()
				}
			}
			s.show(p)
		})
	})
}

// Do has fn run where the functions below may be called.
func (b *Browser) Do(fn func()) { b.host.Do(fn) }

// Identity is what the browser says of itself.
func (b *Browser) Identity() Identity {
	f := b.profiles[0].Fetcher
	return IdentityOf(f.Mode(), f.GetUserAgent())
}

// AddProfile has the clients see the tabs of p too, which the person has opened. It isn't
// theirs: they can't end it.
func (b *Browser) AddProfile(p *Profile) {
	p.persons = true
	b.profiles = append(b.profiles, p)
	for _, t := range b.sessions {
		t.watch(p)
	}
}

// ForgetProfile is for one of AddProfile whose last window has closed.
func (b *Browser) ForgetProfile(p *Profile) { b.forget(p) }

// List is what there is: the tabs, the last used first, and the workers. tabs has it name the
// tabs besides the pages in them.
func (b *Browser) List(tabs bool) (l []Known) {
	for _, p := range b.profiles {
		var ids []string
		p.Windows.Watch(&content.TabWatcher{Came: func(i content.TabInfo) { ids = append(ids, i.ID) }})()
		for _, id := range ids {
			for _, id := range []string{id, "tab-" + id} {
				if k, ok := b.Find(id); ok && (tabs || k.Kind != "tab") {
					l = append(l, k)
				}
			}
		}
	}
	slices.SortStableFunc(l, func(x, y Known) int { return y.used.Compare(x.used) })
	for _, w := range b.workers() {
		l = append(l, knownWorker(w))
	}
	return l
}

// Find is what there is of the target with an id.
func (b *Browser) Find(id string) (Known, bool) {
	if w, _, itself := b.tab(id); w != nil {
		m := tabInfo(w.Info(), false)
		k := Known{ID: id, Kind: "page", Title: m["title"].(string), URL: m["url"].(string)}
		switch {
		case itself:
			k.Kind = "tab"
		case strings.HasPrefix(k.URL, "devtools:"): // these are in no tab of the strip
			k.Kind = "other"
		}
		if o, ok := b.host.(Outer); ok {
			k.used = o.Used(w)
		}
		return k, true
	}
	for _, w := range b.workers() {
		if w.ID() == id {
			return knownWorker(w), true
		}
	}
	return Known{}, false
}

func knownWorker(w *content.Inspected) Known {
	address, title := w.Describe()
	return Known{ID: w.ID(), Kind: w.Kind(), Title: title, URL: address}
}

func (b *Browser) workers() (l []*content.Inspected) {
	for _, p := range b.profiles {
		l = append(l, workersOf(p.Bus)...)
	}
	return l
}

// Open opens a tab for the person's profile, before the others.
func (b *Browser) Open(address string) (Known, error) {
	if at, err := content.NormalizeURL(address); err == nil && address != "" {
		address = at
	} else {
		address = "about:blank"
	}
	w, err := b.host.Open(b.profiles[0], TabWish{URL: address})
	if err != nil {
		return Known{}, err
	}
	k, ok := b.Find(w.ID())
	if !ok {
		return Known{}, noTarget
	}
	if k.URL == "" { // no page is there yet
		k.URL = address
	}
	return k, nil
}

// Activate brings a tab to the front, and CloseTab closes it. They report false for what isn't
// a tab.
func (b *Browser) Activate(id string) bool {
	w, _, _ := b.tab(id)
	if w != nil {
		w.Show()
	}
	return w != nil
}

func (b *Browser) CloseTab(id string) bool {
	w, _, _ := b.tab(id)
	if w != nil {
		w.Close()
	}
	return w != nil
}

// Connect connects a client to a target itself, without a session with the browser. gone is
// called once the target is no more, after the client has heard of that. It returns nil if there
// is no such target.
func (b *Browser) Connect(id string, send func([]byte), gone func()) (s *Session, end func()) {
	w, p, itself := b.tab(id)
	var of Target
	var in *content.Inspected
	if w != nil {
		of = b.host.Tab(w)
	} else {
		for _, i := range b.workers() {
			if i.ID() == id {
				of, in = inspected{i}, i
			}
		}
	}
	if of == nil {
		return nil, nil
	}
	s = &Session{born: turns.Add(1), target: of, send: send, parts: map[string]Part{}, tab: itself}
	s.root = s
	if w != nil {
		s.seat, s.context = w, p.Bus.ID()
	}
	if in != nil {
		s.endsWith(in)
	}
	if v, ok := of.(Visited); ok {
		v.Joined(s)
	}
	b.on[id]++
	s.begin()
	s.hearsRun()
	b.tells(id)
	over := false
	var stop func()
	end = func() {
		if over {
			return
		}
		over = true
		stop()
		if b.on[id]--; b.on[id] <= 0 {
			delete(b.on, id)
		}
		s.Close()
		b.tells(id)
	}
	went := func() {
		b.host.Do(func() {
			if over {
				return
			}
			s.Event("Inspector.detached", map[string]any{"reason": "target_closed"})
			end()
			gone()
		})
	}
	if w != nil {
		name := w.ID()
		stop = p.Windows.Watch(&content.TabWatcher{Came: func(content.TabInfo) {}, Changed: func(content.TabInfo) {}, Went: func(id string) {
			if id == name {
				went()
			}
		}})
		return s, end
	}
	var stops []func()
	for _, p := range b.profiles {
		stops = append(stops, p.Bus.WatchWorkers(&content.Watcher{Came: func(i *content.Inspected, _ bool) bool { return i == in }, Changed: func(*content.Inspected) {}, Went: func(i *content.Inspected) {
			if i == in {
				went()
			}
		}}))
	}
	stop = func() {
		for _, fn := range stops {
			fn()
		}
	}
	return s, end
}

// window is getWindowForTarget of a session with the browser.
func (b *Browser) window(c *Call) (any, error) {
	var in targetWish
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	w, _, _ := b.tab(in.Target)
	if w == nil {
		return nil, noTarget
	}
	if h, ok := b.host.(Placer); ok {
		p, ok := h.WindowOf(0, w)
		if !ok {
			return nil, ErrNoWindow
		}
		return map[string]any{"windowId": p.ID, "bounds": p.bounds()}, nil
	}
	of := b.host.Tab(w)
	if of == nil {
		return nil, noTarget
	}
	answer := c.Later()
	of.Do(func(p *content.Page) {
		var a content.Area
		if p != nil {
			a = p.Place()
		}
		answer(map[string]any{"windowId": 1, "bounds": map[string]any{"left": int(a.X), "top": int(a.Y), "width": int(a.W), "height": int(a.H), "windowState": "normal"}}, nil)
	})
	return nil, nil
}

// Quit closes the browser, without a word of its pages. It is for the goroutine of Do.
func (b *Browser) Quit() {
	if o, ok := b.host.(Outer); ok {
		o.Quit()
	}
}
