package gomiumgio

import (
	"context"
	"log"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/v8"
)

// Profile is what the windows of a browser have together: cookies, connections
// and the cache, service workers and shared ones, BroadcastChannel and
// indexedDB. Each window still has a goroutine of its own, so a page whose
// script doesn't end holds up its own window only.
type Profile struct {
	in   *Profiles // nil: it is of one window
	name string

	// With in.mu held, if there is an in.
	users int

	once             sync.Once
	fetcher          *fetch.Fetcher
	shared           *content.BroadcastBus
	scripts          *v8.ScriptCache
	store            *settings.Store // nil: nothing is kept
	incognito        bool            // the store is in memory
	below            *settings.Store // the person's, for an incognito profile
	sites            toldSites
	stopCache        func() <-chan struct{} // nil: nothing is kept on disk
	stopAlternatives func() <-chan struct{}
	signIns          *gomium.SignInLog // nil: none is kept
	forgets          forgetting
	marks            *marking
	unlisted         unlisted
	arrivals         arrivals
	run              func(name string, fn func())
	own              bool // the fetcher was made here

	seen seenTabs // by clients from outside
	over atomic.Bool

	winMu   sync.Mutex
	windows map[*Window]bool     // that are open
	front   *Window              // the last one the person used
	handed  map[*Window][]string // pages to show, from windows that can't
	quits   int                  // how often all were told to close
	now     bool                 // without a word of their pages

	floatMu sync.Mutex
	float   *content.Float // the last picture in picture

	closedMu sync.Mutex
	closed   []closedEntry // tabs and windows, the last one closed at the end
	closedID int
}

// Profiles are those with open windows, by name. The zero value has none.
type Profiles struct {
	mu    sync.Mutex
	open  map[string]*Profile
	marks marking

	sitting *sitting              // nil: no restart is going on
	kept    map[string]satProfile // from before the restart, until the profile is used again
	born    int                   // how many windows there have been
	outside *outside              // nil: no client from outside can come

	// Restarted, if set, is told that all windows have closed for a restart and will open
	// again. No profile is open, and none can be used before it returns.
	Restarted func()
}

// Use gives the profile name to one more window, which has it in Options.Profile
// and is done with it when it is closed. first makes its fetcher, for the first
// window. With a nil ps the profile is no other window's.
func (ps *Profiles) Use(name string, first func() *fetch.Fetcher) *Profile {
	return ps.use(name, false, first)
}

// UseIncognito is Use for an incognito window of the browser that has the profile
// name. What it does is kept in memory, until the last such window closes;
// Options.Store is the person's all the same. first gives the fetcher that the
// normal windows have, or nil, and makes one that is only for these.
func (ps *Profiles) UseIncognito(name string, first func() *fetch.Fetcher) *Profile {
	return ps.use(name, true, first)
}

// incognitoName comes before the name of the profile an incognito one belongs to.
const incognitoName = "incognito "

func (ps *Profiles) use(name string, incognito bool, first func() *fetch.Fetcher) *Profile {
	if incognito {
		name = incognitoName + name
	}
	if ps != nil {
		ps.mu.Lock()
		defer ps.mu.Unlock()
		if p := ps.open[name]; p != nil {
			p.users++
			return p
		}
	}
	p := &Profile{in: ps, name: name, users: 1, fetcher: first(), shared: content.NewBroadcastBus(), scripts: v8.NewScriptCache(0), incognito: incognito, marks: new(marking)}
	if p.fetcher == nil {
		p.fetcher, p.own = fetch.New(), true
	}
	if ps != nil {
		if ps.open == nil {
			ps.open = map[string]*Profile{}
		}
		if ps.outside != nil {
			ps.outside.comes(p)
		}
		ps.open[name], p.marks = p, &ps.marks
		if !incognito {
			ps.begun(p)
		}
	}
	return p
}

// start begins what runs beside the windows.
func (p *Profile) start(opt Options) {
	p.once.Do(func() {
		p.run, p.store = opt.Go, opt.Store
		if p.incognito {
			p.below, p.store, p.own = opt.Store, gomium.MemoryStore(), true
			if p.fetcher.Cookies != nil {
				p.fetcher.Cookies.Incognito()
			}
		}
		p.shared.Allowed = func(ctx context.Context, site, kind string) bool {
			_, ok := permissionKinds[kind]
			return ok && p.state(ctx, site, kind) == "granted"
		}
		start := func(name string, fn func(context.Context)) {
			opt.Go(name, func() { fn(context.Background()) })
		}
		if f := p.fetcher; opt.Store != nil && !p.incognito {
			p.forgets.start(f, opt.Store, start)
			if f.Keeper == nil {
				p.stopCache = gomium.KeepOnDisk(f, opt.Store, start)
			}
			p.stopAlternatives = gomium.KeepAlternatives(f, opt.Store, start)
			if f.Observe == nil {
				p.signIns = gomium.KeepSignInLog(opt.Store, start)
				f.Observe = p.signIns.Request
			}
		}
		p.shared.ClearsFor(p.fetcher, p.store)
		p.shared.Outlive(context.Background(), func(fn func(context.Context)) {
			start("gomium-service-worker", func(ctx context.Context) {
				defer func() { // it is no tab's, and ends alone
					if r := recover(); r != nil {
						log.Printf("gomium: a worker has crashed: %v\n%s", r, debug.Stack())
					}
				}()
				fn(ctx)
			})
		})
	})
}

// add notes a window, and gone that it is closed.
func (p *Profile) add(w *Window) {
	if ps := p.in; ps != nil {
		ps.mu.Lock()
		ps.born++
		w.born = ps.born
		ps.mu.Unlock()
	}
	p.winMu.Lock()
	defer p.winMu.Unlock()
	if p.windows == nil {
		p.windows = map[*Window]bool{}
	}
	p.windows[w], p.front, w.quits = true, w, p.quits
	p.seen.add(w.windows)
}

func (p *Profile) gone(w *Window) {
	p.winMu.Lock()
	defer p.winMu.Unlock()
	delete(p.windows, w)
	p.seen.gone(w.windows)
	delete(p.handed, w)
	if p.front == w {
		p.front = nil
	}
}

// Active is for the window system: the person has turned to w.
func (w *Window) Active() {
	w.workIn(nil)
	w.profile.winMu.Lock()
	defer w.profile.winMu.Unlock()
	if w.profile.windows[w] {
		w.profile.front = w
	}
}

// normal is the profile of the normal windows beside those of an incognito one,
// or nil.
func (p *Profile) normal() *Profile {
	if p.in == nil {
		return nil
	}
	p.in.mu.Lock()
	defer p.in.mu.Unlock()
	return p.in.open[strings.TrimPrefix(p.name, incognitoName)]
}

// hand has the window used last show the page at, in its own next frame. It
// reports false if there is none.
func (p *Profile) hand(at string) bool {
	if p == nil {
		return false
	}
	p.winMu.Lock()
	defer p.winMu.Unlock()
	to := p.front
	for w := range p.windows {
		if to == nil {
			to = w
		}
	}
	if to == nil {
		return false
	}
	if p.handed == nil {
		p.handed = map[*Window][]string{}
	}
	p.handed[to] = append(p.handed[to], at)
	select {
	case to.wake <- struct{}{}:
	default:
	}
	return true
}

// showHanded shows what hand asks for.
func (w *Window) showHanded() {
	w.profile.winMu.Lock()
	pages := w.profile.handed[w]
	delete(w.profile.handed, w)
	w.profile.winMu.Unlock()
	for _, at := range pages {
		w.showOwn(at)
	}
	if len(pages) > 0 && w.opt.Raise != nil {
		w.opt.Raise()
	}
}

// quit closes all windows ("Exit"), each in its own next frame. One whose page
// asks the person first stays until they agree.
func (p *Profile) quit() {
	p.winMu.Lock()
	defer p.winMu.Unlock()
	p.quits++
	for w := range p.windows {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// quitNow is quit without a word of the pages.
func (p *Profile) quitNow() {
	p.winMu.Lock()
	p.now = true
	p.winMu.Unlock()
	p.quit()
}

// exit closes the windows of all profiles.
func (p *Profile) exit() {
	all := []*Profile{p}
	if ps := p.in; ps != nil {
		ps.mu.Lock()
		all = slices.Collect(maps.Values(ps.open))
		ps.mu.Unlock()
	}
	for _, p := range all {
		p.quit()
	}
}

// mayQuit does what quit asks for.
func (w *Window) mayQuit() {
	w.profile.winMu.Lock()
	n, now := w.profile.quits, w.profile.now
	w.profile.winMu.Unlock()
	if n == w.quits {
		return
	}
	w.quits, w.leaves = n, w.leaves || now
	if w.opt.Close != nil && w.MayClose() {
		w.opt.Close()
	}
}

// Unused is for a window that did not open after all.
func (p *Profile) Unused() { p.leave(context.Background()) }

// leave is for a window that is closed. With the last one the profile ends, and
// leave waits until ctx ends for what is still being written.
func (p *Profile) leave(ctx context.Context) {
	if ps := p.in; ps != nil {
		ps.mu.Lock()
		p.users--
		last := p.users == 0
		if last && ps.rest(p) {
			ps.mu.Unlock()
			return
		}
		if last {
			delete(ps.open, p.name)
			ps.ended(p)
			if ps.outside != nil {
				ps.outside.goes(p)
			}
		}
		others := ps.without()
		ps.mu.Unlock()
		for _, o := range others {
			o.end(ctx)
		}
		if !last {
			return
		}
	}
	p.end(ctx)
}

// end stops what runs beside the windows.
func (p *Profile) end(ctx context.Context) {
	if p.over.Swap(true) {
		return
	}
	p.arrivals.close(ctx)
	p.forgets.end()
	p.shared.Close()
	if p.stopCache != nil {
		select {
		case <-p.stopCache():
		case <-ctx.Done(): // the files are fetched again
		}
	}
	if p.stopAlternatives != nil {
		select {
		case <-p.stopAlternatives():
		case <-ctx.Done(): // they are learnt again
		}
	}
	if p.signIns != nil {
		select {
		case <-p.signIns.Close():
		case <-ctx.Done():
		}
	}
	if p.own && p.run != nil {
		p.run("gomium-close", p.fetcher.Close)
	}
}
