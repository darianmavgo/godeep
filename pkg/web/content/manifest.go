package content

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

// loadManifest asks for the web app manifest that n, a link of the page in a
// tab, names. Gomium has no use for it, but sites are told that it was fetched,
// and pages, in their console, that it failed, as in Chromium.
func (p *Page) loadManifest(n *dom.Node) {
	href := strings.TrimSpace(n.Get("href"))
	if href == "" || p.manifest != "" || !hasWord(n.Get("rel"), "manifest") || p.iframeDepth > 0 || p.noJS || p.fetcher == nil || p.spawn == nil {
		return
	}
	p.manifest = href
	ctx, from := p.loading(), p.from(n)
	from.cors, from.omit = true, from.crossorigin != "use-credentials"
	from.priority = "style_late" // of the same value
	p.spawn(func(context.Context) {
		_, meta, err := p.fetchSubresourceWithMeta(ctx, href, "manifest", from, "*/*", "", "", true)
		if meta.Status >= 400 && !errors.Is(err, fetch.ErrCORS) {
			p.AddConsole("error", fmt.Sprintf("Manifest fetch from %s failed, code %d", meta.URL, meta.Status))
		}
	})
}

// refused writes to the console that a site did not let the page have what it
// asked for with CORS, as Chromium does.
func (p *Page) refused(err error, dest, address string) {
	kind := dest
	switch dest {
	case "style":
		kind = "CSS stylesheet"
	case "empty":
		kind = "link element resource"
	case "track":
		kind = "text track"
	}
	p.AddNote(FromJavaScript, "error", fetch.CORSMessage(err, kind, address, p.toldOrigin()))
	p.addIssue(Issue{CORS: err, URL: address, Origin: p.toldOrigin()})
}
