package content

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// The Content-Security-Policy of a page: which scripts, styles and addresses it
// may use. fetch.CSPs decides, and this asks it wherever a page uses one.

// styleCheck is what the policies said of a style element's text.
type styleCheck struct {
	text string
	ok   bool
}

// documentPolicies are the policies that a document at u starts with. A
// directive sandbox changes opt. There are none if the developer tools say so.
func (opt *Options) documentPolicies(ctx context.Context, u *url.URL) fetch.CSPs {
	if fetch.WithoutCSP(ctx) {
		return nil
	}
	policies := append(opt.policies[:len(opt.policies):len(opt.policies)], fetch.HeaderCSP(opt.Header, u)...)
	if flags, ok := policies.Sandbox(); ok {
		flags = strings.ToLower(flags)
		opt.Opaque = opt.Opaque || !hasWord(flags, "allow-same-origin")
		opt.NoJS = opt.NoJS || !hasWord(flags, "allow-scripts")
		opt.boundPopups = opt.boundPopups || !hasWord(flags, "allow-popups-to-escape-sandbox")
		opt.noPopups = opt.noPopups || !hasWord(flags, "allow-popups")
		opt.dialogs.forbidden = opt.dialogs.forbidden || !hasWord(flags, "allow-modals")
		opt.noDownloads = opt.noDownloads || !hasWord(flags, "allow-downloads")
		opt.lead = max(opt.lead, leadOf(flags))
	}
	return policies
}

// readPolicies adds the policies that the document says itself, in the
// elements meta of its head. They count for what comes after them.
func (p *Page) readPolicies(policies fetch.CSPs, u *url.URL) {
	if flags, ok := policies.Sandbox(); ok {
		p.noJS = p.noJS || !hasWord(strings.ToLower(flags), "allow-scripts")
	}
	first := len(policies)
	at := map[*dom.Node]int{}
	self, none := p.siteURL(u), fetch.WithoutCSP(p.load)
	var walk func(n *dom.Node, head bool)
	walk = func(n *dom.Node, head bool) {
		if n.Type == dom.TypeElement {
			at[n] = len(policies)
			if head && !none && n.Tag == "meta" && strings.EqualFold(strings.TrimSpace(n.Get("http-equiv")), "Content-Security-Policy") {
				policies = append(policies, fetch.MetaCSP(n.Get("content"), self)...)
			}
		}
		for _, c := range n.Children {
			walk(c, head || n.Tag == "head")
		}
	}
	walk(p.Doc, false)
	p.csp = policies
	if len(policies) > first {
		for n, count := range at {
			if count == len(policies) {
				delete(at, n)
			}
		}
		p.cspAt = at
	}
	blocked, _ := p.csp.AllowEval()
	p.evalAllowed = blocked == nil
}

// readBase sets the base address: that of the document's element base, or else
// from.
func (p *Page) readBase(from *url.URL) {
	p.Base, p.baseFrom = from, from
	b := p.Doc.First("base")
	if b == nil {
		return
	}
	if href := strings.TrimSpace(b.Get("href")); href != "" {
		if u, err := url.Parse(href); err == nil {
			if u = fetch.Resolve(from, u); p.allowed(p.policiesFor(b), fetch.CSPUse{Directive: "base-uri", URL: u}, p.askedAt(b)) == nil {
				p.Base = u
			}
		}
	}
}

// policiesFor are the policies that count for el, or for the page if it is nil.
func (p *Page) policiesFor(el *dom.Node) fetch.CSPs {
	if n, ok := p.cspAt[el]; ok && el != nil {
		return p.csp[:n:n]
	}
	return p.csp
}

// allowed asks the policies for the use of an address. It runs on any
// goroutine.
func (p *Page) allowed(policies fetch.CSPs, use fetch.CSPUse, at place) error {
	if len(policies) == 0 || use.URL == nil {
		return nil
	}
	return p.violated(at)(policies.Allow(use))
}

// violated notes what the policies have against something that was asked for at
// at, for tellViolations.
func (p *Page) violated(at place) func(blocked *fetch.Violation, seen []*fetch.Violation) error {
	return func(blocked *fetch.Violation, seen []*fetch.Violation) error {
		return p.noteViolated(at, blocked, seen)
	}
}

func (p *Page) noteViolated(at place, blocked *fetch.Violation, seen []*fetch.Violation) error {
	if blocked == nil && len(seen) == 0 {
		return nil
	}
	if blocked != nil {
		seen = append(seen, blocked)
	}
	for _, v := range seen {
		v.File, v.Line, v.Col = at.file, at.line, at.col
		p.addIssue(Issue{Violation: v, Node: at.node})
	}
	p.devtoolsMu.Lock()
	defer p.devtoolsMu.Unlock()
	if len(p.violations) < 200 {
		p.violations = append(p.violations, seen...)
	}
	if p.boss != nil && p.Runtime != nil { // a worker, which nothing draws
		p.Runtime.Post(p.tellViolations)
	}
	if blocked != nil {
		return errors.New(blocked.Error())
	}
	return nil
}

// tellViolations writes the violations to the console and tells the page of
// them. The page must have a runtime.
func (p *Page) tellViolations() { p.sayViolations()() }

// sayViolations writes the violations to the console at once; what it gives
// tells the page of them, which is a task of its own.
func (p *Page) sayViolations() (tell func()) {
	p.devtoolsMu.Lock()
	seen := p.violations
	p.violations = nil
	p.devtoolsMu.Unlock()
	for _, v := range seen {
		level := "error"
		if v.ReportOnly {
			level = "info"
		}
		if !v.Quiet {
			p.AddNote(FromSecurity, level, v.Message())
		}
		p.reportViolation(v)
	}
	return func() {
		for _, v := range seen {
			_, _ = p.Runtime.Call("__violation", v.Directive, v.Blocked, v.Policy, v.ReportOnly, v.File, v.Line, v.Col, v.Sample)
		}
	}
}

// subresourceAllowed reports what the policies have against a file of the page
// from u; first is where it was asked for, if a redirect led to u. It runs on any
// goroutine.
func (p *Page) subresourceAllowed(from fetchFrom, dest string, u, first *url.URL) error {
	if p == nil || len(from.csp) == 0 {
		return nil
	}
	directive := "connect-src"
	switch dest {
	case "prefetch":
		return p.hintAllowed(from, u, first)
	case "script":
		directive = "script-src-elem"
	case "style":
		directive = "style-src-elem"
	case "image":
		directive = "img-src"
	case "font":
		directive = "font-src"
	case "audio", "video", "track":
		directive = "media-src"
	case "manifest":
		directive = "manifest-src"
	case "object", "embed":
		directive = "object-src"
	}
	return p.allowed(from.csp, fetch.CSPUse{Directive: directive, URL: u, Redirected: first != nil, First: first,
		Nonce: from.nonce, Integrity: from.integrity, Dynamic: from.dynamic}, from.at)
}

// hintAllowed is subresourceAllowed for what is loaded in case it is wanted: one
// directive that takes it is enough (AllowResourceHintRequestForPolicy).
func (p *Page) hintAllowed(from fetchFrom, u, first *url.URL) error {
	for _, one := range from.csp {
		use := fetch.CSPUse{URL: u, Redirected: first != nil, First: first, Nonce: from.nonce, Integrity: from.integrity, Dynamic: from.dynamic}
		if one.ReportOnly || !slices.ContainsFunc(hintDirectives, func(d string) bool {
			use.Directive = d
			blocked, _ := fetch.CSPs{one}.Allow(use)
			return blocked == nil
		}) {
			use.Directive = "default-src"
			if err := p.allowed(fetch.CSPs{one}, use, from.at); err != nil {
				return err
			}
		}
	}
	return nil
}

var hintDirectives = []string{"child-src", "connect-src", "font-src", "frame-src", "img-src", "manifest-src", "media-src", "object-src",
	"script-src", "script-src-elem", "style-src", "style-src-elem", "worker-src"}

// connectAllowed is the same for what a script asks for.
func (p *Page) connectAllowed(policies fetch.CSPs, u, first *url.URL, at place) error {
	return p.allowed(policies, fetch.CSPUse{Directive: "connect-src", URL: u, Redirected: first != nil, First: first}, at)
}

// madeByScript is the name of the scripts in elements that a script made.
const madeByScript = "dynamic-script"

// writtenScript is the name of those that document.write has made. Their places are not
// those of the page (ScriptLoader::PrepareScript).
const writtenScript = "written-script"

// inlineAllowed reports whether text in the document may be used: that of the
// element el, or if it is nil an event attribute or a javascript: address.
// dynamic: a script made el, not the parser.
func (p *Page) inlineAllowed(el *dom.Node, directive, text string, dynamic bool) bool {
	policies := p.policiesFor(el)
	if len(policies) == 0 || strings.TrimSpace(text) == "" {
		return true
	}
	nonce := ""
	if el != nil {
		nonce = strings.TrimSpace(el.Get("nonce"))
	}
	blocked, seen := policies.AllowInline(directive, nonce, text, dynamic)
	ok := p.violated(p.askedAt(el).of(el))(blocked, seen) == nil
	if blocked != nil && strings.HasPrefix(directive, "script-src") {
		p.stopsAt("scriptBlockedByCSP", blocked.Rule())()
	}
	return ok
}

// mayRun is inlineAllowed for the text of a script, without noting a violation.
func (p *Page) mayRun(n *dom.Node, code string) bool {
	blocked, _ := p.policiesFor(n).AllowInline("script-src-elem", nonceOf(n), code, false)
	return blocked == nil
}

func nonceOf(n *dom.Node) string { return strings.TrimSpace(n.Get("nonce")) }

// styleText is the text of a style element, or nothing if the policies are
// against it.
func (p *Page) styleText(n *dom.Node) string {
	text := styleText(n)
	if len(p.csp) == 0 {
		return text
	}
	c, seen := p.styleSeen.find(n)
	if !seen || c.text != text {
		c = styleCheck{text: text, ok: p.inlineAllowed(n, "style-src-elem", text, false)}
		p.styleSeen.put(n, c)
	}
	if !c.ok {
		return ""
	}
	return text
}

// restrictEval makes eval throw if the policies say so.
func (p *Page) restrictEval() {
	p.Runtime.AllowEval(p.evalAllowed)
	if !p.evalAllowed {
		if v, _ := p.csp.AllowEval(); v != nil {
			// As in CheckEvalAndReportViolation, with the lone quotation mark.
			p.Runtime.EvalError("Evaluating a string as JavaScript violates the following Content Security Policy directive because 'unsafe-eval' is not an allowed source of script: " + v.Rule() + "\".\n")
		}
	}
	p.Runtime.OnEvalRefused(func() { p.evalMay(true) })
	p.Runtime.NeedTrust(p.csp.TrustedTypes(), false)
}

// evalMay reports whether a script may run a text, and notes what the policies have
// against it. quiet: the script gets an exception.
func (p *Page) evalMay(quiet bool) bool {
	blocked, seen := p.csp.AllowEval()
	if blocked == nil {
		return true
	}
	blocked.Quiet = quiet
	p.stopsAt("scriptBlockedByCSP", blocked.Rule())()
	return p.violated(p.askedAt(nil))(blocked, seen) == nil
}

// fromModule is what the modules that a script imports are asked for with:
// they are as trusted as the script, which has nonce.
func (p *Page) fromModule(nonce string) fetchFrom {
	f := p.from(&dom.Node{Tag: "script", Attr: map[string]string{"type": "module"}})
	f.nonce, f.dynamic = nonce, true
	return f
}

// morePolicies adds the policies of the element meta, which has come after the
// page began to run. They count for what comes after it, so not for the nodes
// before, nor for those that are there or were parsed already.
func (p *Page) morePolicies(meta *dom.Node, before []*dom.Node) {
	if fetch.WithoutCSP(p.load) {
		return
	}
	u, _ := url.Parse(p.URL)
	more := fetch.MetaCSP(meta.Get("content"), p.siteURL(u))
	if len(more) == 0 {
		return
	}
	if p.cspAt == nil {
		p.cspAt = map[*dom.Node]int{}
	}
	was := func(n *dom.Node) {
		if _, ok := p.cspAt[n]; !ok && n.Type == dom.TypeElement {
			p.cspAt[n] = len(p.csp)
		}
	}
	p.wholeDoc(was)
	if p.arriving != nil {
		for _, pc := range p.arriving.queue {
			for _, k := range pc.Kids {
				k.Walk(was)
			}
		}
	}
	for _, n := range before {
		was(n)
	}
	p.csp = append(p.csp[:len(p.csp):len(p.csp)], more...)
	blocked, _ := p.csp.AllowEval()
	p.evalAllowed = blocked == nil
	if p.Runtime != nil {
		p.restrictEval()
	}
}

// addPolicy is morePolicies for a meta that a script has put into the page.
func (p *Page) addPolicy(meta *dom.Node) {
	if p.metaRead[meta] || !strings.EqualFold(strings.TrimSpace(meta.Get("http-equiv")), "Content-Security-Policy") {
		return
	}
	in := meta.Parent
	for in != nil && in.Tag != "head" {
		in = in.Parent
	}
	if in == nil || !isConnected(meta) {
		return
	}
	if p.metaRead == nil {
		p.metaRead = map[*dom.Node]bool{}
	}
	p.metaRead[meta] = true
	p.morePolicies(meta, nil)
}

// scriptCode is the text that the script n runs, or false if it isn't to run
// because the page wants trusted scripts. look only looks.
func (p *Page) scriptCode(n *dom.Node, look bool) (string, bool) {
	if text, ok := p.trustedCode[n]; ok {
		if !look {
			delete(p.trustedCode, n)
		}
		return text, true
	}
	if !look && p.Runtime != nil && p.csp.TrustedTypes() {
		v, err := p.Runtime.Call("__scriptText", p.JSDOM.ID(n))
		if err != nil {
			return "", false
		}
		text, ok := v.(string)
		return text, ok
	}
	var b strings.Builder
	for _, c := range n.Children {
		if c.Type == dom.TypeText {
			b.WriteString(c.Text)
		}
	}
	return b.String(), true
}
