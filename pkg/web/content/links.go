package content

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/dom"
)

// linkFetch is what a link element downloads: a stylesheet, or a file it
// preloads.
type linkFetch struct {
	href, dest, accept string
	timeout            time.Duration
	cors, sheet        bool
}

// fetchOf reports what the link n downloads, if anything.
func fetchOf(n *dom.Node) (linkFetch, bool) {
	l := linkFetch{href: strings.TrimSpace(n.Get("href")), accept: "*/*", timeout: sheetTimeout}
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
	}
	switch l.dest {
	case "style":
		l.accept = "text/css,*/*;q=0.1"
	case "script":
		l.timeout = scriptTimeout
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
	l, ok := fetchOf(n)
	if !ok || p.fetcher == nil || p.Runtime == nil || p.JSDOM == nil {
		return
	}
	ctx, from, rt := p.ctxOrBG(), p.from(n), p.Runtime
	rt.Begin()
	if l.sheet {
		p.holdLoad(1)
	}
	p.spawn(func(context.Context) {
		start := time.Now()
		b, meta, err := p.fetchSubresourceWithMeta(ctx, l.href, l.dest, from, l.accept, l.timeout, "", "", l.cors)
		dur := time.Since(start)
		rt.Post(func() {
			defer rt.Done()
			if l.sheet {
				defer p.holdLoad(-1)
			}
			if strings.HasPrefix(meta.URL, "http://") || strings.HasPrefix(meta.URL, "https://") {
				kind := l.dest
				if kind == "style" {
					kind = "stylesheet"
				}
				entry := NetworkEntry{
					Kind:       kind,
					Method:     http.MethodGet,
					URL:        meta.URL,
					Status:     meta.Status,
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
			if err == nil && l.sheet && isConnected(n) {
				txt := sheetText(b)
				if u, uerr := url.Parse(meta.URL); uerr == nil && u.Scheme != "" {
					if p.cssReferrers == nil {
						p.cssReferrers = map[string]cssReferrer{}
					}
					txt = rewriteStylesheetURLs(txt, u, meta.ReferrerPolicy, p.cssReferrers)
				}
				p.setSheet(n, txt).opaque = meta.URL != "" && !meta.Readable
			}
			p.linkDone(n, err == nil)
		})
	})
}

// linkDone tells scripts that what the link n names has loaded or failed.
func (p *Page) linkDone(n *dom.Node, ok bool) {
	event := "load"
	if !ok {
		event = "error"
	}
	_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), event, false)
}

// startLinks starts the stylesheets of the document that did not hold up its
// first picture, such as those for print. It returns the links that did: they
// are there, or failed.
func (p *Page) startLinks() []*dom.Node {
	var done []*dom.Node
	p.Doc.Walk(func(n *dom.Node) {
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
