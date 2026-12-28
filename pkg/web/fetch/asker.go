package fetch

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/mode"
)

// Screen is what a page shows itself on, which sites can ask to be told of
// with each request (Accept-CH).
type Screen struct {
	Width, Height float64 // in CSS pixels
	Ratio         float64
	Dark, Calm    bool // Calm: the user wants less motion
	Saves         bool // the user wants little to be loaded (Emulation.setDataSaverOverride)
}

// Asker is who makes requests, as far as their client hints tell: a document,
// a tab that opens an address, or a worker. The document in the address bar
// gets hints if its site has asked for them, and its permissions policy says
// which other sites get them too (blink's FrameFetchContext and content's
// client_hints.cc).
type Asker struct {
	screen   atomic.Pointer[Screen]
	document bool
	worker   bool
	wanted   map[string]struct{}
	policy   hintPolicy
	top      *Asker // the document in the address bar
	topURL   *url.URL
	who      *who // of the tab; nil: nobody else
}

type askerKey struct{}

func askerOf(ctx context.Context) *Asker {
	a, _ := ctx.Value(askerKey{}).(*Asker)
	return a
}

func whoOf(ctx context.Context) *who {
	if a := askerOf(ctx); a != nil {
		return a.who
	}
	return nil
}

// WithIdentity is the context for opening an address in a tab that says it is id; it
// comes from WithScreen.
func WithIdentity(ctx context.Context, id *Identity) context.Context {
	askerOf(ctx).SetIdentity(id)
	return ctx
}

// WithScreen is the context for opening an address in a tab with this screen.
func WithScreen(ctx context.Context, s Screen) context.Context {
	a := &Asker{who: new(who)}
	a.SetScreen(s)
	return context.WithValue(ctx, askerKey{}, a)
}

// WithWorker is the context for what a worker asks for: that has no hints.
func WithWorker(ctx context.Context) context.Context {
	return context.WithValue(ctx, askerKey{}, &Asker{worker: true, who: whoOf(ctx)})
}

// WithDocumentHints is the context for the requests of the document at u, which came with
// header h. If it is in a frame, ctx is one of the page around it, and allow
// that frame's allow attribute.
func (f *Fetcher) WithDocumentHints(ctx context.Context, u *url.URL, h http.Header, frame bool, allow string, s Screen) (context.Context, *Asker) {
	a := &Asker{document: true, who: new(who), policy: hintPolicy{self: Origin(u), lists: parseHintPolicy(h.Values("Permissions-Policy"))}}
	a.top, a.topURL = a, u
	if around := askerOf(ctx); frame && around != nil && around.document {
		a.top, a.topURL, a.who = around.top, around.topURL, around.who
		a.policy.parent, a.policy.allow = &around.policy, parseHintAllow(allow, around.policy.self, a.policy.self)
	}
	a.wanted = f.acceptedHintsFor(a.topURL)
	a.SetScreen(s)
	return context.WithValue(ctx, askerKey{}, a), a
}

// SetScreen tells what the page shows itself on from now on.
func (a *Asker) SetScreen(s Screen) {
	if a != nil {
		a.screen.Store(&s)
	}
}

// hintOrigins are the origins that get a hint.
type hintOrigins struct {
	all, self bool
	origins   []string // https://*.example.com stands for those below it
}

func (o hintOrigins) has(origin, self string) bool {
	if o.all || o.self && origin == self {
		return true
	}
	for _, w := range o.origins {
		if w == origin {
			return true
		}
		if scheme, below, ok := strings.Cut(w, "://*."); ok {
			if host, ok := strings.CutPrefix(origin, scheme+"://"); ok && strings.HasSuffix(host, "."+below) {
				return true
			}
		}
	}
	return false
}

// hintPolicy is what a document's permissions policy says of the hints.
type hintPolicy struct {
	self   string // its origin
	lists  map[string]hintOrigins
	parent *hintPolicy
	allow  map[string]hintOrigins // of the frame it is in
}

// forAll are the hints that go to every site if nothing else is said.
func forAll(feature string) bool {
	switch feature {
	case "ch-ua", "ch-ua-mobile", "ch-ua-platform", "ch-save-data":
		return true
	}
	return false
}

// inherited reports whether the document may have the feature at all.
func (p *hintPolicy) inherited(feature string) bool {
	up := p.parent
	if up == nil {
		return true
	}
	if !up.inherited(feature) {
		return false
	}
	if l, ok := up.lists[feature]; ok && (!l.has(up.self, up.self) || !l.has(p.self, up.self)) {
		return false
	}
	if l, ok := p.allow[feature]; ok {
		return l.has(p.self, up.self)
	}
	return forAll(feature) || p.self == up.self && p.self != "null"
}

// gives reports whether origin gets the hint with the document's requests.
func (p *hintPolicy) gives(feature, origin string) bool {
	if !p.inherited(feature) {
		return false
	}
	if l, ok := p.lists[feature]; ok {
		return l.has(origin, p.self)
	}
	return forAll(feature) || origin == p.self && origin != "null"
}

// parseHintPolicy reads what Permissions-Policy headers say of hints:
// ch-dpr=(self "https://cdn.example"), ch-ua-arch=*, ch-width=().
func parseHintPolicy(headers []string) map[string]hintOrigins {
	return parsePolicy(headers, func(name string) bool { return strings.HasPrefix(name, "ch-") })
}

// PolicyAllows reports whether Permissions-Policy headers name feature and allow
// it to a page of origin.
func PolicyAllows(headers []string, feature, origin string) bool {
	allowed, _ := PolicySays(headers, feature, origin)
	return allowed
}

// PolicySays is PolicyAllows, and whether the headers name feature.
func PolicySays(headers []string, feature, origin string) (allowed, named bool) {
	l, ok := parsePolicy(headers, func(name string) bool { return name == feature })[feature]
	return ok && (l.all || l.self || slices.Contains(l.origins, origin)), ok
}

func parsePolicy(headers []string, wanted func(string) bool) map[string]hintOrigins {
	var out map[string]hintOrigins
	for _, member := range splitOutside(strings.Join(headers, ","), ',') {
		name, value, ok := strings.Cut(strings.TrimSpace(member), "=")
		if !ok || !wanted(name) {
			continue
		}
		var l hintOrigins
		if in, ok := strings.CutPrefix(value, "("); ok {
			value, _, _ = strings.Cut(in, ")")
		} else {
			value, _, _ = strings.Cut(value, ";")
		}
		for _, item := range strings.Fields(value) {
			switch {
			case item == "*":
				l.all = true
			case item == "self":
				l.self = true
			case len(item) > 2 && item[0] == '"' && item[len(item)-1] == '"':
				if o := originOf(item[1 : len(item)-1]); o != "" {
					l.origins = append(l.origins, o)
				}
			}
		}
		if out == nil {
			out = map[string]hintOrigins{}
		}
		out[name] = l
	}
	return out
}

// parseHintAllow reads what a frame's allow attribute says of hints. page is
// the origin of the page that it is in, frame that of the frame's document.
func parseHintAllow(allow, page, frame string) map[string]hintOrigins {
	var out map[string]hintOrigins
	for _, d := range strings.Split(allow, ";") {
		words := strings.Fields(d)
		if len(words) == 0 || !strings.HasPrefix(strings.ToLower(words[0]), "ch-") {
			continue
		}
		var l hintOrigins
		if len(words) == 1 {
			l.origins = []string{frame}
		}
		for _, w := range words[1:] {
			switch strings.ToLower(w) {
			case "*":
				l.all = true
			case "'src'":
				l.origins = append(l.origins, frame)
			case "'self'":
				l.origins = append(l.origins, page)
			case "'none'":
			default:
				if o := originOf(w); o != "" {
					l.origins = append(l.origins, o)
				}
			}
		}
		if out == nil {
			out = map[string]hintOrigins{}
		}
		out[strings.ToLower(words[0])] = l
	}
	return out
}

func originOf(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	return Origin(u)
}

// splitOutside splits s at sep where that isn't in quotes or parentheses.
func splitOutside(s string, sep byte) []string {
	var out []string
	start, depth, quoted := 0, 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')':
			depth = max(depth-1, 0)
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// hintsWith says which hints go with one hop of a request to u, and what the
// screen is that they tell of. allow is the attribute of the frame that it
// loads, if it loads one.
func (f *Fetcher) hintsWith(ctx context.Context, u *url.URL, meta reqMeta) (func(token, feature string) bool, *Screen) {
	a := askerOf(ctx)
	if meta.isTopLevelNav {
		wanted := f.acceptedHintsFor(u)
		var s *Screen
		if a != nil {
			s = a.screen.Load()
		}
		return func(token, _ string) bool { return lowEntropy(token) || has(wanted, token) }, s
	}
	if a == nil || !a.document {
		return func(token, _ string) bool { return lowEntropy(token) }, nil
	}
	if a.topURL != nil && !Trustworthy(a.topURL) {
		return func(token, _ string) bool { return lowEntropy(token) }, nil
	}
	to := Origin(u)
	if meta.dest == "iframe" {
		policy := a.top.policy // that of the page in the address bar, as Chromium does it
		given := parseHintAllow(meta.frameAllow, a.policy.self, to)
		wanted := f.acceptedHintsFor(a.topURL)
		return func(token, feature string) bool {
			if !lowEntropy(token) && !has(wanted, token) {
				return false
			}
			if l, ok := given[feature]; ok {
				return l.has(to, a.policy.self)
			}
			return policy.gives(feature, to)
		}, a.top.screen.Load()
	}
	return func(token, feature string) bool {
		return (lowEntropy(token) || token == "save-data" || has(a.wanted, token)) && a.policy.gives(feature, to)
	}, a.screen.Load()
}

func has(set map[string]struct{}, token string) bool { _, ok := set[token]; return ok }

// lowEntropy reports whether a hint is sent without being asked for.
func lowEntropy(token string) bool {
	return token == "sec-ch-ua" || token == "sec-ch-ua-mobile" || token == "sec-ch-ua-platform"
}

// hint is one that a site can ask for.
type hint struct {
	name, feature string // the name also as a header
	value         func(ClientHints, *Screen, *mode.Mode) string
}

func ofBrowser(get func(ClientHints) string) func(ClientHints, *Screen, *mode.Mode) string {
	return func(c ClientHints, _ *Screen, _ *mode.Mode) string { return get(c) }
}

func ofScreen(get func(*Screen) string) func(ClientHints, *Screen, *mode.Mode) string {
	return func(_ ClientHints, s *Screen, _ *mode.Mode) string {
		if s == nil {
			return ""
		}
		return get(s)
	}
}

func ofMode(key string) func(ClientHints, *Screen, *mode.Mode) string {
	return func(_ ClientHints, _ *Screen, m *mode.Mode) string {
		return m.Get(key)
	}
}

func pixels(v float64) string {
	if v < 1 {
		return ""
	}
	return strconv.Itoa(int(math.Round(v)))
}

func ratio(s *Screen) string {
	if s.Ratio <= 0 {
		return "1"
	}
	return strconv.FormatFloat(s.Ratio, 'g', 6, 64)
}

func either(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// allHints are those of services/network/public/cpp/client_hints.cc, without
// save-data, which a page may set itself (applyClientHints), and width, the size that an image
// with a sizes attribute will have.
var allHints = []hint{
	{"Sec-Ch-Ua", "ch-ua", ofBrowser(func(c ClientHints) string { return c.UA })},
	{"Sec-Ch-Ua-Mobile", "ch-ua-mobile", ofBrowser(func(c ClientHints) string { return c.Mobile })},
	{"Sec-Ch-Ua-Platform", "ch-ua-platform", ofBrowser(func(c ClientHints) string { return c.Platform })},
	{"Sec-Ch-Ua-Arch", "ch-ua-arch", ofBrowser(func(c ClientHints) string { return c.Arch })},
	{"Sec-Ch-Ua-Bitness", "ch-ua-bitness", ofBrowser(func(c ClientHints) string { return c.Bitness })},
	{"Sec-Ch-Ua-Form-Factors", "ch-ua-form-factors", ofBrowser(func(c ClientHints) string { return c.FormFactors })},
	{"Sec-Ch-Ua-Full-Version", "ch-ua-full-version", ofBrowser(func(c ClientHints) string { return c.FullVersion })},
	{"Sec-Ch-Ua-Full-Version-List", "ch-ua-full-version-list", ofBrowser(func(c ClientHints) string { return c.FullVersionList })},
	{"Sec-Ch-Ua-Model", "ch-ua-model", ofBrowser(func(c ClientHints) string { return c.Model })},
	{"Sec-Ch-Ua-Platform-Version", "ch-ua-platform-version", ofBrowser(func(c ClientHints) string { return c.PlatformVersion })},
	{"Sec-Ch-Ua-WoW64", "ch-ua-wow64", ofBrowser(func(c ClientHints) string { return c.WoW64 })},
	{"Device-Memory", "ch-device-memory", ofMode("navigator.device_memory")},
	{"Sec-Ch-Device-Memory", "ch-device-memory", ofMode("navigator.device_memory")},
	{"Dpr", "ch-dpr", ofScreen(ratio)},
	{"Sec-Ch-Dpr", "ch-dpr", ofScreen(ratio)},
	{"Viewport-Width", "ch-viewport-width", ofScreen(func(s *Screen) string { return pixels(s.Width) })},
	{"Sec-Ch-Viewport-Width", "ch-viewport-width", ofScreen(func(s *Screen) string { return pixels(s.Width) })},
	{"Sec-Ch-Viewport-Height", "ch-viewport-height", ofScreen(func(s *Screen) string { return pixels(s.Height) })},
	{"Sec-Ch-Prefers-Color-Scheme", "ch-prefers-color-scheme", ofScreen(func(s *Screen) string { return either(s.Dark, "dark", "light") })},
	{"Sec-Ch-Prefers-Reduced-Motion", "ch-prefers-reduced-motion", ofScreen(func(s *Screen) string { return either(s.Calm, "reduce", "no-preference") })},
	{"Sec-Ch-Prefers-Reduced-Transparency", "ch-prefers-reduced-transparency", ofScreen(func(*Screen) string { return "no-preference" })},
	{"Rtt", "ch-rtt", ofMode("network_quality.rtt")},
	{"Downlink", "ch-downlink", ofMode("network_quality.downlink")},
	{"Ect", "ch-ect", ofMode("network_quality.effective_type")},
}
