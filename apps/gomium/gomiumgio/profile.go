package gomiumgio

import (
	"context"
	"log"
	"runtime/debug"
	"sync"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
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
	store            *settings.Store // nil: nothing is kept
	sites            toldSites
	stopCache        func() <-chan struct{} // nil: nothing is kept on disk
	stopAlternatives func() <-chan struct{}
	signIns          *gomium.SignInLog // nil: none is kept
	forgets          forgetting
	marks            marking
	unlisted         unlisted
	run              func(name string, fn func())
	own              bool // the fetcher was made here

	floatMu sync.Mutex
	float   *content.Float // the last picture in picture

	closedMu sync.Mutex
	closed   []closedEntry // tabs and windows, the last one closed at the end
	closedID int
}

// Profiles are those with open windows, by name. The zero value has none.
type Profiles struct {
	mu   sync.Mutex
	open map[string]*Profile
}

// Use gives the profile name to one more window, which has it in Options.Profile
// and is done with it when it is closed. first makes its fetcher, for the first
// window. With a nil ps the profile is no other window's.
func (ps *Profiles) Use(name string, first func() *fetch.Fetcher) *Profile {
	if ps != nil {
		ps.mu.Lock()
		defer ps.mu.Unlock()
		if p := ps.open[name]; p != nil {
			p.users++
			return p
		}
	}
	p := &Profile{in: ps, name: name, users: 1, fetcher: first(), shared: content.NewBroadcastBus()}
	if p.fetcher == nil {
		p.fetcher, p.own = fetch.New(), true
	}
	if ps != nil {
		if ps.open == nil {
			ps.open = map[string]*Profile{}
		}
		ps.open[name] = p
	}
	return p
}

// start begins what runs beside the windows.
func (p *Profile) start(opt Options) {
	p.once.Do(func() {
		p.run, p.store = opt.Go, opt.Store
		p.shared.Allowed = func(ctx context.Context, site, kind string) bool {
			_, ok := permissionKinds[kind]
			return ok && p.state(ctx, site, kind) == "granted"
		}
		start := func(name string, fn func(context.Context)) {
			opt.Go(name, func() { fn(context.Background()) })
		}
		if f := p.fetcher; opt.Store != nil {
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
		p.shared.ClearsFor(p.fetcher, opt.Store)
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

// Unused is for a window that did not open after all.
func (p *Profile) Unused() { p.leave(context.Background()) }

// leave is for a window that is closed. With the last one the profile ends, and
// leave waits until ctx ends for what is still being written.
func (p *Profile) leave(ctx context.Context) {
	if ps := p.in; ps != nil {
		ps.mu.Lock()
		p.users--
		last := p.users == 0
		if last {
			delete(ps.open, p.name)
		}
		ps.mu.Unlock()
		if !last {
			return
		}
	}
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
