package content

import (
	"net/url"

	"godeep/pkg/web/fetch"
)

// networkForScripts is what the developer tools say that navigator.onLine and
// navigator.connection have, or nil.
func (p *Page) networkForScripts() any {
	n := fetch.NetworkOf(p.ctxOrBG())
	if n == nil {
		return nil
	}
	host := ""
	if u, err := url.Parse(p.URL); err == nil {
		host = u.Hostname()
	}
	kind, rtt, down := n.Shown(host)
	return []any{!n.Offline, kind, rtt, down}
}

// NetworkChanged tells p, its frames and its workers that fetch.NetworkOf has changed.
func (p *Page) NetworkChanged() {
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__networkChanged")
	}
	for _, f := range p.frames {
		if f.page != nil {
			f.page.NetworkChanged()
		}
	}
	for _, w := range p.workers {
		w.tell(func(sub *Page) { sub.NetworkChanged() })
	}
}
