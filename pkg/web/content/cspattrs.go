package content

import (
	"net/url"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// What a policy has against the attributes style and those of events, and where
// in a script or the document something was asked for.

// givenTo is what the policies of a page have said of its attributes.
type givenTo struct {
	styles   byNode[styleGiven]
	handlers byNode[[]string]    // name=text of the event attributes that were reported
	parts    byNode[struct{}]    // elements from text that a script had parsed: their Line is one of that
	told     map[string]struct{} // their texts
}

// styleGiven is an attribute style with the declarations that count: as in
// Chromium those from before if the policy is against the text.
type styleGiven struct{ text, counts string }

// InlineStyle is what the attribute style of n says, as far as the policies let
// it (css.Inliner).
func (p *Page) InlineStyle(n *dom.Node) string {
	return withEnv(p.inlineStyle(n, n, n.Get("style"), p.policiesFor(n)), p.sheets.env)
}

// inlineStyle has text for the attribute, which by asks for: n itself if it came with
// it, nil for a script.
func (p *Page) inlineStyle(n, by *dom.Node, text string, policies fetch.CSPs) string {
	if len(p.csp) == 0 {
		return text
	}
	g, seen := p.attrs.styles.find(n)
	switch {
	case text == "":
		if seen {
			p.attrs.styles.drop(n)
		}
		return ""
	case seen && g.text == text:
		return g.counts
	}
	g.text = text
	if len(policies) == 0 || p.violated(p.askedAt(by).of(n))(policies.AllowInline("style-src-attr", "", text, false)) == nil {
		g.counts = text
	}
	p.attrs.styles.put(n, g)
	return g.counts
}

// AttrGiven is told of what a script sets the attribute k, style or that of an
// event, of n to; own: through element.style, which no policy is against. It
// reports whether other declarations count now though the text may be the same.
func (p *Page) AttrGiven(n *dom.Node, k, v string, own bool) bool {
	if n.Tag == "use" && (k == "href" || k == "xlink:href") {
		p.noticeUse(v, nil)
		return false
	}
	if k == "action" {
		p.noticeForm(n, v)
		return false
	}
	if k == "allow" {
		if n.Get(k) != v {
			p.noticeAllow(n, v)
		}
		return false
	}
	if len(p.csp) == 0 {
		return false
	}
	if k != "style" {
		p.handlerGiven(n, k, v, p.csp)
		return false
	}
	was := p.InlineStyle(n)
	if own {
		p.attrs.styles.put(n, styleGiven{v, v})
		return was != v
	}
	if g, seen := p.attrs.styles.find(n); seen {
		p.attrs.styles.put(n, styleGiven{"", g.counts}) // asked again, also for the same text
	}
	return p.inlineStyle(n, nil, v, p.csp) != was
}

// StylesCopied has the elements in c, a copy of n, keep what counts.
func (p *Page) StylesCopied(n, c *dom.Node) {
	if len(p.csp) == 0 || n == nil || c == nil {
		return
	}
	if n.Type == dom.TypeElement {
		if text := n.Get("style"); text != "" && c.Get("style") == text {
			p.attrs.styles.put(c, styleGiven{text, p.InlineStyle(n)})
		}
	}
	for i := range min(len(n.Children), len(c.Children)) {
		p.StylesCopied(n.Children[i], c.Children[i])
	}
	if n.Type == dom.TypeElement && n.Content != nil { // that of a document has itself
		p.StylesCopied(n.Content, c.Content)
	}
	if n.ShadowRoot != nil {
		p.StylesCopied(n.ShadowRoot, c.ShadowRoot)
	}
}

// AttrsParsed asks the policies for the attributes in k, which a script had parsed.
func (p *Page) AttrsParsed(k *dom.Node) {
	if len(p.csp) == 0 {
		return
	}
	k.Walk(func(n *dom.Node) {
		if n.Line != 0 || n.Col != 0 {
			p.attrs.parts.put(n, struct{}{})
		}
	})
	p.checkAttrs(k)
}

// checkAttrs asks the policies for the attributes in k, which the parser made.
func (p *Page) checkAttrs(k *dom.Node) {
	if len(p.csp) == 0 {
		return
	}
	k.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || len(n.Attr) == 0 {
			return
		}
		p.InlineStyle(n)
		for _, name := range n.AttrNames() {
			if strings.HasPrefix(name, "on") && name == dom.AttrName(name) {
				p.handlerGiven(n, name, n.Attr[name], p.policiesFor(n))
			}
		}
	})
}

// handlerGiven reports the text of an event attribute that may not run. Whether it
// does is asked again when there is such an event (textAllowed).
func (p *Page) handlerGiven(n *dom.Node, name, text string, policies fetch.CSPs) {
	if len(policies) == 0 || strings.TrimSpace(text) == "" {
		return
	}
	blocked, seen := policies.AllowInline("script-src-attr", "", text, false)
	if blocked == nil && len(seen) == 0 {
		return
	}
	key, l := name+"="+text, p.attrs.handlers.get(n)
	if slices.Contains(l, key) {
		return
	}
	p.attrs.handlers.put(n, append(l[:len(l):len(l)], key))
	if p.attrs.told == nil {
		p.attrs.told = map[string]struct{}{}
	}
	p.attrs.told[text] = struct{}{}
	at := place{} // the parser's come while it makes the element
	if !p.fromParser(n) {
		at = p.askedAt(n)
	}
	at.node = n
	_ = p.violated(at)(blocked, seen)
	if blocked != nil && !p.fromParser(n) {
		p.stopsAt("scriptBlockedByCSP", blocked.Rule())()
	}
}

// textAllowed reports whether the text of an event attribute or a javascript:
// address may run.
func (p *Page) textAllowed(directive, text string) bool {
	if _, told := p.attrs.told[text]; told && directive == "script-src-attr" {
		blocked, _ := p.csp.AllowInline(directive, "", text, false)
		return blocked == nil
	}
	return p.inlineAllowed(nil, directive, text, false)
}

// place is one in a script or in the document, from 1. The zero place isn't known.
type place struct {
	file      string
	line, col int
	node      *dom.Node // whose text it is, also if the rest isn't known
}

// askedAt is where something of el (nil: of no element) is asked for: in the
// script that runs, or else after the start tag that the parser is at. Only the
// page's goroutine may ask.
func (p *Page) askedAt(el *dom.Node) place {
	if len(p.csp) == 0 {
		return place{}
	}
	made := el != nil && p.fromParser(el) && el.Tag != "video" && el.Tag != "audio" && el.Tag != "track"
	if el != nil && el.IsPicture() && !made {
		return place{} // pictures are asked for once the script is through
	}
	if p.Runtime != nil && !made {
		if file, line, col, ok := p.Runtime.Where(); ok {
			if u, err := url.Parse(file); err != nil || u.Scheme == "" { // the text of a script that a script made
				file = p.URL
			}
			return place{file: p.reported(file), line: line, col: col}
		}
	}
	if !made {
		return place{}
	}
	return place{file: p.reported(p.URL), line: int(el.Line) + 1, col: int(el.Col) + 1}
}

func (at place) of(n *dom.Node) place { at.node = n; return at }

// fromParser reports whether el came with the document.
func (p *Page) fromParser(el *dom.Node) bool {
	_, part := p.attrs.parts.find(el)
	return !part && (el.Line != 0 || el.Col != 0)
}

// reported is an address as reports have it: of other sites only which it is
// (ContentSecurityPolicy::StripURLForUseInReport).
func (p *Page) reported(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return u.Scheme
	}
	if !p.sameOrigin(u) {
		return fetch.Origin(u)
	}
	u.Fragment, u.RawFragment, u.User = "", "", nil
	return u.String()
}
