package content

import (
	"net/url"
	"strings"
	"sync"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

// Downloads run on other goroutines, while scripts change the document on the
// page's. Reading an element there at the same time isn't an error to recover
// from: two goroutines in one map stop the whole program, and on the Mac the
// machine. So a download gets a fetchFrom, made on the page's goroutine, and
// no node.

// fetchFrom is what a download needs to know of the element that asks for it,
// and of its page.
type fetchFrom struct {
	doc         docInfo
	module      bool   // a module script
	cors        bool   // it has the attribute crossorigin,
	crossorigin string // with this value
	integrity   string
	policy      string // the referrer policy
	csp         fetch.CSPs
	nonce       string
	dynamic     bool   // a script made it, not the parser
	charset     string // the attribute of that name
}

// docInfo is what a request says of the document it comes from.
type docInfo struct {
	policy  string   // the referrer policy
	url     *url.URL // not changed once it's here
	base    *url.URL // likewise
	charset string
}

// from describes el (nil for none) and the page as they are now. Only the
// page's goroutine may call it.
func (p *Page) from(el *dom.Node) fetchFrom {
	f := fetchFrom{doc: p.docNow()}
	f.policy = f.doc.policy
	f.csp = p.policiesFor(el)
	if el == nil {
		return f
	}
	f.dynamic = el.Tag == "link" // as a preload counts, whoever put it there
	f.nonce = strings.TrimSpace(el.Get("nonce"))
	f.module = el.Tag == "script" && strings.EqualFold(strings.TrimSpace(el.Get("type")), "module")
	_, f.cors = el.Attr["crossorigin"]
	f.crossorigin = strings.ToLower(strings.TrimSpace(el.Get("crossorigin")))
	f.charset = el.Get("charset")
	f.integrity = strings.TrimSpace(el.Get("integrity"))
	if rp := fetch.ParseReferrerPolicy(el.Get("referrerpolicy")); rp != "" {
		f.policy = rp
	}
	return f
}

// docNow describes the document as it is now, also for docSeen. Only the
// page's goroutine may call it.
func (p *Page) docNow() docInfo {
	d := docInfo{policy: p.referrerPolicy(), url: p.documentURL(), base: p.Base, charset: p.charset}
	p.docInfo.Store(&d)
	return d
}

// docSeen describes the document as docNow last did, on any goroutine.
func (p *Page) docSeen() docInfo {
	if d := p.docInfo.Load(); d != nil {
		return *d
	}
	return docInfo{}
}

func (d docInfo) referrerFor(target *url.URL) string {
	if d.url == nil {
		return ""
	}
	return fetch.ReferrerForPolicy(d.policy, d.url, target)
}

// subresourceCORS returns the Fetch mode ("cors" or "no-cors") and the
// credentials mode.
func (f *fetchFrom) subresourceCORS() (mode, credentials string) {
	if !f.module && !f.cors {
		return "no-cors", "include"
	}
	if f.crossorigin == "use-credentials" {
		return "cors", "include"
	}
	return "cors", "same-origin"
}

// sameOrigin reports whether u is of the document's origin. Its <base> has no
// part in that.
func (p *Page) sameOrigin(u *url.URL) bool {
	return p.origin != "" && p.origin != "null" && fetch.Origin(u) == p.origin
}

// initiator is the origin that requests of the page are made for: "null" for
// a file, and "" for Gomium's own pages, which may ask for anything.
func (p *Page) initiator() string {
	if p.origin != "" {
		return p.origin
	}
	if u := p.documentURL(); u != nil && u.Scheme == "godeep" {
		return ""
	}
	return "null"
}

// sessionMu guards the sessionStorage maps: a page shares its own with the
// frames in it, which run on other goroutines.
var sessionMu sync.Mutex
