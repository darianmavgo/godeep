package content

import (
	"net/url"

	"godeep/pkg/web/fetch"
)

// What the person can forbid or allow a site at chrome://settings/content that no
// page asks for. The site is that in the address bar, for its frames too.
const (
	JavaScript  = "javascript"
	Images      = "images"
	Popups      = "popups" // windows without a click
	MixedScript = "mixed-script"
	Autoplay    = "autoplay"
	Cookies     = "cookies"
)

// told is what the person has said of kind for the page's site: "granted",
// "denied" or, where nobody can say, "".
func (a *asks) told(kind string) string {
	if a == nil || a.Answer == nil || a.site == "" {
		return ""
	}
	return a.Answer(a.site, kind)
}

// siteAsks is what a document at u may ask for.
func (opt *Options) siteAsks(u *url.URL, secure bool) *asks {
	if opt.IframeDepth > 0 {
		return opt.asks
	}
	a := &asks{Permissions: opt.Permissions, safe: secure}
	if (u.Scheme == "https" || u.Scheme == "http") && !opt.Opaque {
		a.site = fetch.Origin(u)
	}
	return a
}

// refuseScript notes that the page has a script that the person has forbidden.
func (p *Page) refuseScript() {
	if p.scriptsRefused || p.win == nil {
		return
	}
	p.scriptsRefused = true
	p.win.ws.ask(WindowAsk{Do: WindowScripts, Window: p.win.top()})
}
