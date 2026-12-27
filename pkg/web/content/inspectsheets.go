package content

import (
	"cmp"
	"context"
	"reflect"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// The style sheets of a page for the developer tools, which show their texts as
// they came and change them.

// InspectedSheet is a style sheet.
type InspectedSheet struct {
	sh          *sheet
	Owner       *dom.Node // the style or link element, or nil
	Root        *dom.Node // the shadow root that it is for, or nil
	Text        string
	Address     string // where it was loaded from, or the page it is in
	Inline      bool   // it stands in the document
	Constructed bool   // a script made it
	Ours        bool   // AddInspectorSheet did
	Changed     bool   // scripts work on its rules
	Disabled    bool
	Failed      bool
	Line, Col   int // where it starts in the document, counted from 0
	In          []css.Around
	up          *sheet // that imports it,
	Nth         int    // with this one of its rules
}

// Key is the same for the same sheet at any time.
func (s InspectedSheet) Key() any { return s.sh }

// Importer is the Key of the sheet that imports s, nil if none does.
func (s InspectedSheet) Importer() any {
	if s.up == nil {
		return nil
	}
	return s.up
}

// InspectSheets lists the sheets of p in the order of their strength: those of the
// document, and then those of each shadow tree.
func (p *Page) InspectSheets() []InspectedSheet {
	p.settleStyles(nil)
	var out []InspectedSheet
	var add func(sh *sheet, root *dom.Node, nth int)
	add = func(sh *sheet, root *dom.Node, nth int) {
		for k, i := range sh.imports {
			if i.sheet != nil && i.Supported {
				add(i.sheet, root, k)
			}
		}
		s := InspectedSheet{sh: sh, Owner: sh.owner, Root: root, Text: sh.source(), Address: p.URL, Constructed: sh.owner == nil && sh.up == nil && !sh.ours, Ours: sh.ours,
			Changed: sh.touched, Disabled: sh.disabled || sh.off, Failed: sh.failed, In: sh.around(), up: sh.up, Nth: nth}
		if sh.owner != nil && sh.owner.Tag == "style" {
			s.Inline, s.Line, s.Col = true, int(sh.owner.Line), int(sh.owner.Col)
		}
		if sh.src != nil && !sh.src.inline {
			s.Address = sh.src.href
			if u := cmp.Or(sh.src.url, sh.src.asked); u != nil {
				s.Address = u.String()
			}
		}
		out = append(out, s)
	}
	var tree func(root, shadow *dom.Node)
	tree = func(root, shadow *dom.Node) {
		var hosts []*dom.Node
		root.Walk(func(n *dom.Node) {
			if n.Type != dom.TypeElement {
				return
			}
			if n.ShadowRoot != nil {
				hosts = append(hosts, n)
			}
			if sh := p.sheets.of[n]; sh != nil {
				add(sh, shadow, 0)
			} else if shadow != nil && n.Tag == "style" && !importsIn(p.styleText(n)) { // else it comes with them
				add(p.newSheet(n, p.styleText(n)), shadow, 0)
			}
		})
		for _, sh := range p.sheets.adopted[root] {
			add(sh, shadow, 0)
		}
		for _, n := range hosts {
			tree(n.ShadowRoot, n.ShadowRoot)
		}
	}
	tree(p.Doc, nil)
	for _, sh := range p.sheets.ours {
		add(sh, nil, 0)
	}
	return out
}

// source is the text of s as it came, or was given last. Once scripts have changed its
// rules it is made of these.
func (s *sheet) source() string {
	switch {
	case s.touched:
		return css.WithRules(cmp.Or(s.raw, s.text), s.rules)
	case s.raw != "":
		return s.raw
	case s.src != nil && !s.src.inline:
		return s.src.text
	}
	return s.text
}

// SetSheetText gives a sheet of InspectSheets another text. The element that it is in
// keeps its own.
func (p *Page) SetSheetText(of InspectedSheet, text string) {
	s := of.sh
	was, _ := css.ImportHead(s.source())
	if s.owner != nil && s.owner.Tag == "style" && !s.edited {
		s.edited, s.own = true, s.text
	}
	s.raw, s.text = text, text
	if s.src != nil && !s.src.inline {
		c := *s.src
		c.text = text
		s.text = p.cssOf(&c)
	}
	p.sheets.gen++
	s.gen = p.sheets.gen
	s.touched, s.split, s.rules, s.blocks, s.first = false, false, nil, nil, nil
	if now, _ := css.ImportHead(text); !slices.Equal(was, now) && !of.Constructed {
		s.readHead()
		if len(s.imports) > 0 {
			var c sheetFetch
			if s.src != nil {
				c = *s.src
				c.text, c.imports = text, nil
			} else {
				c = *p.styleFetch(s.owner, text)
			}
			p.later(func(ctx context.Context) { p.fetchSheetImports(ctx, &c) }, func() {
				if s.raw == text {
					p.takeImports(s, &c)
					p.sheetChanged(s)
				}
			})
		}
	}
	p.sheetChanged(s)
}

// sheetChanged notes that the rules of sh may differ.
func (p *Page) sheetChanged(sh *sheet) {
	if sh.ours {
		p.sheetsChanged(nil)
		return
	}
	sh = sh.root()
	if sh.owner != nil {
		p.sheetsChanged(sh.owner)
		return
	}
	for root, list := range p.sheets.adopted {
		if slices.Contains(list, sh) {
			p.sheetsChanged(root)
		}
	}
}

// given is the text that the element of s had when s got it.
func (s *sheet) given() string {
	if s.edited {
		return s.own
	}
	return s.text
}

// SetInlineStyle has n's attribute style say text, whatever the page's policies say.
func (p *Page) SetInlineStyle(n *dom.Node, text string) {
	p.AttrGiven(n, "style", text, true)
	n.SetAttr("style", text)
	p.StyleChanged()
}

// ForceStates has selectors take n to be in states (dom.Node.Force).
func (p *Page) ForceStates(n *dom.Node, states []string) {
	if len(states) == 0 {
		states = nil
	}
	if slices.Equal(n.Forced(), states) {
		return
	}
	n.Force(states)
	p.RestyleAll()
}

// ForceStarting has the rules of @starting-style count for n ("") or for those of its
// pseudo-elements, as "before", though they have been there for long.
func (p *Page) ForceStarting(n *dom.Node, parts []string) {
	n.StartIn(parts)
	p.RestyleAll()
}

// ForcePlace has n, which goes by an anchor, at one of the places that it may try
// (dom.Node.PlaceAt).
func (p *Page) ForcePlace(n *dom.Node, i int) {
	n.PlaceAt(i)
	p.boxDirty = true
	p.StyleChanged()
}

// PlaceOf is which of the places to try n is at, 1 for the first, or 0 for its own.
func (p *Page) PlaceOf(n *dom.Node) int {
	p.ensureBox()
	if b := p.boxIndex().Box(n); b != nil {
		return int(b.Place)
	}
	return 0
}

// StartsFor reports whether n, or its pseudo-element part, appeared with rules of
// @starting-style.
func (p *Page) StartsFor(n *dom.Node, part string) bool {
	return p.styler != nil && p.styler.StartsFor(n, part)
}

// RestyleAll has all styles found again.
func (p *Page) RestyleAll() {
	if p.styler != nil {
		p.styler.All()
	}
	p.StyleChanged()
}

// Inspector finds the rules of sheets for the elements of p.
func (p *Page) Inspector(sheets []*css.Source) *css.Inspector {
	p.settleStyles(nil)
	return p.styler.Inspect(sheets)
}

// WatchSheets has fn called each time that sheets have changed and the styles are made, on the
// goroutine that has the page, until the function it returns is.
func (p *Page) WatchSheets(fn func()) (stop func()) {
	w := &fn
	p.sheets.watch = append(p.sheets.watch, w)
	return func() {
		p.sheets.watch = slices.DeleteFunc(slices.Clone(p.sheets.watch), func(o *func()) bool { return o == w })
	}
}

// WatchStyled has fn called each time that elements got their styles anew, in the middle of
// it, until the function it returns is.
func (p *Page) WatchStyled(fn func()) (stop func()) {
	w := &fn
	p.sheets.styled = append(p.sheets.styled, w)
	return func() {
		p.sheets.styled = slices.DeleteFunc(slices.Clone(p.sheets.styled), func(o *func()) bool { return o == w })
	}
}

// StyleSeen is what an element looked like at some time.
type StyleSeen struct {
	style *css.Style
	times int
}

// SeeStyle is what n looks like now, without bringing its style up to date. fresh reports
// whether Chromium would call it an update since was: the style differs, or was found again
// for an element with a ::before or ::after.
func (p *Page) SeeStyle(n *dom.Node, was StyleSeen) (now StyleSeen, fresh bool) {
	if p.styler == nil || p.Styles[n] == nil {
		return now, was.style != nil
	}
	now = StyleSeen{p.Styles[n], p.styler.Times(n)}
	if now == was {
		return now, false
	}
	for _, part := range []string{"before", "after"} {
		if st := p.styler.PartStyle(n, part); st != nil && st.HasContent {
			return now, true
		}
	}
	return now, now.style != was.style && !reflect.DeepEqual(now.style, was.style)
}

// UserAgentSheet is the browser's own sheet for p.
func (p *Page) UserAgentSheet() string {
	if quirky(p.Doc) {
		return css.UserAgent + css.QuirkySheet
	}
	return css.UserAgent
}

// Quirks reports whether the document is in quirks mode.
func (p *Page) Quirks() bool { return quirky(p.Doc) }

// MediaAsks takes a list of media queries apart (css.MediaAsk).
func (p *Page) MediaAsks(text string) []css.MediaAsk {
	p.settleStyles(nil)
	return p.styler.MediaAsks(text)
}

// HasPart reports whether n has the pseudo-element name, as "before".
func (p *Page) HasPart(n *dom.Node, name string) bool {
	p.settleStyles(n)
	if st := p.Styles[n]; name == "marker" {
		return st != nil && st.Display == "list-item"
	} else if st == nil {
		return false
	} else {
		return st.Part("::"+name) != nil
	}
}

// AddInspectorSheet makes an empty sheet that is the last of the document's, for the
// rules that the developer tools add.
func (p *Page) AddInspectorSheet() (key any) {
	sh := &sheet{quirks: quirky(p.Doc), ours: true}
	p.sheets.gen++
	sh.gen = p.sheets.gen
	p.sheets.ours = append(p.sheets.ours, sh)
	p.sheetsChanged(nil)
	return sh
}

// Holder is the element that has s, or the sheet that imports it: nil if it was made by a
// script.
func (s InspectedSheet) Holder() *dom.Node { return s.sh.root().owner }

// tellSheets tells those of WatchSheets what the last styles were made of.
func (p *Page) tellSheets() {
	if !p.sheets.stirred {
		return
	}
	p.sheets.stirred = false
	for _, fn := range p.sheets.watch {
		(*fn)()
	}
}
