package gomiumgio

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
)

// Clients from outside (package attach) have the windows and tabs of the browser as the person
// has them: outside is the devtools.Host for them. Its functions run on a goroutine of its own,
// one after the other, and what they want of a window is done in that one's next frame.

// Outside says how the host of the windows serves such clients.
type Outside struct {
	// Open opens a window for p, which is one more user of it, and calls made with it before
	// its first frame.
	Open func(p *Profile, made func(*Window))
	// Context gives a new profile that keeps nothing.
	Context func(name string) *Profile
	Go      func(name string, fn func())
}

type outside struct {
	Outside
	ps      *Profiles
	first   *Profile
	rests   bool // the first has no windows, but others have: with ps.mu held
	browser *devtools.Browser
	mine    map[*devtools.Profile]*Profile // that clients made; of the goroutine
	names   int
	windows int             // how many have had a number
	numbers map[*Window]int // of the goroutine, as is windows

	mu      sync.Mutex
	queue   []func()
	running bool
	known   map[*Profile]*devtools.Profile
	making  bool // Context runs: that profile isn't the person's
}

// ServeOutside gives the browser as clients from outside have it. p is the profile that they
// get when they name none; it is open. A nil o ends that: whoever serves the clients has let
// them go before.
func (ps *Profiles) ServeOutside(p *Profile, o *Outside) *devtools.Browser {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.outside = nil; o == nil {
		return nil
	}
	h := &outside{Outside: *o, ps: ps, first: p, mine: map[*devtools.Profile]*Profile{}, known: map[*Profile]*devtools.Profile{}}
	h.browser = devtools.NewBrowser(h, h.of(p))
	for _, other := range ps.open {
		if other != p {
			h.comes(other)
		}
	}
	ps.outside = h
	return h.browser
}

func (h *outside) of(p *Profile) *devtools.Profile {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.known[p]
	if d == nil {
		d = &devtools.Profile{Windows: &p.seen, Bus: p.shared, Fetcher: p.fetcher}
		h.known[p] = d
	}
	return d
}

// comes and goes tell of a profile that the person has begun or left.
func (h *outside) comes(p *Profile) {
	h.mu.Lock()
	making := h.making
	h.mu.Unlock()
	if d := h.of(p); !making {
		h.Do(func() { h.browser.AddProfile(d) })
	}
}

func (h *outside) goes(p *Profile) {
	h.mu.Lock()
	d := h.known[p]
	delete(h.known, p)
	h.mu.Unlock()
	if d != nil && p != h.first {
		h.Do(func() {
			delete(h.mine, d)
			h.browser.ForgetProfile(d)
		})
	}
}

// Do is devtools.Host's.
func (h *outside) Do(fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queue = append(h.queue, fn)
	if h.running {
		return
	}
	h.running = true
	h.Go("gomium-outside", func() {
		for {
			h.mu.Lock()
			if len(h.queue) == 0 {
				h.running = false
				h.mu.Unlock()
				return
			}
			fn := h.queue[0]
			h.queue[0] = nil
			h.queue = h.queue[1:]
			h.mu.Unlock()
			fn()
		}
	})
}

// NewProfile is devtools.Host's.
func (h *outside) NewProfile() (*devtools.Profile, error) {
	h.names++
	h.mu.Lock()
	h.making = true
	h.mu.Unlock()
	p := h.Context(fmt.Sprint("context ", h.names))
	h.mu.Lock()
	h.making = false
	h.mu.Unlock()
	d := h.of(p)
	h.mine[d] = p
	return d, nil
}

// closesWithin is how long the windows of a profile that a client ends may take to close.
const closesWithin = 5 * time.Second

// EndProfile is devtools.Host's.
func (h *outside) EndProfile(d *devtools.Profile) {
	p := h.mine[d]
	if p == nil {
		return
	}
	delete(h.mine, d)
	p.quitNow()
	for end := time.Now().Add(closesWithin); p.inWindows() > 0 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	p.Unused() // it had one user more than windows
}

// Quit is devtools.Outer's.
func (h *outside) Quit() {
	h.ps.mu.Lock()
	var all []*Profile
	for _, p := range h.ps.open {
		all = append(all, p)
	}
	h.ps.mu.Unlock()
	for _, p := range all {
		p.quitNow()
	}
}

func (h *outside) profile(d *devtools.Profile) *Profile {
	h.mu.Lock()
	defer h.mu.Unlock()
	for p, o := range h.known {
		if o == d {
			return p
		}
	}
	return nil
}

// opensWithin is how long a new window may take.
const opensWithin = 20 * time.Second

// Open is devtools.Host's.
func (h *outside) Open(d *devtools.Profile, wish devtools.TabWish) (*content.Window, error) {
	p := h.profile(d)
	switch {
	case p == nil:
		return nil, errors.New("Failed to find browser context")
	case wish.Hidden:
		return nil, errors.New("Hidden targets are not supported")
	}
	var w *Window
	if !wish.NewWindow {
		w = p.used()
	}
	seat, full := (*content.Window)(nil), false
	if w != nil && w.nextFrame(func() {
		if full = len(w.tabs) >= maxTabs; full {
			return
		}
		t := newTab(w, nil)
		w.place(t, !wish.Background)
		t.navigate(wish.URL, true)
		seat = t.seat
	}) {
		if full {
			return nil, errors.New("Too many tabs")
		}
		return seat, nil
	}
	h.ps.mu.Lock()
	p.users++
	if p == h.first {
		h.rests = false
	}
	h.ps.mu.Unlock()
	made := make(chan *content.Window, 1)
	h.Outside.Open(p, func(w *Window) {
		t := w.tab()
		t.navigate(wish.URL, true)
		made <- t.seat
	})
	select {
	case seat := <-made:
		return seat, nil
	case <-time.After(opensWithin):
		return nil, errors.New("Could not open a window")
	}
}

// Tab is devtools.Host's.
func (h *outside) Tab(seat *content.Window) devtools.Target {
	var g *toolsView
	h.with(seat, func(t *Tab) {
		if t.guests == nil {
			t.guests = &toolsView{of: t, seen: t.web.shown()}
			t.guestsNow.Store(t.guests)
		}
		g = t.guests
		t.poke()
	})
	if g == nil {
		return nil
	}
	return guests{g}
}

// Used is devtools.Outer's.
func (h *outside) Used(seat *content.Window) (at time.Time) {
	h.with(seat, func(t *Tab) { at = t.came })
	return at
}

// with does fn with the tab that has the seat, in a frame of its window, if there is one.
func (h *outside) with(seat *content.Window, fn func(*Tab)) {
	h.mu.Lock()
	profiles := slices.Collect(maps.Keys(h.known))
	h.mu.Unlock()
	var all []*Window
	for _, p := range profiles {
		all = append(all, p.having(seat)...)
	}
	for _, w := range all {
		w.nextFrame(func() {
			w.serveScripts() // it may be one that a script has just opened
			if i := w.tabOf(seat); i >= 0 {
				fn(w.tabs[i])
			}
		})
	}
}

// having are the windows with a tab.
func (p *Profile) having(seat *content.Window) (l []*Window) {
	p.winMu.Lock()
	defer p.winMu.Unlock()
	for w := range p.windows {
		if w.windows.Tab(seat.ID()) == seat {
			l = append(l, w)
		}
	}
	return l
}

// used is the window that the person had last, or another one; nil if there is none.
func (p *Profile) used() *Window {
	p.winMu.Lock()
	defer p.winMu.Unlock()
	w := p.front
	for o := range p.windows {
		if w == nil {
			w = o
		}
	}
	return w
}

// nextFrame has the window do fn in its next frame, and waits for that. It reports false if the
// window has closed first.
func (w *Window) nextFrame(fn func()) bool {
	var mu sync.Mutex
	over, done := false, make(chan struct{})
	w.soonMu.Lock()
	w.soon = append(w.soon, func() {
		mu.Lock()
		defer mu.Unlock()
		if !over {
			fn()
			close(done)
		}
	})
	w.soonMu.Unlock()
	for {
		select { // again each time: a frame that was on its way may have taken the last one
		case w.wake <- struct{}{}:
		default:
		}
		select {
		case <-done:
			return true
		case <-time.After(100 * time.Millisecond):
		}
		w.profile.winMu.Lock()
		open := w.profile.windows[w]
		w.profile.winMu.Unlock()
		if !open {
			mu.Lock()
			over = true
			mu.Unlock()
			select {
			case <-done:
				return true
			default:
				return false
			}
		}
	}
}

// Browser is devtools.Whole's.
func (g guests) Browser() *devtools.Browser {
	ps := g.of.win.profile.in
	if ps == nil {
		return nil
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.outside == nil {
		return nil
	}
	return ps.outside.browser
}

// heldBack reports whether a client holds the tab, which is new. Then load is what it does once it
// is let go.
func (w *Tab) heldBack(load func()) bool {
	if !w.seat.Held() {
		return false
	}
	w.seat.WhenFree(func() { w.soon(w.ctx, load) })
	return true
}

// rest reports whether p, whose last window has closed, goes on without: the first profile does,
// as long as others have windows, for the clients count on it. ps.mu is held.
func (ps *Profiles) rest(p *Profile) bool {
	h := ps.outside
	if h == nil || p != h.first || !ps.shown() {
		return false
	}
	h.rests = true
	return true
}

// shown reports whether there is a window. ps.mu is held.
func (ps *Profiles) shown() bool {
	for _, p := range ps.open {
		if p.inWindows() > 0 {
			return true
		}
	}
	return false
}

// without are the profiles that nobody has windows of when the last one has closed: they end too.
// ps.mu is held.
func (ps *Profiles) without() (l []*Profile) {
	h := ps.outside
	if h == nil || ps.shown() {
		return nil
	}
	for name, p := range ps.open {
		delete(ps.open, name)
		ps.ended(p)
		h.goes(p)
		l = append(l, p)
	}
	return l
}

// seenTabs is the tabs of all windows of a profile: devtools.WindowList.
type seenTabs struct {
	mu      sync.Mutex
	in      []*content.Windows
	watches []*seenWatch
}

type seenWatch struct {
	*content.TabWatcher
	stops map[*content.Windows]func()
}

func (s *seenTabs) add(ws *content.Windows) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.in = append(s.in, ws)
	for _, w := range s.watches {
		w.stops[ws] = ws.Watch(w.TabWatcher)
	}
}

func (s *seenTabs) gone(ws *content.Windows) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.in = slices.DeleteFunc(s.in, func(o *content.Windows) bool { return o == ws })
	for _, w := range s.watches {
		if stop := w.stops[ws]; stop != nil {
			stop()
			delete(w.stops, ws)
		}
	}
}

func (s *seenTabs) Tab(id string) *content.Window {
	s.mu.Lock()
	in := slices.Clone(s.in)
	s.mu.Unlock()
	for _, ws := range in {
		if w := ws.Tab(id); w != nil {
			return w
		}
	}
	return nil
}

func (s *seenTabs) Watch(t *content.TabWatcher) (stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := &seenWatch{t, map[*content.Windows]func(){}}
	for _, ws := range s.in {
		w.stops[ws] = ws.Watch(t)
	}
	s.watches = append(s.watches, w)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, stop := range w.stops {
			stop()
		}
		clear(w.stops)
		s.watches = slices.DeleteFunc(s.watches, func(o *seenWatch) bool { return o == w })
	}
}
