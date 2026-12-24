package fetch

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// NavigationHeaders are the headers of the request r for a document that a
// service worker is shown: what Do is going to send, without what only the
// network is told.
func (f *Fetcher) NavigationHeaders(ctx context.Context, r Request, u *url.URL) http.Header {
	m, h := f.Mode(), http.Header{}
	for k, v := range r.Header {
		if k != "Referer" && k != "Cookie" && k != "Cache-Control" {
			h[k] = v
		}
	}
	setDefault(h, "Accept", shown(m.Get("request.accept.document")))
	setDefault(h, "Upgrade-Insecure-Requests", "1")
	h.Set("User-Agent", f.UserAgentFor(ctx, u))
	if r.Method != "" && r.Method != http.MethodGet && r.Method != http.MethodHead && r.InitiatorOrigin != "" {
		setDefault(h, "Origin", r.InitiatorOrigin)
	}
	meta := reqMeta{isTopLevelNav: r.Dest != "iframe", mode: "navigate", dest: r.Dest, frameAllow: r.FrameAllow}
	wants, screen := f.hintsWith(ctx, u, meta)
	told := trustworthy(u)
	if h.Get("User-Agent") == GomiumUserAgent {
		_, own := f.OwnHints(ctx, u)
		told, wants = told && own, ofItself(wants)
	}
	applyClientHints(h, told, m, wants, screen)
	f.tellSearchVersion(ctx, h, u, true)
	return h
}

// Secured is u, or its https address if the site is only to be asked there.
func (f *Fetcher) Secured(u *url.URL) *url.URL {
	now := time.Now()
	if f.Now != nil {
		now = f.Now()
	}
	if up, ok := f.hsts().Upgrade(u, now); ok {
		return up
	}
	return u
}
