package content

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

// Issue is something about a page that the developer tools list under Issues. One
// of its fields says what kind it is.
type Issue struct {
	Violation *fetch.Violation // of a content security policy, by the text of Node or an attribute of it
	Node      *dom.Node
	CORS      error        // why another site's answer at URL may not be read
	Quirks    *dom.Node    // the document of a frame that is shown as old pages were
	Cookie    *CookieIssue // of a script, at URL
	Mixed     string       // what an https page asked for at URL over http, as a destination of Fetch

	Waits bool // the script at URL, Line and Col has read document.cookie

	Deprecated string // what In has used at URL, Line and Col, by Chromium's name of it
	Blocked    string // why the answer from URL is kept from In, a fetch.BlockedError.Reason; Node is the frame it was for
	Sheet      error  // why the style sheet at URL didn't load, which In has asked for at By
	By         place
	In         *Page
	Rule       *css.WrongRule // of the sheet at URL, at Line and Col

	Request  string // the ID of the request, or ""
	URL      string
	Line     int // from 1
	Col      int
	Upgraded bool // Mixed is loaded over https instead; else it is blocked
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
func (p *Page) corsIssue(err error, address, origin string) {
	if !fetch.Networked(p.ctxOrBG()) {
		return
	}
	p.addIssue(Issue{CORS: err, URL: address, Origin: origin, Secure: p.secure, Space: p.space})
}

func (p *Page) addIssue(i Issue) {
	if p = p.tells(); p == nil {
		return
	}
	if p.onIssue != nil {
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
	r := cookies.Asked{URL: u, Partition: p.partition(u), SameSite: true}
	p.cookieIssues(u, true, p.fetcher.Cookies.NotesOnSet(r, http.Header{"Set-Cookie": {line}}))
}

// scriptReadsCookies is told that a script asks for document.cookie, which it waits for.
func (p *Page) scriptReadsCookies(u *url.URL) {
	if file, line, col, ok := p.Runtime.Where(); ok {
		if at, err := url.Parse(file); err != nil || at.Scheme == "" {
			file = p.URL
		}
		p.addIssue(Issue{Waits: true, URL: file, Line: line, Col: col})
	}
	r := cookies.Asked{URL: u, Partition: p.partition(u), SameSite: true}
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
	} else if file, line, col, ok := p.Runtime.Where(); ok {
		if i.Line, i.Col = line, col; !strings.HasPrefix(file, "about:") && fetch.SchemeOf(file) != "" {
			i.URL = file
		}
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

func (p *Page) mixedIssue(page, at *url.URL, dest string, upgraded bool) {
	p.addIssue(Issue{Mixed: dest, URL: at.String(), Page: page.String(), Upgraded: upgraded})
}
