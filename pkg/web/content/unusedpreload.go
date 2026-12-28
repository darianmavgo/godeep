package content

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/trace"
)

// unusedAfter is how long after its load a page may take to use what it has preloaded
// (kUnusedPreloadTimeout of resource_fetcher.cc).
const unusedAfter = 3 * time.Second

// wantedFile is a file as it was asked for: a preload is only of use to who asks in the
// same way.
type wantedFile struct{ url, dest, mode, credentials string }

// preloadUse is which files the links with rel=preload of a page have asked for, and
// which anything else has. Requests tell of it from any goroutine.
type preloadUse struct {
	any   atomic.Bool // there is such a link, whose request may only be about to begin
	mu    sync.Mutex
	asked map[wantedFile]bool
	links []*preloadedFile
}

type preloadedFile struct {
	wantedFile
	request string // for the developer tools
}

// ask is told of a request for f, by a link that preloads or not. The function it
// returns takes the request's ID.
func (u *preloadUse) ask(f wantedFile, link bool) (named func(id string)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !link {
		if u.asked == nil {
			u.asked = map[wantedFile]bool{}
		}
		u.asked[f] = true
		return func(string) {}
	}
	for _, l := range u.links {
		if l.wantedFile == f {
			return func(string) {}
		}
	}
	l := &preloadedFile{wantedFile: f}
	u.links = append(u.links, l)
	return func(id string) {
		u.mu.Lock()
		defer u.mu.Unlock()
		l.request = id
	}
}

// unused are the preloaded files that nothing has asked for.
func (u *preloadUse) unused() (files []preloadedFile) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, l := range u.links {
		if !u.asked[l.wantedFile] {
			files = append(files, *l)
		}
	}
	return files
}

// warnUnused has the console say, some time after the load, what the page preloaded for
// nothing (ResourceFetcher::WarnUnusedPreloads).
func (p *Page) warnUnused() {
	if !p.preloadUse.any.Load() {
		return
	}
	p.spawn(func(ctx context.Context) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(unusedAfter):
		}
		for _, f := range p.preloadUse.unused() {
			start := clock.Now()
			p.AddNote(FromJavaScript, "warn", "The resource "+f.url+" was preloaded using link preload but not used within a few seconds from the window's load event. Please make sure it has an appropriate `as` value and it is preloaded intentionally.")
			if r := p.trace.On(); r != nil {
				p.trace.Since(r, "ResourceFetcher::WarnUnusedPreloads", "blink,blink.resource", start,
					trace.Args{"data": trace.Args{"url": f.url, "status": 0, "requestId": f.request}})
			}
		}
	})
}
