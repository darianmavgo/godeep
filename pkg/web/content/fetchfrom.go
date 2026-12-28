package content

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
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
	tag         string // of the element
	module      bool   // a module script,
	kind        string // of the type that its import asks for: "", "json" or "text"
	cors        bool   // it has the attribute crossorigin,
	omit        bool   // without cookies, even to its own site
	crossorigin string // with this value
	integrity   string
	policy      string // the referrer policy
	csp         fetch.CSPs
	nonce       string
	dynamic     bool                         // a script made it, not the parser
	preload     bool                         // it is a link with rel=preload
	charset     string                       // the attribute of that name
	priority    string                       // fetch.Request.Priority
	begun       time.Time                    // but for pictures, which start a moment later
	turn        *turn                        // among the files of the document, or nil
	blocking    bool                         // nothing is painted before it is there
	answered    func(*fetch.Response, error) // gets the answer as it came, if set
	at          place                        // who asked, for reports of its policy
	by          *fetch.Initiator             // and for the developer tools, if they listen
	refusedBy   *fetch.Initiator             // by for a request that a rule of the page stops: what is ahead of the parser isn't then
	sheetAt     place                        // who asked for a style sheet, for issues of it
	sheetRule   [2]int                       // the line and column of the @import in a file that asked, from 1
	parsed      bool                         // the parser made the element
}

// docInfo is what a request says of the document it comes from.
type docInfo struct {
	policy  string   // the referrer policy
	url     *url.URL // not changed once it's here
	base    *url.URL // likewise
	charset string
	quirks  bool // it has no doctype
}

// from describes el (nil for none) and the page as they are now. Only the
// page's goroutine may call it.
func (p *Page) from(el *dom.Node) fetchFrom {
	f := fetchFrom{doc: p.docNow()}
	f.policy = f.doc.policy
	f.csp = p.policiesFor(el)
	f.by = p.initiatedBy(el)
	p.byParser(f.by)
	if el == nil {
		return f
	}
	if f.by != nil && el.Tag == "img" && strings.HasPrefix(strings.TrimSpace(el.Get("src")), "data:") {
		f.by = p.startedBy(el, true)
	}
	if f.by != nil && f.by.Type == "parser" && el.Tag == "style" { // what it imports is asked for once the parser is through with it
		f.by.Line, f.by.Col = endOf(el)
	}
	if f.by != nil && f.by.Type == "parser" && (len(f.csp) > 0 || p.securePage() != nil) {
		switch el.Tag {
		case "script":
			by := *f.by
			by.Line, by.Col = endOf(el)
			f.refusedBy = &by
		case "img":
			f.refusedBy = p.startedBy(el, true)
		}
	}
	f.parsed = p.fromParser(el)
	if f.tag = el.Tag; el.Tag == "link" || el.Tag == "style" {
		f.sheetAt = p.sheetPlace(el)
	}
	if len(f.csp) > 0 && (el.Tag != "script" || !p.fromParser(el)) { // those of the document are asked for ahead of the parser
		f.at = p.askedAt(el)
	}
	if f.turn = p.turns[el]; f.turn != nil {
		delete(p.turns, el)
		f.blocking = blocksPainting(el)
	}
	if first := p.preloadBefore(el); f.by != nil && f.by.Type == "parser" && first != nil {
		f.by.Line, f.by.Col, f.by.Preload = int(first.Line)+1, int(first.Col)+1, true
	}
	if f.by != nil {
		f.by.Blocks = p.blocksAs(el)
		if el.Tag == "link" {
			f.by.Preload = f.by.Preload || hasWord(el.Get("rel"), "preload") || hasWord(el.Get("rel"), "modulepreload")
		}
	}
	if !el.IsPicture() {
		f.begun = time.Now()
	}
	f.dynamic = el.Tag == "link" // as a preload counts, whoever put it there
	f.preload = el.Tag == "link" && hasWord(el.Get("rel"), "preload") && !hasWord(el.Get("rel"), "stylesheet")
	if f.preload {
		p.preloadUse.any.Store(true)
	}
	f.nonce = strings.TrimSpace(el.Get("nonce"))
	f.module = el.Tag == "script" && strings.EqualFold(strings.TrimSpace(el.Get("type")), "module")
	_, f.cors = el.Attr["crossorigin"]
	f.crossorigin = strings.ToLower(strings.TrimSpace(el.Get("crossorigin")))
	f.charset = el.Get("charset")
	f.priority = p.priorityOf(el)
	f.integrity = strings.TrimSpace(el.Get("integrity"))
	if rp := fetch.ParseReferrerPolicy(el.Get("referrerpolicy")); rp != "" {
		f.policy = rp
	}
	return f
}

// docNow describes the document as it is now, also for docSeen. Only the
// page's goroutine may call it.
func (p *Page) docNow() docInfo {
	p.upgrades.Store(p.csp.Upgrades())
	d := docInfo{policy: p.referrerPolicy(), url: p.documentURL(), base: p.Base, charset: p.charset, quirks: quirky(p.Doc)}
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

// securePage is the https address that p, or what has started it, has; or nil.
func (p *Page) securePage() *url.URL {
	for ; p != nil; p = p.boss {
		if u := p.siteURL(p.docSeen().url); u != nil && u.Scheme == "https" {
			return u
		}
	}
	return nil
}

func (p *Page) mixedAllowed() bool {
	switch p.asks.told(MixedScript) {
	case "granted":
		return true
	case "denied":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.mixed-script") == "allow"
}

// secured is u as p may ask for it, once its policy has had its say: a page over
// https gets pictures and media over https, and may not ask for the rest over http.
func (p *Page) secured(u *url.URL, dest string) (*url.URL, error) {
	return p.securedAs(u, dest, func(error) string { return "" })
}

// securedAs is secured for a request that the developer tools show: name gives its ID,
// also if err is why it isn't made.
func (p *Page) securedAs(u *url.URL, dest string, name func(err error) string) (*url.URL, error) {
	if u.Scheme != "http" && u.Scheme != "ws" {
		return u, nil
	}
	page := p.securePage()
	if page == nil {
		return u, nil
	}
	warn := func() {
		if fetch.Mixed(page, u) {
			p.mixedIssue(page, u, dest, mixedWarning, name(nil))
		}
	}
	if p.mixedAllowed() {
		warn()
		return u, nil
	}
	switch dest {
	case "image", "audio", "video":
		if net.ParseIP(strings.Trim(u.Hostname(), "[]")) == nil {
			up := fetch.Upgraded(u)
			if up.Scheme != u.Scheme {
				p.mixedIssue(page, u, dest, mixedUpgraded, name(nil))
			}
			return up, nil
		}
	case "":
		dest = "empty"
	}
	what := dest
	if dest == "xhr" {
		what = "empty"
	}
	err := fetch.CheckMixedContent(page, u, what)
	if err != nil {
		p.mixedIssue(page, u, dest, mixedBlocked, name(err))
	} else {
		warn()
	}
	return u, err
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
	if f.omit {
		return "cors", "omit"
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

// chosenReferrer is the Referer of a script's request for u, whose arguments a
// have what it chose: after the cache mode its referrer ("" for none,
// about:client for the document) and its policy ("" for the document's).
func (p *Page) chosenReferrer(u *url.URL, a []any) string {
	if len(a) < 13 || a[11] == nil || a[12] == nil {
		return p.referrerFor(u)
	}
	from, policy := fmt.Sprint(a[11]), fmt.Sprint(a[12])
	if from == "" {
		return ""
	}
	d := p.docNow()
	if policy != "" {
		d.policy = policy
	}
	if from != "about:client" {
		at, err := url.Parse(from)
		if err != nil || d.url == nil || !fetch.SameOrigin(at, d.url) {
			return ""
		}
		d.url = at
	}
	return d.referrerFor(u)
}

// chosenPolicy is the referrer policy of what a script asks for with a.
func (p *Page) chosenPolicy(a []any) string {
	if len(a) > 12 && a[12] != nil {
		if policy := fmt.Sprint(a[12]); policy != "" {
			return policy
		}
	}
	return p.docNow().policy
}

// stopsParser reports whether the parser waits for the script el.
func stopsParser(el *dom.Node) bool {
	return !el.HasAttr("async") && !el.HasAttr("defer") && !strings.EqualFold(strings.TrimSpace(el.Get("type")), "module")
}

// blocksAs is what Chromium calls the hold that el, which has a file, has on painting:
// ComputePendingSheetTypeAndRenderBlockingBehavior, the preload scanner and ScriptLoader.
func (p *Page) blocksAs(el *dom.Node) string {
	sheet := el.Tag == "style" || el.Tag == "link" && hasWord(el.Get("rel"), "stylesheet")
	parsed, asked := p.fromParser(el), hasWord(el.Get("blocking"), "render")
	switch {
	case !sheet && el.Tag == "link":
		return "NonBlocking"
	case !sheet && el.Tag != "script":
		return ""
	case sheet && (!p.matches(el) || hasWord(el.Get("rel"), "alternate")):
		return "NonBlocking"
	case parsed && (sheet || stopsParser(el)):
		for n := el.Parent; n != nil; n = n.Parent {
			if n.Tag == "body" {
				return "InBodyParserBlocking"
			}
		}
		return "Blocking"
	case asked:
		return "Blocking"
	case sheet:
		return "NonBlockingDynamic"
	case parsed && el.HasAttr("async"):
		return "PotentiallyBlocking"
	}
	return "NonBlocking"
}

// blocksPainting reports whether el, which the parser made, is a style sheet or a
// script in the head that the first painting waits for.
func blocksPainting(el *dom.Node) bool {
	switch el.Tag {
	case "link":
		if !slices.Contains(strings.Fields(strings.ToLower(el.Get("rel"))), "stylesheet") {
			return false
		}
	case "script":
		if !stopsParser(el) {
			return false
		}
	default:
		return false
	}
	for n := el.Parent; n != nil; n = n.Parent {
		if n.Tag == "head" {
			return true
		}
	}
	return false
}
