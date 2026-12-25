package content

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
)

// Speculation rules (js/prelude/49_speculation.js reads them): the pages that
// they name are asked for before somebody goes to them, as Chromium's
// PreloadingDecider and PrefetchService do. The rows speculation.* rule it.
type speculation struct {
	pages   fetch.Ahead
	sent    int                 // that rules wanted at once
	pointed map[string][]string // the last ones by eagerness, for a link that was pointed at
	pauses  map[string]time.Time
	hover   *dom.Node
}

func isRules(n *dom.Node) bool {
	return n.Tag == "script" && strings.EqualFold(strings.TrimSpace(n.Get("type")), "speculationrules")
}

// isData reports whether the script n has something else to say than a program.
func isData(n *dom.Node) bool { return isImportMap(n) || isRules(n) }

// addRules takes in the speculation rules of the script element s.
func (p *Page) addRules(s *dom.Node, dynamic bool) {
	_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(s))
	if s.HasAttr("src") {
		p.Warnings = append(p.Warnings, "External speculation rules are not yet supported.")
		_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), false)
		return
	}
	code, ok := p.scriptCode(s, false)
	if !ok {
		return
	}
	if policies := p.policiesFor(s); len(policies) > 0 && p.violated(p.askedAt(s))(policies.AllowRules(nonceOf(s), code, dynamic)) != nil {
		return
	}
	p.takeRules(p.JSDOM.ID(s), code, "")
}

func (p *Page) takeRules(id any, code, base string) {
	if p.spec == nil {
		p.spec = &speculation{pointed: map[string][]string{}, pauses: map[string]time.Time{}}
	}
	if wrong, _ := p.Runtime.Call("__addRules", id, code, base); wrong != nil && wrong != "" {
		p.Warnings = append(p.Warnings, "While parsing speculation rules: "+wrong.(string))
	}
	p.speculate("now", nil)
}

// speculate asks for what the rules want when kind (now, eager, moderate or
// press) comes to the link n.
func (p *Page) speculate(kind string, n *dom.Node) {
	if p.spec == nil || p.fetcher == nil || p.Runtime == nil || p.JSDOM == nil {
		return
	}
	m := p.fetcher.Mode()
	if !m.Bool("speculation.rules") || m.Get("preference.net.network_prediction_options") == "2" {
		return
	}
	id := 0
	if n != nil {
		id = p.JSDOM.ID(n)
	}
	v, err := p.Runtime.Call("__rulesNow", kind, id)
	text, _ := v.(string)
	var list [][]json.RawMessage
	if err != nil || json.Unmarshal([]byte(text), &list) != nil {
		return
	}
	for _, c := range list {
		var w wanted
		for i, to := range []any{&w.action, &w.address, &w.policy, &w.tags, &w.eager, &w.proxy} {
			if i < len(c) {
				_ = json.Unmarshal(c[i], to)
			}
		}
		p.askAhead(w)
	}
}

// wanted is a page that a rule wants.
type wanted struct {
	action, address, policy, eager string
	tags                           []*string
	proxy                          bool // only through a proxy if it is of another origin
}

func (p *Page) askAhead(w wanted) {
	m, d := p.fetcher.Mode(), p.docNow()
	to, err := url.Parse(w.address)
	if err != nil || d.url == nil || !cookies.Trusted(to) || w.proxy && !fetch.SameOrigin(d.url, to) || time.Now().Before(p.spec.pauses[fetch.Origin(to)]) {
		return
	}
	to.Fragment, to.RawFragment = "", ""
	if fetch.SameOrigin(d.url, to) && p.controlled(to) {
		return // what a service worker answers isn't asked for ahead
	}
	policy := cmp.Or(fetch.ParseReferrerPolicy(w.policy), d.policy)
	purpose, other := "prefetch", !fetch.SameSite(d.url, to)
	if w.action != "prefetch" {
		if purpose = "prefetch;prerender"; other {
			return
		}
	}
	r := fetch.Request{URL: to.String(), InitiatorOrigin: p.initiator(), Priority: "speculation_" + w.eager,
		Referrer: fetch.ReferrerForPolicy(policy, d.url, to)}
	opt := fetch.AheadOptions{
		Keep: time.Duration(m.Int("speculation.keep_seconds")) * time.Second, Within: time.Duration(m.Int("speculation.within_ms")) * time.Millisecond,
		Waits: true, Limit: m.Int("speculation.most_kilobytes") << 10,
	}
	jar := p.fetcher.Cookies
	known := func(u *url.URL) bool {
		return jar != nil && len(jar.CookiesInPartition(u, cookies.PartitionKey(u, u, false), true, true, http.MethodGet)) > 0
	}
	// A page of another site is asked for as if by a stranger, and only if that
	// site knows nobody here. What it wants to keep, it may when somebody goes there.
	if other {
		switch cmp.Or(policy, "strict-origin-when-cross-origin") {
		case "strict-origin-when-cross-origin", "strict-origin", "same-origin", "no-referrer":
		default:
			return
		}
		if known(to) {
			return
		}
		r.Credentials = "omit"
		opt.Use = func(res *fetch.Response) bool {
			if known(to) {
				return false
			}
			jar.SetCookies(to, (&http.Response{Header: res.Header}).Cookies())
			return true
		}
	}
	first := fetch.SameSite(d.url, to)
	r.Allow = func(u *url.URL) error {
		if !cookies.Trusted(u) || fetch.SameSite(d.url, u) != first || !first && known(u) {
			return errNotAhead
		}
		return nil
	}
	tags := ""
	if !other {
		tags = tagList(w.tags)
	}
	name := r.URL
	most := m.Int("speculation.most_pointed")
	if w.eager == "immediate" {
		if p.spec.sent >= m.Int("speculation.most_immediate") {
			return
		}
	}
	if w.eager == "immediate" || w.eager == "eager" {
		opt.Wait = time.Duration(m.Int("speculation.wait_ms")) * time.Millisecond
	}
	if !p.spec.pages.Start(fetch.WithScreen(context.Background(), p.screenNow()), p.fetcher, func(run func()) { p.spawn(func(context.Context) { run() }) }, name, fetch.Speculative(r, purpose, tags), opt) {
		return
	}
	if w.eager == "immediate" {
		p.spec.sent++
		return
	}
	last := append(p.spec.pointed[w.eager], name)
	for len(last) > most {
		p.spec.pages.Drop(last[0])
		last = last[1:]
	}
	p.spec.pointed[w.eager] = last
}

type notAhead struct{}

func (notAhead) Error() string { return "content: a redirect to where nothing is asked for ahead" }

var errNotAhead = notAhead{}

// tagList is Sec-Speculation-Tags: the tags in order, as a structured list.
func tagList(tags []*string) string {
	var out []string
	for _, t := range tags {
		if t == nil {
			out = append(out, "null")
		} else {
			out = append(out, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(*t)+`"`)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// pointedAt hears that the mouse is over the node n now, and pressedOn that
// its button went down there.
func (p *Page) pointedAt(n *dom.Node) {
	if p.spec == nil {
		return
	}
	link := linkOver(n)
	if link == p.spec.hover {
		return
	}
	if p.spec.hover = link; link == nil || p.fetcher == nil {
		return
	}
	for _, kind := range []string{"eager", "moderate"} {
		wait := time.Duration(p.fetcher.Mode().Int("speculation."+kind+"_hover_ms")) * time.Millisecond
		p.Runtime.After(wait, func() {
			if p.spec.hover == link {
				p.speculate(kind, link)
			}
		})
	}
}

func (p *Page) pressedOn(n *dom.Node) {
	if p.spec != nil {
		if link := linkOver(n); link != nil {
			p.speculate("press", link)
		}
	}
}

func linkOver(n *dom.Node) *dom.Node {
	for ; n != nil; n = n.Parent {
		if (n.Tag == "a" || n.Tag == "area") && n.HasAttr("href") {
			return n
		}
	}
	return nil
}

// controlled reports whether a service worker would answer for u.
func (p *Page) controlled(u *url.URL) bool {
	h := p.sw.Load()
	if h == nil {
		return false
	}
	reg, _ := h.workerOf(p, u)
	return reg != nil
}
