package content

import (
	"net/url"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

const javascriptScheme = "javascript:"

func isJavaScript(address string) bool {
	return len(address) >= len(javascriptScheme) && strings.EqualFold(address[:len(javascriptScheme)], javascriptScheme)
}

// RunAddress runs the script in a javascript: address. A string that it comes to
// takes the document's place. The page's rules don't count for what the user has
// typed (byUser).
func (p *Page) RunAddress(address string, byUser bool) {
	address = strings.TrimSpace(address)
	if !isJavaScript(address) || p.noJS {
		return
	}
	code := string(unpercent(address[len(javascriptScheme):]))
	if strings.TrimSpace(code) == "" || !byUser && !p.inlineAllowed(nil, "script-src-elem", code, false) || p.EnsureJS() != nil {
		return
	}
	if !byUser && p.csp.TrustedTypes() {
		trusted, err := p.Runtime.Call("__trustAddress", code)
		var ok bool
		if code, ok = trusted.(string); err != nil || !ok {
			return
		}
	}
	was := p.atAddress
	p.atAddress = true
	defer func() { p.atAddress = was }()
	text, ok, err := p.Runtime.EvalText(code, p.URL)
	if err != nil {
		p.JSErrors = append(p.JSErrors, err)
	}
	if ok {
		_, _ = p.Runtime.Call("__writeAll", text)
	}
	p.FlushCanvases()
	if p.stylesDirty {
		p.RefreshStyles()
	}
}

// runInFrame runs the javascript address in the page that the iframe n shows, an
// empty one if it has none yet, and shows the text that comes out. fireLoad
// tells that n has loaded.
func (p *Page) runInFrame(n *dom.Node, address string, fireLoad func()) {
	if p.frames[n] == nil {
		p.emptyFrame(n, p.nameOf(n))
	}
	f := p.frames[n]
	p.holdLoad(1)
	p.Runtime.Post(func() {
		defer p.holdLoad(-1)
		if f == nil || p.frames[n] != f || f.page == nil || f.bridge == nil {
			fireLoad()
			return
		}
		f.load = fireLoad // for the document that it writes
		f.page.RunAddress(address, false)
		if open, _ := f.page.Runtime.Call("__isOpen"); open != true { // else document.close tells of it
			f.tellLoad()
		}
	})
}

// Leads is MayGo for the page, which gets to know in its console why it may not.
// Addresses for other apps, as mailto:, lead nowhere: there is none that has
// registered for them.
func (p *Page) Leads(to string) bool {
	to = strings.TrimSpace(to)
	s := fetch.SchemeOf(to)
	if s != "mailto" && s != "tel" && MayGo(p.URL, to) {
		return true
	}
	if s == "" {
		if u, err := url.Parse(to); err == nil {
			s = strings.ToLower(u.Scheme)
		}
	}
	switch s {
	case "data":
		p.AddConsole("error", "Not allowed to navigate top frame to data URL: "+to)
	case "", "file", "about", "blob", "view-source", "chrome", "godeep", "javascript":
		p.AddConsole("error", "Not allowed to load local resource: "+to)
	default:
		p.AddConsole("error", "Failed to launch '"+to+"' because the scheme does not have a registered handler.")
	}
	return false
}
