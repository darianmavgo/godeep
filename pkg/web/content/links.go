package content

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// linkFetch is what a link element downloads: a stylesheet, a file it
// preloads, or one that another page may want.
type linkFetch struct {
	href, dest, accept string
	cors, sheet        bool
	module             bool // a module script
}

// preloads are the values of as that a preload may have.
var preloads = []string{"image", "script", "style", "track", "font", "fetch"}

// fetchOf reports what the link n downloads, if anything.
func fetchOf(n *dom.Node) (linkFetch, bool) {
	l := linkFetch{href: strings.TrimSpace(n.Get("href")), accept: "*/*"}
	if l.href == "" {
		return l, false
	}
	switch rel := n.Get("rel"); {
	case hasWord(rel, "stylesheet"):
		l.dest, l.sheet = "style", true
	case hasWord(rel, "preload"):
		if isNonScreenMedia(strings.TrimSpace(n.Get("media"))) {
			return l, false
		}
		l.dest = strings.ToLower(strings.TrimSpace(n.Get("as")))
		if l.dest == "fetch" {
			l.dest = "empty"
		}
	case hasWord(rel, "modulepreload"):
		switch strings.ToLower(n.Get("as")) {
		case "", "script":
			l.dest, l.module = "script", true
		}
	case hasWord(rel, "prefetch"):
		l.dest, l.accept = "prefetch", "" // fetch has it
		return l, true
	}
	switch l.dest {
	case "style":
		l.accept = "text/css,*/*;q=0.1"
	case "script", "track", "empty":
	case "font":
		l.cors = true
	case "image":
	default:
		return l, false
	}
	return l, true
}

// loadLink downloads what the link n names, without holding up scripts, and
// tells them when it is there.
func (p *Page) loadLink(n *dom.Node) {
	if n.Line == 0 && n.Col == 0 { // the parser's have had theirs
		p.noticePreload(n)
	}
	l, ok := fetchOf(n)
	if ok && !l.sheet && l.dest != "prefetch" && !p.matches(n) || hasWord(n.Get("rel"), "preload") && !p.usable(n) {
		return
	}
	if !ok || p.fetcher == nil || p.Runtime == nil || p.JSDOM == nil {
		return
	}
	ctx, from, rt := p.loading(), p.from(n), p.Runtime
	from.module = l.module
	p.ready(l, &from)
	if l.dest == "prefetch" {
		from.turn = p.nextAhead()
	}
	s := &sheetFetch{href: l.href, from: from}
	rt.Begin()
	if l.sheet {
		p.holdLoad(1)
	}
	p.spawn(func(context.Context) {
		start := time.Now()
		b, meta, err := p.fetchSubresourceWithMeta(ctx, l.href, l.dest, from, l.accept, "", "", l.cors)
		dur := time.Since(start)
		if err == nil && l.sheet {
			s.text, s.readable, s.policy = sheetText(b), meta.URL == "" || meta.Readable, meta.ReferrerPolicy
			at := meta.URL
			if at == "" {
				at = l.href
			}
			if u, uerr := url.Parse(at); uerr == nil && u.Scheme != "" {
				s.url = u
			}
			p.fetchSheetImports(ctx, s)
		}
		rt.Post(func() {
			defer rt.Done()
			if l.sheet {
				defer p.holdLoad(-1)
			}
			if strings.HasPrefix(meta.URL, "http://") || strings.HasPrefix(meta.URL, "https://") {
				kind := strings.Replace(l.dest, "empty", "fetch", 1)
				if kind == "style" {
					kind = "stylesheet"
				}
				entry := NetworkEntry{
					Kind:       kind,
					Method:     http.MethodGet,
					URL:        meta.URL,
					Status:     meta.Status,
					Request:    meta.Request,
					DurationMS: dur.Milliseconds(),
					Bytes:      len(b),
					Referer:    meta.Referer,
					Origin:     meta.Origin,
				}
				if err != nil {
					entry.Error = err.Error()
				}
				p.AddNetwork(entry)
			}
			now, ok := fetchOf(n)
			if !ok || now != l {
				return // it names something else by now
			}
			ok = err == nil || l.dest == "prefetch" && meta.Status != 0 // whatever the server says
			if ok && l.sheet && isConnected(n) {
				sh := p.setSheet(n, p.cssOf(s))
				sh.opaque = !s.readable
				p.takeImports(sh, s)
				ok = !sh.failed
			}
			p.linkDone(n, ok)
		})
	})
}

// matches reports whether the attribute media of the link n fits the screen.
func (p *Page) matches(n *dom.Node) bool {
	media := strings.TrimSpace(n.Get("media"))
	return media == "" || !isNonScreenMedia(media) && p.screen().Matches(media)
}

// usable reports whether the link n preloads a file of a type that can be of use.
func (p *Page) usable(n *dom.Node) bool {
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	if t == "" {
		return true
	}
	switch strings.ToLower(n.Get("as")) {
	case "image":
		return p.canShow(t)
	case "script":
		return javaScript(t)
	case "style":
		return t == "text/css"
	case "font":
		return slices.Contains([]string{"font/woff", "font/woff2", "font/otf", "font/ttf", "font/sfnt"}, t)
	case "track":
		return t == "text/vtt"
	}
	return true
}

// linkDone tells scripts that what the link n names, or the style n, has loaded or failed.
func (p *Page) linkDone(n *dom.Node, ok bool) {
	event := "load"
	if !ok {
		p.sheetLost(n)
		event = "error"
	}
	_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), event, false)
}

// startLinks starts the stylesheets in a node of the document that did not hold up the
// first picture, such as those for print. It returns the links that did: they
// are there, or failed.
func (p *Page) startLinks(in *dom.Node) []*dom.Node {
	var done []*dom.Node
	in.Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "style" && n.NS == "" {
			if isNonScreenMedia(n.Get("media")) && importsIn(p.styleText(n)) {
				p.changeStyle(n, p.styleText(n))
			} else {
				done = append(done, n)
			}
			return
		}
		if isPrefetch(n) {
			if !p.prefetched[n] {
				p.loadLink(n)
			}
			return
		}
		if n.Type != dom.TypeElement || n.Tag != "link" || !hasWord(n.Get("rel"), "stylesheet") || strings.TrimSpace(n.Get("href")) == "" {
			return
		}
		if isNonScreenMedia(n.Get("media")) {
			p.loadLink(n)
			return
		}
		done = append(done, n)
	})
	return done
}
func isPrefetch(n *dom.Node) bool {
	return n.Type == dom.TypeElement && n.Tag == "link" && hasWord(n.Get("rel"), "prefetch")
}

// nextAhead is the place of a link that prefetches: they are sent in their order.
func (p *Page) nextAhead() *turn {
	t := &turn{before: p.aheadTurn, sent: make(chan struct{}), unused: make(chan struct{})}
	t.gone = sync.OnceFunc(func() { close(t.sent) })
	p.aheadTurn = t
	return t
}

// prefetchAlone starts the prefetch links in a node of a document that has no
// scripts' engine, or not yet.
func (p *Page) prefetchAlone(in *dom.Node) {
	in.Walk(func(n *dom.Node) {
		if !isPrefetch(n) || p.prefetched[n] || p.fetcher == nil {
			return
		}
		l, ok := fetchOf(n)
		if !ok || l.dest != "prefetch" {
			return
		}
		if p.prefetched == nil {
			p.prefetched = map[*dom.Node]bool{}
		}
		p.prefetched[n] = true
		ctx, from := p.loading(), p.from(n)
		from.turn = p.nextAhead()
		p.spawn(func(context.Context) {
			_, _, _ = p.fetchSubresourceWithMeta(ctx, l.href, l.dest, from, l.accept, "", "", l.cors)
		})
	})
}
