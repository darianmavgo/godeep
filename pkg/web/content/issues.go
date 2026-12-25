package content

import (
	"net/http"
	"net/url"
	"slices"

	"godeep/pkg/web/cookies"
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

	URL      string
	Line     int // from 1
	Col      int
	Upgraded bool // Mixed is loaded over https instead; else it is blocked
	Page     string
	Origin   string
	Secure   bool   // with CORS, that the page is a secure context
	Space    string // and where it came from: loopback, local or "" for public
}

const maxIssues = 1000 // InspectorIssueStorage

// issues are those of a page and its workers; guarded by devtoolsMu.
type issues struct {
	list []Issue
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
func (p *Page) corsIssue(err error, address, origin string) {
	i := Issue{CORS: err, URL: address, Origin: origin, Secure: p.secure}
	if u, err := url.Parse(origin); err == nil {
		i.Space = fetch.HostSpace(u.Hostname())
	}
	p.addIssue(i)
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

func (p *Page) mixedIssue(page, at *url.URL, dest string, upgraded bool) {
	p.addIssue(Issue{Mixed: dest, URL: at.String(), Page: page.String(), Upgraded: upgraded})
}
