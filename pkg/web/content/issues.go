package content

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"

	"godeep/pkg/web/cookies"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// Issue is something about a page that the developer tools list under Issues. One
// of its fields says what kind it is.
type Issue struct {
	Violation *fetch.Violation // of a content security policy, by the text of Node or an attribute of it
	Node      *dom.Node
	CORS      error        // why another site's answer at URL may not be read
	Quirks    *dom.Node    // a document that is shown as old pages were
	Cookie    *CookieIssue // of a script, at URL
	Mixed     string       // what an https page asked for at URL over http, as a destination of Fetch

	Waits bool // the script at URL, Line and Col has read document.cookie

	Deprecated string // what In has used at URL, Line and Col, by Chromium's name of it
	Blocked    string // why the answer from URL is kept from In, a fetch.BlockedError.Reason; Node is the frame it was for
	Sheet      error  // why the style sheet at URL didn't load, which In has asked for at By
	By         place
	In         *Page
	Rule       *css.WrongRule // of the sheet at URL, at Line and Col

	Request string // the ID of the request, or ""
	URL     string
	Shares  string // what a script did with shared memory in a page that isn't isolated: a SharedArrayBufferIssueType
	Skipped bool   // the user has done nothing at URL, which a script leaves for another entry of the history

	Early  string // the CorsError of a fetch() of URL that fails before it is sent; Scheme is one it can't have
	Scheme string
	ID     string // of the issue
	File   string // where the script is that asked

	SheetRule [2]int // where the @import rule is that asked for Sheet, for tools that read style sheets

	Script   int // the number of the script at URL, if that is one
	Line     int // from 1
	Col      int
	Resolved string // what became of Mixed: a MixedContentResolutionStatus
	Page     string
	Forms    bool // the document of In is all there, and may have forms with mistakes
	Origin   string
	Secure   bool   // with CORS, that the page is a secure context
	Space    string // and where it came from: loopback, local or "" for public
}

// FormsThere reports whether the document is all there, so that its forms can be looked
// at. An Issue with Forms has said so.
func (p *Page) FormsThere() bool { return p.formsThere }

// SheetIssue notes that a rule of the sheet at address is wrong, which the tools find
// out as they read it. The place counts from 1.
func (p *Page) SheetIssue(r css.WrongRule, address string, line, col int) {
	p.addIssue(Issue{Rule: &r, In: p, URL: address, Line: line, Col: col})
}

func (p *Page) formsCome() {
	p.formsThere = true
	if at := p.Address(); p.Doc != nil && at != "" && at != aboutBlank && p.Doc.LineQuirks() {
		p.addIssue(Issue{Quirks: p.Doc, In: p})
	}
	p.addIssue(Issue{Forms: true, In: p})
}

const maxIssues = 1000 // InspectorIssueStorage

// issues are those of a page and its workers; guarded by devtoolsMu.
type issues struct {
	list []Issue
	old  map[string]bool // Deprecated ones
	told map[int]func(Issue)
	next int
}

// WatchIssues returns the issues there have been, and has fn called with each new
// one until stop is. That may be on any goroutine, but for Quirks and Node, and fn
// must not call the page. Those of frames are among them.
func (p *Page) WatchIssues(fn func(Issue)) (before []Issue, stop func()) {
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if p.issues.told == nil {
		p.issues.told = map[int]func(Issue){}
	}
	id := p.issues.next
	p.issues.next++
	p.issues.told[id] = fn
	return slices.Clone(p.issues.list), func() {
		p.devtoolsMu.Lock()
		defer p.devtoolsMu.Unlock()
		delete(p.issues.told, id)
	}
}

// corsIssue is that an answer from address may not be read by origin.
// Chromium has the network service say so, which only does while the tools look at the
// requests: it isn't told later either (NetworkServiceDevToolsObserver::OnCorsError).
//
// It returns the issue's ID, which the error has in either case.
func (p *Page) corsIssue(err error, address, origin string) string {
	id := fetch.NewID()
	if !fetch.Networked(p.ctxOrBG()) {
		return id
	}
	p.addIssue(Issue{CORS: err, URL: address, Origin: origin, Secure: p.secure, Space: p.space, ID: id})
	return id
}

func (p *Page) addIssue(i Issue) {
	if p = p.tells(); p == nil {
		return
	}
	// A target of its own has issues of its own. Those of cookies, which the browser's process
	// finds, come to the page around it while no client is with it (cookieissues.txt).
	if p.onIssue != nil && (p.inspected == nil || i.Cookie != nil && !p.inspected.attached()) {
		p.onIssue(i)
		return
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if i.Forms { // whoever comes later looks at the page
		for _, fn := range p.issues.told {
			fn(i)
		}
		return
	}
	if name := i.Deprecated; name != "" { // each is told once
		if p.issues.old[name] {
			return
		}
		if p.issues.old == nil {
			p.issues.old = map[string]bool{}
		}
		p.issues.old[name] = true
	}
	if len(p.issues.list) == maxIssues {
		p.issues.list = slices.Delete(p.issues.list, 0, 1)
	}
	p.issues.list = append(p.issues.list, i)
	for _, fn := range p.issues.told {
		fn(i)
	}
}

// CookieIssue is a cookie that a script has made (Set) or read.
type CookieIssue struct {
	cookies.Note
	Set  bool
	Site string // see fetch.CookieStep
}

// scriptSetsCookie is told of what a script gives document.cookie, before it is stored.
func (p *Page) scriptSetsCookie(u *url.URL, line string) {
	if c := cookies.Parse(line); c == nil || c.HttpOnly {
		return
	}
	r := cookies.Asked{URL: u, Partition: p.cookiesOf(u), SameSite: true}
	p.cookieIssues(u, true, p.fetcher.Cookies.NotesOnSet(r, http.Header{"Set-Cookie": {line}}))
}

// scriptWaitsForCookies is told that a script asks for document.cookie.
func (p *Page) scriptWaitsForCookies() {
	if file, script, line, col := p.Runtime.ScriptAt(); script != 0 {
		p.addIssue(Issue{Waits: true, URL: file, Script: script, Line: line, Col: col})
	}
}

// sharingIssue is told that a script of a page that isn't isolated has made memory that
// threads can share, or (sent) would have another thread have it.
func (p *Page) sharingIssue(sent bool) {
	i := Issue{Shares: "CreationIssue", In: p}
	if i.URL, i.Script, i.Line, i.Col = p.Runtime.ScriptAt(); i.Script == 0 {
		return
	}
	if sent {
		i.Shares = "TransferIssue"
	} else if p.sharedMade {
		return
	}
	p.addIssue(i)
	if !sent {
		p.sharedMade = true
		p.deprecated("SharedArrayBufferConstructedWithoutIsolation", nil)
	}
}

// earlyIssue notes why a fetch() of u fails before anything is sent, if it does
// (blink's FetchLoaderBase::Start), and returns the issue's ID and why, or "" for none.
func (p *Page) earlyIssue(u *url.URL, mode, redirect, origin string) (id, why string) {
	if u.Scheme == "data" || u.Scheme == "blob" || origin != "" && fetch.Origin(u) == origin {
		return "", ""
	}
	i := Issue{In: p, Origin: origin, URL: u.String(), ID: fetch.NewID()}
	switch http := u.Scheme == "http" || u.Scheme == "https"; {
	case mode == "same-origin":
		i.Early, why = "DisallowedByMode", "Request mode is \"same-origin\" but the URL's origin is not same as the request origin "+origin+"."
	case mode == "no-cors" && redirect != "follow":
		i.Early, why = "NoCorsRedirectModeNotFollow", "Request mode is \"no-cors\" but the redirect mode is not \"follow\"."
	case !http:
		i.Early, i.Scheme, why = "CorsDisabledScheme", u.Scheme, "URL scheme \""+u.Scheme+"\" is not supported."
	default:
		return "", ""
	}
	if u.Path == "" && u.Host != "" {
		at := *u
		at.Path = "/"
		i.URL = at.String()
	}
	i.File, i.Script, i.Line, i.Col = p.Runtime.ScriptAt()
	p.addIssue(i)
	return i.ID, why
}

// scriptReadsCookies is told which cookies a script has asked for.
func (p *Page) scriptReadsCookies(u *url.URL) {
	r := cookies.Asked{URL: u, Partition: p.cookiesOf(u), SameSite: true}
	if _, cross := cookies.TopSite(r.Partition); !cross {
		return // nothing can be wrong with those
	}
	all, _ := p.fetcher.Cookies.Consider(r)
	all = slices.DeleteFunc(all, func(c cookies.Considered) bool { return c.HttpOnly || slices.Contains(p.cookiesTold, c.Name) })
	for _, c := range all {
		p.cookiesTold = append(p.cookiesTold, c.Name) // once is enough
	}
	p.cookieIssues(u, false, cookies.NotesOn(r, all))
}

func (p *Page) cookieIssues(u *url.URL, set bool, notes []cookies.Note) {
	site := ""
	if !p.crossSiteFrame {
		site = fetch.SiteFor(p.top)
	}
	for _, n := range notes {
		p.addIssue(Issue{Cookie: &CookieIssue{Note: n, Set: set, Site: site}, URL: u.String()})
	}
}

// blockedIssue notes err if it is that the answer to req is kept from p; frame is what
// it was for, if that is a frame. It runs on any goroutine.
func (p *Page) blockedIssue(err error, address string, frame *dom.Node) {
	if e := (*fetch.BlockedError)(nil); errors.As(err, &e) {
		p.addIssue(Issue{Blocked: e.Reason, In: p, URL: address, Node: frame, Request: fetch.RequestOf(err)})
	}
}

// deprecated notes that p uses something it should not any more: the script that runs,
// or else el, which the parser has made.
func (p *Page) deprecated(name string, el *dom.Node) {
	i := Issue{Deprecated: name, In: p, URL: p.Address()}
	if el != nil && p.fromParser(el) {
		i.Line, i.Col = int(el.Line)+1, int(el.Col)+1
	} else if p.Runtime == nil {
	} else if file, script, line, col := p.Runtime.ScriptAt(); script != 0 {
		i.URL, i.Script, i.Line, i.Col = file, script, line, col
	}
	p.addIssue(i)
}

// Place is where something in a file is, from 1; Line is 0 if that isn't known.
func (at place) Place() (file string, line, col int) { return at.file, at.line, at.col }

// sheetPlace is where el asks for a style sheet: after its tag, or for what a style
// element imports after its end tag.
func (p *Page) sheetPlace(el *dom.Node) place {
	at := place{file: p.Address()}
	if !p.fromParser(el) {
		return at
	}
	if at.line, at.col = int(el.Line)+1, int(el.Col)+1; el.Tag == "style" {
		text := styleText(el)
		if n := strings.LastIndexByte(text, '\n'); n >= 0 {
			at.line, at.col, text = at.line+strings.Count(text, "\n"), 1, text[n+1:]
		}
		at.col += len(utf16.Encode([]rune(text))) + len("</style>")
	}
	return at
}

// What becomes of something that an https page asks for over http (MixedContentResolutionStatus).
const (
	mixedBlocked  = "MixedContentBlocked"
	mixedUpgraded = "MixedContentAutomaticallyUpgraded"
	mixedWarning  = "MixedContentWarning"
)

// mixedIssue notes that p asks for at over http with the request of that ID, "" for none.
// page is p's own address, or that of the page around it if p is over http.
func (p *Page) mixedIssue(page, at *url.URL, dest, resolved, request string) {
	in := p
	for in.boss != nil {
		in = in.boss
	}
	by := page.String()
	if top := in.top; top != nil && top.Scheme == "https" && in.FrameID() != "" {
		if by = top.String(); !fetch.SameSite(top, page) { // of a page in another process only the origin is known
			by = fetch.Origin(top) + "/"
		}
	}
	p.addIssue(Issue{Mixed: dest, In: in, URL: at.String(), Page: by, Resolved: resolved, Request: request})
}

// noticeForm tells of a form's action over http.
func (p *Page) noticeForm(n *dom.Node, action string) {
	page := p.securePage()
	if page == nil || p.Base == nil || p.csp.Upgrades() {
		return
	}
	if u, err := url.Parse(strings.TrimSpace(action)); err == nil {
		if u = fetch.Resolve(p.Base, u); action != "" && fetch.Mixed(page, u) {
			p.mixedIssue(page, u, "form", mixedWarning, "")
		}
	}
}
