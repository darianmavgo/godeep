package fetch

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
)

// Content Security Policy, level 3: what a document says of the scripts, styles
// and addresses it may use.

// CSP is one policy.
type CSP struct {
	ReportOnly bool
	Meta       bool // it came in a <meta>, which can't say all that a header can
	self       *url.URL
	text       string
	directives map[string][]string
}

// CSPs are all policies of a document. What one of them forbids is forbidden.
type CSPs []*CSP

// ParseCSP reads a list of policies, for a document at self.
func ParseCSP(text string, self *url.URL) CSPs {
	var out CSPs
	for _, policy := range strings.Split(text, ",") {
		c := &CSP{self: self, text: strings.TrimSpace(policy), directives: map[string][]string{}}
		for _, d := range strings.Split(policy, ";") {
			f := strings.Fields(d)
			if len(f) == 0 {
				continue
			}
			name := strings.ToLower(f[0])
			if _, twice := c.directives[name]; !twice {
				c.directives[name] = f[1:]
			}
		}
		if len(c.directives) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// HeaderCSP is the policies that came with the answer h from self.
func HeaderCSP(h http.Header, self *url.URL) CSPs {
	out := ParseCSP(strings.Join(h.Values("Content-Security-Policy"), ","), self)
	for _, c := range ParseCSP(strings.Join(h.Values("Content-Security-Policy-Report-Only"), ","), self) {
		c.ReportOnly = true
		out = append(out, c)
	}
	return out
}

// Text is the policy as it came.
func (c *CSP) Text() string { return c.text }

// MetaCSP is the policies of a <meta http-equiv=Content-Security-Policy>.
func MetaCSP(content string, self *url.URL) CSPs {
	out := ParseCSP(content, self)
	for _, c := range out {
		c.Meta = true
		for _, d := range []string{"frame-ancestors", "report-uri", "sandbox"} {
			delete(c.directives, d)
		}
	}
	return out
}

// reportsTo is the group of endpoints for reports, or "". Only the first one counts.
func (c *CSP) reportsTo() string {
	if to := c.directives["report-to"]; len(to) > 0 {
		return to[0]
	}
	return ""
}

// Violation is what a policy forbids.
type Violation struct {
	Directive  string // the one that was asked for
	Effective  string // the one of the policy that decided
	Blocked    string // an address, "inline" or "eval"
	Policy     string
	ReportOnly bool
	Quiet      bool // the console says nothing of it: whoever asked gets an exception

	// The script and where in it, or the place in the document, that asked for
	// what was blocked. Counted from 1; Line 0: not known.
	File      string
	Line, Col int

	Sample string // of a text that is no trusted type
	To     string // the group of endpoints that the policy wants reports sent to, or ""

	sources       []string // of the directive Effective
	address, hash string   // what was blocked: where it is, or what the text has for a hash
	why           string   // Message, if not made from the rest
}

// Rule is the directive that decided, as the policy has it.
func (v *Violation) Rule() string { return v.Effective + " " + strings.Join(v.sources, " ") }

// Error implements error.
func (v *Violation) Error() string {
	return fmt.Sprintf("%s: refused by Content-Security-Policy directive %s", v.Blocked, v.Effective)
}

// instead is the directives that count when a policy lacks one.
var instead = map[string][]string{
	"script-src-elem": {"script-src", "default-src"},
	"script-src-attr": {"script-src", "default-src"},
	"style-src-elem":  {"style-src", "default-src"},
	"style-src-attr":  {"style-src", "default-src"},
	"worker-src":      {"child-src", "script-src", "default-src"},
	"frame-src":       {"child-src", "default-src"},
	"base-uri":        nil,
	"form-action":     nil,
	"frame-ancestors": nil,
}

func (c *CSP) sources(directive string) (list []string, name string, ok bool) {
	if list, ok = c.directives[directive]; ok {
		return list, directive, true
	}
	others, special := instead[directive]
	if !special {
		others = []string{"default-src"}
	}
	for _, d := range others {
		if list, ok = c.directives[d]; ok {
			return list, d, true
		}
	}
	return nil, "", false
}

// CSPUse is something that a document wants to use.
type CSPUse struct {
	Directive  string
	URL        *url.URL
	Redirected bool     // URL is where a redirect led
	First      *url.URL // then: where it was asked for, if that is known
	Nonce      string   // of the element
	Integrity  string   // likewise
	Dynamic    bool     // a script made the element, not the parser
}

// Allow asks the policies for the use of an address. blocked is nil if it may
// be used; seen is what the policies that only report have against it.
func (cs CSPs) Allow(u CSPUse) (blocked *Violation, seen []*Violation) {
	what := violationAddress(u)
	if u.URL != nil && len(cs) > 0 && (u.Directive == "frame-src" || u.Directive == "object-src") {
		if to, err := url.Parse(what); err == nil && to.Host != "" && Origin(to) != Origin(cs[0].self) {
			what = Origin(to)
		}
	}
	blocked, seen = cs.ask(u.Directive, what, func(c *CSP, list []string) bool { return c.allows(u, list) })
	if blocked != nil || seen != nil {
		for _, v := range append(seen[:len(seen):len(seen)], blocked) {
			if v != nil && u.URL != nil {
				v.address = u.URL.String()
				if u.Directive == "frame-src" && what == Origin(u.URL) { // another site's
					v.address = what + "/"
				}
			}
		}
	}
	return blocked, seen
}

func (cs CSPs) ask(directive, what string, ok func(*CSP, []string) bool) (blocked *Violation, seen []*Violation) {
	for _, c := range cs {
		list, name, has := c.sources(directive)
		if !has || ok(c, list) {
			continue
		}
		v := &Violation{Directive: directive, Effective: name, Blocked: what, Policy: c.text, To: c.reportsTo(), ReportOnly: c.ReportOnly, sources: list}
		if c.ReportOnly {
			seen = append(seen, v)
		} else if blocked == nil {
			blocked = v
		}
	}
	return blocked, seen
}

// violationAddress is the address without what scripts may not learn: where a
// redirect led.
func violationAddress(u CSPUse) string {
	if u.URL == nil {
		return ""
	}
	if s := u.URL.Scheme; s != "http" && s != "https" && s != "ws" && s != "wss" {
		return u.URL.Scheme
	}
	if u.Redirected && u.First != nil { // as Chromium reports it
		u.URL = u.First
	} else if u.Redirected {
		return Origin(u.URL)
	}
	v := *u.URL
	v.Fragment, v.User = "", nil
	return v.String()
}

func hasSource(list []string, s string) bool {
	return slices.ContainsFunc(list, func(e string) bool { return strings.EqualFold(e, s) })
}

func hasNonce(list []string, nonce string) bool {
	return nonce != "" && slices.ContainsFunc(list, func(e string) bool {
		return len(e) > 8 && strings.EqualFold(e[:7], "'nonce-") && e[7:] == nonce+"'"
	})
}

func (c *CSP) allows(u CSPUse, list []string) bool {
	switch u.Directive {
	case "script-src-elem", "script-src", "style-src-elem":
		if hasNonce(list, u.Nonce) {
			return true
		}
	}
	if u.Directive == "script-src-elem" || u.Directive == "worker-src" {
		if u.Directive == "script-src-elem" && u.Integrity != "" && allIn(list, u.Integrity) {
			return true
		}
		if hasSource(list, "'strict-dynamic'") {
			return u.Dynamic
		}
	}
	return slices.ContainsFunc(list, func(e string) bool { return c.matches(e, u) })
}

// allIn reports whether the policy has every hash of an integrity attribute.
func allIn(list []string, integrity string) bool {
	any := false
	for _, h := range strings.Fields(integrity) {
		h, _, _ = strings.Cut(h, "?")
		alg, _, _ := strings.Cut(strings.ToLower(h), "-")
		if alg != "sha256" && alg != "sha384" && alg != "sha512" {
			continue
		}
		if !hasHash(list, h) {
			return false
		}
		any = true
	}
	return any
}

func hasHash(list []string, h string) bool {
	alg, sum, _ := strings.Cut(h, "-")
	plain := strings.NewReplacer("-", "+", "_", "/")
	return slices.ContainsFunc(list, func(e string) bool {
		a, s, ok := strings.Cut(strings.Trim(e, "'"), "-")
		return ok && strings.HasPrefix(e, "'") && strings.EqualFold(a, alg) && plain.Replace(s) == plain.Replace(sum)
	})
}

// upgrades reports whether a source with the scheme a takes in one with b.
func upgrades(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || a == "http" && b == "https" || a == "ws" && (b == "wss" || b == "http" || b == "https") || a == "wss" && b == "https"
}

// matches reports whether the source expression e takes in the address.
func (c *CSP) matches(e string, u CSPUse) bool {
	at := u.URL
	low := strings.ToLower(e)
	switch {
	case e == "*":
		switch at.Scheme {
		case "http", "https", "ws", "wss":
			return true
		}
		return c.self != nil && at.Scheme == c.self.Scheme
	case low == "'self'":
		if c.self == nil || c.self.Host == "" || !strings.EqualFold(c.self.Hostname(), at.Hostname()) {
			return false
		}
		if c.self.Scheme == at.Scheme {
			return portOf(c.self) == portOf(at)
		}
		both := portOf(c.self) == portOf(at) || c.self.Port() == "" && at.Port() == ""
		return both && (at.Scheme == "https" || at.Scheme == "wss" || c.self.Scheme == "http" && at.Scheme == "ws")
	case strings.HasPrefix(e, "'"):
		return false
	case strings.HasSuffix(e, ":") && !strings.Contains(e, "/"):
		return upgrades(strings.TrimSuffix(e, ":"), at.Scheme)
	}
	scheme, rest, has := strings.Cut(e, "://")
	if !has {
		rest = e
		if c.self == nil {
			return false
		}
		scheme = c.self.Scheme
		if !upgrades(scheme, at.Scheme) && !(scheme == "https" && at.Scheme == "wss" || scheme == "http" && (at.Scheme == "ws" || at.Scheme == "wss")) {
			return false
		}
	} else if !upgrades(scheme, at.Scheme) {
		return false
	}
	path := ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest, path = rest[:i], rest[i:]
	}
	host, port := rest, ""
	if i := strings.LastIndexByte(rest, ':'); i >= 0 && !strings.HasSuffix(rest, "]") {
		host, port = rest[:i], rest[i+1:]
	}
	host, is := strings.ToLower(strings.Trim(host, "[]")), strings.ToLower(at.Hostname())
	switch {
	case is == "":
		return false
	case host == "*":
	case strings.HasPrefix(host, "*."):
		if !strings.HasSuffix(is, host[1:]) {
			return false
		}
	case host != is:
		return false
	}
	switch p := portOf(at); {
	case port == "*" || port == p:
	case port == "" && p == portOf(&url.URL{Scheme: at.Scheme}):
	case port == "80" && p == "443" && (at.Scheme == "https" || at.Scheme == "wss"):
	default:
		return false
	}
	if path == "" || path == "/" || u.Redirected {
		return true
	}
	if p, err := url.PathUnescape(path); err == nil {
		path = p
	}
	is = at.Path
	if is == "" {
		is = "/"
	}
	if strings.HasSuffix(path, "/") {
		return strings.HasPrefix(is, path)
	}
	return is == path
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch u.Scheme {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	}
	return ""
}

// AllowInline asks for text in the document itself: of a script or style element
// (script-src-elem, style-src-elem), or of an event attribute or a javascript:
// address (script-src-attr), or of an attribute style (style-src-attr). dynamic: a script made the element, not the parser.
func (cs CSPs) AllowInline(directive, nonce, text string, dynamic bool) (blocked *Violation, seen []*Violation) {
	defer func() {
		if blocked == nil && seen == nil {
			return
		}
		sum := sha256.Sum256([]byte(text))
		for _, v := range append(seen[:len(seen):len(seen)], blocked) {
			if v != nil {
				v.hash = "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
			}
		}
	}()
	return cs.ask(directive, "inline", func(_ *CSP, list []string) bool {
		attr := strings.HasSuffix(directive, "-attr")
		if !attr && hasNonce(list, nonce) || dynamic && directive == "script-src-elem" && hasSource(list, "'strict-dynamic'") {
			return true
		}
		strict := false
		for _, e := range list {
			low := strings.ToLower(e)
			strict = strict || low == "'strict-dynamic'" && strings.HasPrefix(directive, "script") ||
				strings.HasPrefix(low, "'nonce-") || strings.HasPrefix(low, "'sha256-") || strings.HasPrefix(low, "'sha384-") || strings.HasPrefix(low, "'sha512-")
		}
		if !strict {
			return hasSource(list, "'unsafe-inline'")
		}
		if attr && !hasSource(list, "'unsafe-hashes'") {
			return false
		}
		a, b, c := sha256.Sum256([]byte(text)), sha512.Sum384([]byte(text)), sha512.Sum512([]byte(text))
		return hasHash(list, "sha256-"+base64.StdEncoding.EncodeToString(a[:])) ||
			hasHash(list, "sha384-"+base64.StdEncoding.EncodeToString(b[:])) ||
			hasHash(list, "sha512-"+base64.StdEncoding.EncodeToString(c[:]))
	})
}

// AllowEval asks for making code of strings.
func (cs CSPs) AllowEval() (blocked *Violation, seen []*Violation) {
	trusted := slices.ContainsFunc(cs, func(c *CSP) bool { return !c.ReportOnly && c.trustedTypes() })
	return cs.ask("script-src", "eval", func(_ *CSP, list []string) bool {
		return hasSource(list, "'unsafe-eval'") || trusted && hasSource(list, "'trusted-types-eval'")
	})
}

// Upgrades reports whether http addresses in the document mean https.
func (cs CSPs) Upgrades() bool {
	return slices.ContainsFunc(cs, func(c *CSP) bool {
		_, ok := c.directives["upgrade-insecure-requests"]
		return ok && !c.ReportOnly
	})
}

// Sandbox is the flags of the directive sandbox, as those of the attribute.
func (cs CSPs) Sandbox() (flags string, ok bool) {
	for _, c := range cs {
		if f, has := c.directives["sandbox"]; has && !c.ReportOnly {
			return strings.Join(f, " "), true
		}
	}
	return "", false
}

// Upgraded is u with a secure scheme in place of http and ws. A server on this
// computer is safe as it is.
func Upgraded(u *url.URL) *url.URL {
	if u == nil || u.Scheme != "http" && u.Scheme != "ws" || isLoopbackHost(u.Hostname()) {
		return u
	}
	v := *u
	v.Scheme = map[string]string{"http": "https", "ws": "wss"}[u.Scheme]
	v.Host = strings.TrimSuffix(v.Host, ":80")
	return &v
}

// AllowRules asks for the speculation rules in a script element: a policy that
// has 'inline-speculation-rules' takes them all.
func (cs CSPs) AllowRules(nonce, text string, dynamic bool) (blocked *Violation, seen []*Violation) {
	var others CSPs
	for _, c := range cs {
		if list, _, _ := c.sources("script-src-elem"); !hasSource(list, "'inline-speculation-rules'") {
			others = append(others, c)
		}
	}
	return others.AllowInline("script-src-elem", nonce, text, dynamic)
}

// trustedTypes reports whether the policy wants no plain texts where markup and
// scripts are taken.
func (c *CSP) trustedTypes() bool {
	return slices.ContainsFunc(c.directives["require-trusted-types-for"], func(s string) bool { return strings.EqualFold(s, "'script'") })
}

// TrustedTypes is the same of all of them, also of those that only report.
func (cs CSPs) TrustedTypes() bool { return slices.ContainsFunc(cs, (*CSP).trustedTypes) }

// AllowUntrusted asks for the use of a plain text. why is what the console and
// the exception say, and sample is where it was used and how it begins.
func (cs CSPs) AllowUntrusted(why, sample string) (blocked *Violation, seen []*Violation) {
	for _, c := range cs {
		if !c.trustedTypes() {
			continue
		}
		v := &Violation{Directive: "require-trusted-types-for", Effective: "require-trusted-types-for", Blocked: "trusted-types-sink",
			Policy: c.text, To: c.reportsTo(), ReportOnly: c.ReportOnly, Sample: sample, why: why, Quiet: !c.ReportOnly}
		if c.ReportOnly {
			seen = append(seen, v)
		} else if blocked == nil {
			blocked = v
		}
	}
	return blocked, seen
}

// Sample is the beginning of a text that a violation shows: 40 units of UTF-16.
func Sample(text string) string {
	n := 0
	for i, r := range text {
		if n += max(utf16.RuneLen(r), 1); n > 40 {
			return text[:i]
		}
	}
	return text
}

// AllowPolicy asks for a Trusted Types policy called name; again: there is one
// of that name.
func (cs CSPs) AllowPolicy(name string, again bool) (blocked *Violation, seen []*Violation) {
	for _, c := range cs {
		list, ok := c.directives["trusted-types"]
		if !ok {
			continue
		}
		rule := `"trusted-types ` + strings.Join(list, " ") + `".`
		why := "Creating a TrustedTypePolicy named '" + name + "' violates the following Content Security policy directive: " + rule
		if again && (name == "default" || !hasSource(list, "'allow-duplicates'")) {
			why = "Creating a TrustedTypePolicy named '" + name + "' violates the following Content Security Policy directive because a TrustedTypePolicy with that name already exists and the directive does not contain'allow-duplicates': " + rule
		} else if policyName(name) && (slices.Contains(list, "*") || slices.Contains(list, name)) {
			continue
		}
		v := &Violation{Directive: "trusted-types", Effective: "trusted-types", Blocked: "trusted-types-policy", Policy: c.text, To: c.reportsTo(), ReportOnly: c.ReportOnly, Sample: Sample(name), why: why, Quiet: !c.ReportOnly}
		if c.ReportOnly {
			seen = append(seen, v)
		} else if blocked == nil {
			blocked = v
		}
	}
	return blocked, seen
}

// policyName reports whether a policy may have this name.
func policyName(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r > 'z' || !(r >= 'a' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-#=_/@.%", r))
	})
}
