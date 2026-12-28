package gomiumgio

import (
	"net/url"
	"strings"

	"godeep/apps/gomium"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// signInWatch is what the sign-in log has of a tab's page.
type signInWatch struct {
	page  *content.Page
	where string
	rev   uint64
	said  int             // the last console entry that is in the log
	seen  map[string]bool // answers that were on the page
}

// answers are what sign-in pages tell people when it doesn't go on. The log
// has which one was shown, and nothing else that a page says.
var answers = []string{
	"This browser or app may not be secure", "Couldn’t sign you in", "Try using a different browser",
	"Couldn’t find your Google Account", "Enter a valid email or phone number", "Wrong password", "Wrong code",
	"Something went wrong", "Too many failed attempts", "Verify it’s you", "Confirm you’re not a robot",
	"Turn on JavaScript", "Cookies are disabled", "The login information you entered is incorrect",
	"This request has expired",
}

// watchSignIn writes to the sign-in log what the page shown says of a sign-in:
// a new address, which scripts can set without a request, errors of the
// console, and the answers above.
func (w *Tab) watchSignIn() {
	p, log := w.web.page, w.win.profile.signIns
	if p == nil || log == nil {
		return
	}
	u, err := url.Parse(p.URL)
	if err != nil || !gomium.AtSignIn(u) {
		return
	}
	s := &w.signIn
	if s.page != p {
		*s = signInWatch{page: p}
	}
	where := gomium.SafeAddress(u)
	if where != s.where {
		s.where, s.seen = where, map[string]bool{}
		f := w.win.profile.fetcher
		log.Add(gomium.SignInStep{What: "page", Where: where, Driven: f.Automated != nil && f.Automated(p.Opened())})
	}
	if rev, errs, _ := p.TelemetrySummary(); rev != s.rev {
		s.rev = rev
		if errs > 0 {
			for _, c := range p.ConsoleSnapshot() {
				if c.ID > s.said && c.Level == "error" {
					log.Add(gomium.SignInStep{What: "console", Where: where, Text: gomium.SafeText(c.Text)})
				}
				s.said = max(s.said, c.ID)
			}
		}
	}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.TypeText {
			for _, a := range answers {
				if s.seen[a] || !strings.Contains(strings.ReplaceAll(n.Text, "'", "’"), a) {
					continue
				}
				if _, _, ww, h, ok := p.Rect(n.Parent); ok && ww > 1 && h > 1 {
					s.seen[a] = true
					log.Add(gomium.SignInStep{What: "says", Where: where, Text: a})
				}
			}
			return
		}
		if n.Tag == "script" || n.Tag == "style" || n.Tag == "template" {
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
}
