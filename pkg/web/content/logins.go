package content

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// Signing in with saved passwords, by Chromium 162's rules
// (components/password_manager/core/browser, components/autofill/content/
// renderer/password_autofill_agent.cc). A page is shown filled in, but what is
// filled in isn't there for its scripts until the person has clicked in the page
// or pressed a key: till then it is only in Node.Suggested.

// Login is an account at a site. It prints without its password.
type Login struct{ Username, Password string }

func (Login) String() string   { return "a login" }
func (Login) GoString() string { return "a login" }

// SignIn is what a page was given to sign in with.
type SignIn struct {
	Login
	Origin     string // of the page or the frame
	Old        string // the password that a form for a new one asks for too
	Action     string // where the form goes, without what follows a ?
	User, Pass string // the names of its fields
	Foreign    bool   // in a frame of another origin than the page's
}

func (SignIn) String() string   { return "a sign-in" }
func (SignIn) GoString() string { return "a sign-in" }

// Passwords are the saved ones.
type Passwords interface {
	// Logins are those for an origin, the one used last first. It is called on
	// a goroutine of its own, only for a page that asks for a password.
	Logins(ctx context.Context, origin string) []Login
	// Sent is told that a form with a password was sent, on the page's
	// goroutine. done: it has worked, as far as one can see, and no other page
	// comes. Else that shows with the next page (Page.AsksAgain).
	Sent(s SignIn, done bool)
}

// logins is what a page knows of that.
type logins struct {
	look    bool      // the page has changed since the last look
	next    time.Time // not before
	asked   bool
	got     chan []Login
	known   []Login
	touched bool               // the person has used this very document
	held    []*dom.Node        // fields with a suggested value
	filled  map[*dom.Node]bool // password fields that are done with
	secret  map[*dom.Node]bool // fields that had the type password once
	after   *SignIn            // in a frame: what was sent from the page before this one
	tell    func(SignIn)       // in a frame: has the next page get it
	last    *SignIn            // what the person has put into a form
	at      loginForm          // that form
	answers int64              // how many requests had been answered then
}

const loginLook = 200 * time.Millisecond

// loginForm are the fields of a form that matter.
type loginForm struct {
	form            *dom.Node // nil: they are in none
	user, pass, new *dom.Node
}

// Chromium's kCardCvcRe and kOneTimePwdRe, for the names of fields that ask for
// no password although they hide what is typed.
var noPassword = regexp.MustCompile(`(?i)verification|card.?identification|security.?code|card.?code|security.?value|security.?number|card.?pin|c-v-v|cvn|cvv|cvc|csc|cvd|ccv|\bcid\b|cccid|one.?time|sms.?(code|token|password|pwd|pass)|\botp\b|2fa`)

// signFields are the fields for text in the document, its shadow trees too.
func (p *Page) signFields() (all []*dom.Node, any bool) {
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag == "input" && n.NS == "" {
			switch forms.Type(n) {
			case "password":
				if p.logins.secret == nil {
					p.logins.secret = map[*dom.Node]bool{}
				}
				p.logins.secret[n], any = true, true
				all = append(all, n)
			case "text", "email", "tel", "url", "number", "search":
				any = any || p.logins.secret[n]
				all = append(all, n)
			}
		}
		if n.ShadowRoot != nil {
			walk(n.ShadowRoot)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(p.Doc)
	return all, any
}

// loginForms are the forms with a password. sent: only what is filled in counts.
func (p *Page) loginForms(sent bool) (out []loginForm) {
	all, any := p.signFields()
	if !any {
		return nil
	}
	of := map[*dom.Node][]*dom.Node{}
	var order []*dom.Node
	for _, n := range all {
		f := forms.Form(n)
		if of[f] == nil {
			order = append(order, f)
		}
		of[f] = append(of[f], n)
	}
	for _, f := range order {
		if l := p.parseLogin(of[f], sent); l.pass != nil || l.new != nil {
			l.form = f
			out = append(out, l)
		}
	}
	return out
}

func (p *Page) seenField(n *dom.Node) bool {
	_, _, w, h, ok := p.Rect(n)
	st := p.Styles[n]
	return ok && w > 0 && h > 0 && (st == nil || st.Visibility != "hidden")
}

// parseLogin finds out what the fields of a form are for, as
// form_data_parser.cc does without a server's help.
func (p *Page) parseLogin(all []*dom.Node, sent bool) (l loginForm) {
	kind := func(n *dom.Node) string {
		w := strings.Fields(strings.ToLower(n.Get("autocomplete")))
		if len(w) == 0 {
			return ""
		}
		return w[len(w)-1]
	}
	for _, n := range all {
		switch kind(n) {
		case "username":
			if l.user == nil {
				l.user = n
			}
		case "current-password":
			if l.pass == nil {
				l.pass = n
			}
		case "new-password":
			if l.new == nil {
				l.new = n
			}
		}
	}
	first := l.pass
	if first == nil {
		first = l.new
	}
	if first == nil {
		var pw, seen []*dom.Node
		for _, n := range all {
			if !p.logins.secret[n] || css.Disabled(n) || n.HasAttr("readonly") && n.State&dom.Typed == 0 || sent && nodeValue(n) == "" ||
				kind(n) == "one-time-code" || strings.HasPrefix(kind(n), "cc-") || noPassword.MatchString(n.Get("name")+" "+n.Get("id")) {
				continue
			}
			pw = append(pw, n)
			if p.seenField(n) {
				seen = append(seen, n)
			}
		}
		if len(seen) > 0 {
			pw = seen
		}
		if len(pw) == 0 {
			return loginForm{}
		}
		first = pw[0]
		v := func(i int) string { return nodeValue(pw[i]) }
		switch {
		case len(pw) == 1:
			l.pass = pw[0]
		case len(pw) == 2 && v(0) != "" && v(0) == v(1):
			l.new = pw[0]
		case len(pw) == 2:
			l.pass, l.new = pw[0], pw[1]
		case v(0) != "" && v(0) == v(1) && v(0) == v(2):
			l.pass = pw[0]
		case v(1) == v(2):
			l.pass, l.new = pw[0], pw[1]
		case v(0) == v(1):
			l.new = pw[0]
		default:
			l.pass = pw[0]
		}
	}
	if l.user == nil { // the last one before it, if possible one that shows
		var other *dom.Node
		for _, n := range all[:slices.Index(all, first)] {
			if p.logins.secret[n] || css.Disabled(n) || forms.Type(n) == "search" || sent && nodeValue(n) == "" {
				continue
			}
			if p.seenField(n) {
				l.user = n
			} else {
				other = n
			}
		}
		if l.user == nil {
			l.user = other
		}
	}
	return l
}

// mayFill reports whether passwords can be used in the document at all.
func (p *Page) mayFill() bool {
	return p.passwords != nil && !p.opaque && p.origin != "" && p.origin != "null" && (strings.HasPrefix(p.origin, "https://") || strings.HasPrefix(p.origin, "http://"))
}

// foreign reports whether the document is in one of another origin.
func (p *Page) foreign() bool {
	return slices.ContainsFunc(p.ancestors, func(o string) bool { return o != p.origin })
}

// tellLogins looks for forms to fill in, and whether the one that the person has
// filled in is gone. wait is until it wants to be called again.
func (p *Page) tellLogins() (wait time.Duration) {
	l := &p.logins
	if !p.mayFill() {
		return 0
	}
	if l.got != nil {
		select {
		case l.known = <-l.got:
			l.got, l.look = nil, true
		default:
		}
	}
	if s := l.after; s != nil && (p.loaded || p.Runtime == nil) {
		if l.after = nil; !p.AsksAgain(*s) {
			p.passwords.Sent(*s, true)
		}
	}
	if !l.look || p.hidden || p.lastBox == nil || p.boxDirty || p.stylesDirty {
		return 0
	}
	now := time.Now()
	if d := l.next.Sub(now); d > 0 {
		return d
	}
	l.look, l.next = false, now.Add(loginLook)
	found := p.loginForms(false)
	p.loginGone(found)
	if len(found) == 0 {
		return 0
	}
	if !l.asked {
		l.asked = true
		got, keeper, origin := make(chan []Login, 1), p.passwords, p.origin
		l.got = got
		p.spawn(func(ctx context.Context) {
			got <- keeper.Logins(ctx, origin)
			if p.onUpdate != nil {
				p.onUpdate()
			}
		})
		return 0
	}
	if len(l.known) == 0 || !p.secure || p.foreign() {
		return 0 // then only what the person picks
	}
	for _, f := range found {
		if f.pass == nil || l.filled[f.pass] {
			continue
		}
		if l.filled == nil {
			l.filled = map[*dom.Node]bool{}
		}
		l.filled[f.pass] = true
		if nodeValue(f.pass) != "" || f.pass.HasAttr("readonly") || css.Disabled(f.pass) {
			continue
		}
		with := l.known[0]
		if f.user != nil && nodeValue(f.user) != "" { // the page knows who it is
			i := slices.IndexFunc(l.known, func(k Login) bool { return strings.EqualFold(k.Username, nodeValue(f.user)) })
			if i < 0 {
				continue
			}
			with, f.user = l.known[i], nil
		}
		p.suggest(f.user, with.Username)
		p.suggest(f.pass, with.Password)
	}
	return 0
}

// suggest shows text in a field, and has it there once the person has touched
// the page.
func (p *Page) suggest(n *dom.Node, text string) {
	if n == nil || text == "" || n.HasAttr("readonly") || css.Disabled(n) {
		return
	}
	if p.logins.touched {
		p.fillField(n, text)
		return
	}
	n.Suggested = text
	n.State |= dom.Autofilled
	n.MarkStyle(dom.StyleAttr)
	p.logins.held = append(p.logins.held, n)
	p.logins.look = false
	p.Changed()
}

// usedHere notes that the person has clicked in this document or pressed a key,
// before the page hears of that: what it was filled in with is there from now
// on. It reports whether there was something.
func (p *Page) usedHere() bool {
	l := &p.logins
	held := l.held
	l.touched, l.held = true, nil
	did := false
	for _, n := range held {
		if text := n.Suggested; text != "" && p.within(n) && isEditableNode(n) && (!l.secret[n] || forms.Type(n) == "password") {
			p.fillField(n, text)
			did = true
		}
		n.Suggested = ""
	}
	return did
}

// fillField puts text into a field, with the events that Chromium makes.
func (p *Page) fillField(n *dom.Node, text string) {
	focused := n.State&dom.Focus != 0
	if !focused {
		p.dispatchSimpleEvent(n, "focus", false)
	}
	p.dispatchSimpleEvent(n, "keydown", true)
	was := p.entered
	p.setField(n, text)
	p.entered = was
	p.editing(n).put(utf8.RuneCountInString(text), false)
	n.State |= dom.Autofilled
	n.MarkStyle(dom.StyleAttr)
	p.dispatchSimpleEvent(n, "input", true)
	p.dispatchSimpleEvent(n, "change", true)
	p.dispatchSimpleEvent(n, "keyup", true)
	if !focused {
		p.dispatchSimpleEvent(n, "blur", false)
	}
}

// ---- what the person signs in with

// signIn is what f has now, or nil if that isn't worth saving.
func (p *Page) signIn(f loginForm) *SignIn {
	pass := f.pass
	if f.new != nil && nodeValue(f.new) != "" {
		pass = f.new
	}
	if pass == nil || nodeValue(pass) == "" {
		return nil
	}
	s := &SignIn{Login: Login{Password: nodeValue(pass)}, Origin: p.origin, Pass: fieldName(pass), Action: p.loginAction(f.form), Foreign: p.foreign()}
	if f.user != nil {
		s.Username, s.User = strings.TrimSpace(nodeValue(f.user)), fieldName(f.user)
	}
	if f.pass != nil && f.pass != pass {
		s.Old = nodeValue(f.pass)
	}
	return s
}

func fieldName(n *dom.Node) string {
	if s := n.Get("name"); s != "" {
		return s
	}
	return n.Get("id")
}

// loginAction is where form goes, without what may be private in it.
func (p *Page) loginAction(form *dom.Node) string {
	at := p.URL
	if form != nil && form.Get("action") != "" {
		if s, err := p.Resolve(form.Get("action")); err == nil {
			at = s
		}
	}
	u, err := url.Parse(at)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// noteSignIn remembers what is in the form of n, a field that has just changed.
func (p *Page) noteSignIn(n *dom.Node) {
	if !p.mayFill() || n.Tag != "input" || len(p.logins.secret) == 0 && forms.Type(n) != "password" {
		return
	}
	form := forms.Form(n)
	for _, f := range p.loginForms(true) {
		if f.form == form {
			if s := p.signIn(f); s != nil {
				p.logins.last, p.logins.at, p.logins.answers = s, f, p.answered.Load()
			}
		}
	}
}

// sentForm tells of a form that is sent.
func (p *Page) sentForm(form *dom.Node) {
	if !p.mayFill() {
		return
	}
	for _, f := range p.loginForms(true) {
		if f.form == form {
			if s := p.signIn(f); s != nil {
				p.logins.last = nil
				if p.logins.tell != nil {
					p.logins.tell(*s)
				}
				p.passwords.Sent(*s, false)
				return
			}
		}
	}
}

// loginGone tells of a form that a script has sent: it was filled in, a request
// has been answered since, and it doesn't show any more.
func (p *Page) loginGone(found []loginForm) {
	l := &p.logins
	if l.last == nil || p.answered.Load() == l.answers {
		return
	}
	for _, n := range []*dom.Node{l.at.pass, l.at.new} {
		if n != nil && p.within(n) && p.seenField(n) {
			return
		}
	}
	s := *l.last
	l.last, l.at = nil, loginForm{}
	if !slices.ContainsFunc(found, func(f loginForm) bool { return p.same(f, s) }) {
		p.passwords.Sent(s, true)
	}
}

// within reports whether n is in the document.
func (p *Page) within(n *dom.Node) bool {
	for n != nil && n != p.Doc {
		n = n.Up()
	}
	return n != nil
}

// same reports whether f, if it shows, is the form that s was put into: then it
// didn't work.
func (p *Page) same(f loginForm, s SignIn) bool {
	pass := f.pass
	if pass == nil {
		pass = f.new
	}
	if s.Old != "" && nodeValue(pass) == "" {
		return false // a form for a new password stays, empty
	}
	return p.seenField(pass) && (p.loginAction(f.form) == s.Action || fieldName(pass) == s.Pass && (f.user == nil || fieldName(f.user) == s.User))
}

// AsksAgain reports whether the page shows the form again that s was put into,
// itself or in a frame.
func (p *Page) AsksAgain(s SignIn) (again bool) {
	if p == nil || p.Doc == nil {
		return false
	}
	if p.origin == s.Origin {
		p.LayoutBox(p.viewportW, nil)
		for _, f := range p.loginForms(false) {
			again = again || p.same(f, s)
		}
	}
	p.eachFrame(func(_ *dom.Node, f *Page) { again = again || f.AsksAgain(s) })
	return again
}

// ---- the list of accounts at a field

// loginReady is how long the list of accounts shows before one can be picked, so
// that a page can't put it under a click that is on its way.
const loginReady = 500 * time.Millisecond

// offerLogins opens the list of accounts at n, one of the fields of a form to
// sign in with. typed: only those that begin with what is in it.
func (p *Page) offerLogins(n *dom.Node, typed bool) bool {
	if !p.mayFill() || len(p.logins.known) == 0 || n == nil || n.Tag != "input" || n.HasAttr("readonly") {
		return false
	}
	form := forms.Form(n)
	for _, f := range p.loginForms(false) {
		if f.form != form || f.pass == nil || n != f.pass && n != f.user {
			continue
		}
		begins := ""
		if typed && n == f.user {
			begins = strings.ToLower(nodeValue(n))
		}
		if typed && n == f.pass && nodeValue(n) != "" {
			return false
		}
		list := &dom.Node{Type: dom.TypeElement, Tag: "select", Owner: p.Doc}
		of := map[*dom.Node]Login{}
		for _, k := range p.logins.known {
			if !strings.HasPrefix(strings.ToLower(k.Username), begins) || begins != "" && strings.EqualFold(k.Username, begins) {
				continue
			}
			o := &dom.Node{Type: dom.TypeElement, Tag: "option", Owner: p.Doc}
			name := k.Username
			if name == "" {
				name = "No username"
			}
			o.SetAttr("label", name)
			_ = list.InsertBefore(o, nil)
			of[o] = k
		}
		if len(of) == 0 {
			return false
		}
		since := time.Now()
		p.menu = &openMenu{sel: list, at: n, pick: func(o *dom.Node) {
			k, ok := of[o]
			if !ok || time.Since(since) < loginReady {
				return
			}
			p.logins.touched = true
			for _, to := range []struct {
				n    *dom.Node
				text string
			}{{f.user, k.Username}, {f.pass, k.Password}} {
				if to.n != nil && p.within(to.n) && !to.n.HasAttr("readonly") && !css.Disabled(to.n) {
					p.fillField(to.n, to.text)
				}
			}
			p.noteSignIn(f.pass)
		}}
		p.boxDirty, p.frameDirty = true, true
		return true
	}
	return false
}

// keyLogins handles a key while the list of accounts is open at a field. It
// reports whether the key was for the list.
func (p *Page) keyLogins(ev KeyInputEvent, res *ClickResult) bool {
	m := p.menu
	if m == nil || m.pick == nil {
		return false
	}
	switch ev.Key {
	case "ArrowDown", "ArrowUp", "PageDown", "PageUp":
		if m.hot == nil {
			m.hot = layout.Options(m.sel)[0]
			if layout.Disabled(m.hot) { // a title
				m.hot = layout.Options(m.sel)[1]
			}
			p.boxDirty, p.frameDirty = true, true
			res.Changed = true
			return true
		}
		p.keySelect(m.sel, ev, res)
		return true
	case "Enter":
		if m.hot != nil {
			p.keySelect(m.sel, ev, res)
			return true
		}
	}
	p.CloseMenu()
	res.Changed = true
	return false
}
