package content

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"godeep/pkg/web/fetch"
)

var errNotAsked = errors.New("not asked for")

// readied is what a link with as=fetch has asked for ahead of a script. The first
// request like it gets the answer, whatever the cache may keep
// (ResourceFetcher::MatchPreload).
type readied struct {
	mode, credentials string
	done              chan struct{} // closed when res and err are there
	res               *fetch.Response
	err               error
}

// ready has p keep the answer to what the link l, from from, asks for. The function
// it returns takes that answer. Only the page's goroutine calls ready.
func (p *Page) ready(l linkFetch, from *fetchFrom) {
	if l.dest != "empty" {
		return
	}
	at, err := p.Resolve(l.href)
	if err != nil {
		return
	}
	if from.csp.Upgrades() {
		if u, err := url.Parse(at); err == nil {
			at = fetch.Upgraded(u).String()
		}
	}
	r := &readied{done: make(chan struct{})}
	r.mode, r.credentials = from.subresourceCORS()
	if p.readied == nil {
		p.readied = map[string]*readied{}
	}
	p.readied[at] = r
	from.answered = func(res *fetch.Response, err error) {
		r.res, r.err = res, err
		close(r.done)
	}
}

// takeReadied gives what is ready for the request of a script for address, or
// nil. Only the page's goroutine calls it.
func (p *Page) takeReadied(address, method, mode, credentials string, h http.Header, keep bool) *readied {
	r := p.readied[address]
	if r == nil {
		return nil
	}
	why := ""
	switch {
	case r.credentials != credentials:
		why = "because the request credentials mode does not match. Consider taking a look at crossorigin attribute."
	case keep:
		why = "because the keepalive flag is set."
	case method != http.MethodGet:
		why = "because the request HTTP method does not match."
	case r.mode != mode:
		why = "because the request mode does not match. Consider taking a look at crossorigin attribute."
	case h.Get("If-Modified-Since")+h.Get("If-None-Match")+h.Get("If-Range")+h.Get("If-Match")+h.Get("If-Unmodified-Since") != "":
		why = "due to an unknown reason."
	}
	if why != "" {
		p.AddConsole("warn", "A preload for '"+address+"' is found, but is not used "+why)
		return nil
	}
	delete(p.readied, address)
	p.preloadUse.ask(wantedFile{address, "empty", mode, credentials}, false)
	return r
}

// wait gives the answer once it is there.
func (r *readied) wait(ctx context.Context) (*fetch.Response, error) {
	select {
	case <-r.done:
		return r.res, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
