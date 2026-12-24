package content

import (
	"fmt"
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// sheet is a stylesheet of the page: of a style or link element, or made by
// a script.
type sheet struct {
	owner    *dom.Node // nil if a script made it
	text     string    // as it came; stale once split
	media    string    // of the owner
	disabled bool
	opaque   bool // it came from another site, which didn't let scripts read it
	gen      int  // changes when text is replaced

	off    bool     // the link has the attribute disabled
	split  bool     // scripts look at its rules one by one
	rules  []string // if split
	blocks []*css.Block
}

// sheets are the stylesheets of a page.
type sheets struct {
	of      map[*dom.Node]*sheet
	made    map[int]*sheet         // by the number the script gave it
	adopted map[*dom.Node][]*sheet // by document or shadow root
	ua      *css.Block
	fonts   map[*css.Block]bool // whose @font-face rules are declared
	dirty   bool
	gen     int
}

func (p *Page) setSheet(owner *dom.Node, text string) *sheet {
	s := &p.sheets
	if s.of == nil {
		s.of = map[*dom.Node]*sheet{}
	}
	s.gen++
	sh := &sheet{owner: owner, text: text, media: strings.TrimSpace(owner.Get("media")), gen: s.gen}
	s.of[owner] = sh
	p.sheetsChanged(owner)
	return sh
}

// sheetsChanged notes that the styles at n, or in the shadow tree it is in,
// may differ.
func (p *Page) sheetsChanged(n *dom.Node) {
	p.sheets.dirty = true
	p.stylesDirty = true
	p.frameDirty = true
	if n != nil {
		for n.Parent != nil {
			n = n.Parent
		}
		if n.ShadowHost != nil {
			n.ShadowHost.MarkStyle(dom.StyleKids)
		}
	}
}

// styleText is the text of a style element. It is the same string while the
// element's only child is.
func styleText(n *dom.Node) string {
	if len(n.Children) == 1 && n.Children[0].Type == dom.TypeText {
		return n.Children[0].Text
	}
	return n.TextContent()
}

func isConnected(n *dom.Node) bool {
	for {
		if n.Parent == nil {
			if n.ShadowHost == nil {
				return n.Type == dom.TypeDocument
			}
			n = n.ShadowHost
			continue
		}
		n = n.Parent
	}
}

// checkSheets notices elements with a stylesheet that left the page, or whose
// text or media changed.
func (p *Page) checkSheets() {
	for n, s := range p.sheets.of {
		if !isConnected(n) {
			delete(p.sheets.of, n)
			delete(p.styleSeen, n)
			p.sheets.dirty = true
			continue
		}
		if n.Tag == "style" {
			if t := p.styleText(n); t != s.text {
				p.setSheet(n, t)
				continue
			}
		}
		if off := n.Tag == "link" && n.HasAttr("disabled"); off != s.off {
			s.off = off
			p.sheetsChanged(n)
		}
		if m := strings.TrimSpace(n.Get("media")); m != s.media {
			s.media, s.blocks = m, nil
			p.sheetsChanged(n)
		}
	}
}

// css returns the parsed rules of the sheet.
func (s *sheet) css() []*css.Block {
	if s.disabled || isNonScreenMedia(s.media) || s.owner != nil && s.owner.Tag == "link" && s.owner.HasAttr("disabled") {
		return nil
	}
	if s.split {
		for i, t := range s.rules {
			if s.blocks[i] == nil {
				s.blocks[i] = s.block(t)
			}
		}
	} else if s.blocks == nil && s.text != "" {
		s.blocks = []*css.Block{s.block(s.text)}
	}
	return s.blocks
}

func (s *sheet) block(text string) *css.Block {
	if s.media != "" && !strings.EqualFold(s.media, "all") {
		text = "@media " + s.media + " { " + text + " }"
	}
	return css.NewBlock(text, css.OriginAuthor)
}

// list splits the sheet into rules.
func (s *sheet) list() []string {
	if !s.split {
		s.rules = knownRules(s.text)
		if s.owner == nil {
			s.text = ""
		}
		s.split = true
		s.blocks = make([]*css.Block, len(s.rules))
	}
	return s.rules
}

// loadSheets gives the styler the rules of all stylesheets.
func (p *Page) loadSheets() {
	s := &p.sheets
	if p.styler == nil {
		s.ua = css.NewBlock(css.UserAgent, css.OriginUA)
		for _, sh := range s.of {
			sh.forget()
		}
		for _, sh := range s.made {
			sh.forget()
		}
		if len(p.webFonts) > 0 {
			p.webFonts, p.fonts = nil, skia.NewFonts() // declared again below
			p.addScriptFonts()
		}
		s.fonts = map[*css.Block]bool{}
		p.styler = css.NewStyler(css.NewRuleSet(nil))
		p.styler.Shadow = p.shadowCSS
		p.styler.Animate, p.styler.Moving = p.animated, p.hasMotion
		p.styler.Measure(p.fontMetrics)
	}
	blocks := []*css.Block{s.ua}
	add := func(sh *sheet) {
		for _, b := range sh.css() {
			blocks = append(blocks, b)
			if !s.fonts[b] && strings.Contains(b.Text, "@") {
				s.fonts[b] = true
				p.declareWebFonts(b.Text)
			}
		}
	}
	left := len(s.of)
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if sh := s.of[n]; sh != nil {
			add(sh)
			left--
		}
		for _, c := range n.Children {
			if left <= 0 {
				return
			}
			if c.Type == dom.TypeElement {
				walk(c)
			}
		}
	}
	walk(p.Doc)
	for _, sh := range s.adopted[p.Doc] {
		add(sh)
	}
	p.styler.SetSheets(p.Doc, blocks)
	s.dirty = false
}

// forget drops the parsed rules.
func (s *sheet) forget() {
	s.blocks = nil
	if s.split {
		s.blocks = make([]*css.Block, len(s.rules))
	}
}

// shadowCSS is the text of the stylesheets of a shadow tree.
func (p *Page) shadowCSS(root *dom.Node) string {
	var b strings.Builder
	add := func(sh *sheet) {
		for _, bl := range sh.css() {
			b.WriteString(bl.Text)
			b.WriteByte('\n')
		}
	}
	root.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || n.Tag != "style" && n.Tag != "link" {
			return
		}
		if sh := p.sheets.of[n]; sh != nil {
			add(sh)
		} else if n.Tag == "style" {
			b.WriteString(p.styleText(n))
			b.WriteByte('\n')
		}
	})
	for _, sh := range p.sheets.adopted[root] {
		add(sh)
	}
	return b.String()
}

// handleSheet does what a CSSStyleSheet of the page's scripts asks for:
// [op, sheet, ...]. A sheet is the id of its element, or a negative number if
// a script made it.
func (p *Page) handleSheet(a []any) any {
	if len(a) < 2 {
		return nil
	}
	op, id := fmt.Sprint(a[0]), toIntAny(a[1])
	s := &p.sheets
	if op == "split" { // [split, 0, text]: the rules in the text of a group
		return ruleList(knownRules(fmt.Sprint(a[2])))
	}
	if op == "adopt" { // [adopt, document or shadow root, sheets]
		root := p.JSDOM.Node(id)
		ids, _ := a[2].([]any)
		if root == nil {
			return nil
		}
		var list []*sheet
		for _, v := range ids {
			if sh := s.made[toIntAny(v)]; sh != nil {
				list = append(list, sh)
			}
		}
		if s.adopted == nil {
			s.adopted = map[*dom.Node][]*sheet{}
		}
		if s.adopted[root] = list; list == nil {
			delete(s.adopted, root)
		}
		p.sheetsChanged(root)
		return nil
	}
	var sh *sheet
	var owner *dom.Node
	if id < 0 {
		if sh = s.made[id]; sh == nil {
			if s.made == nil {
				s.made = map[int]*sheet{}
			}
			sh = &sheet{}
			s.made[id] = sh
		}
	} else {
		if owner = p.JSDOM.Node(id); owner == nil || !isConnected(owner) {
			return nil
		}
		if owner.Tag == "style" {
			if sh = s.of[owner]; sh == nil || sh.text != p.styleText(owner) {
				p.setSheet(owner, p.styleText(owner))
			}
		}
		if sh = s.of[owner]; sh == nil {
			return nil
		}
	}
	changed := func() {
		if owner != nil {
			p.sheetsChanged(owner)
			return
		}
		for root, list := range s.adopted {
			for _, x := range list {
				if x == sh {
					p.sheetsChanged(root)
				}
			}
		}
	}
	at := -1
	if len(a) > 2 {
		at = toIntAny(a[2])
	}
	if sh.opaque && op != "gen" && op != "disable" {
		return "SecurityError"
	}
	switch op {
	case "gen":
		return sh.gen
	case "rules":
		return ruleList(sh.list())
	case "replace": // [replace, sheet, text]
		if len(a) > 2 {
			s.gen++
			sh.text, sh.split, sh.rules, sh.blocks, sh.gen = fmt.Sprint(a[2]), false, nil, nil, s.gen
			changed()
		}
	case "insert", "set": // [insert, sheet, index, rule]
		if len(a) < 4 {
			return "SyntaxError"
		}
		n := len(sh.list())
		if at < 0 || at > n || op == "set" && at == n {
			return "IndexSizeError"
		}
		text := knownRules(fmt.Sprint(a[3]))
		if len(text) != 1 || text[0][0] != '@' && !strings.Contains(text[0], "{") {
			return "SyntaxError"
		}
		if op == "insert" {
			sh.rules = append(sh.rules, "")
			copy(sh.rules[at+1:], sh.rules[at:])
			sh.blocks = append(sh.blocks, nil)
			copy(sh.blocks[at+1:], sh.blocks[at:])
		}
		sh.rules[at], sh.blocks[at] = text[0], nil
		changed()
		return ""
	case "delete": // [delete, sheet, index]
		if at < 0 || at >= len(sh.list()) {
			return "IndexSizeError"
		}
		sh.rules = append(sh.rules[:at], sh.rules[at+1:]...)
		sh.blocks = append(sh.blocks[:at], sh.blocks[at+1:]...)
		changed()
		return ""
	case "disable": // [disable, sheet, on]
		if on := len(a) > 2 && toBoolAny(a[2]); on != sh.disabled {
			sh.disabled = on
			changed()
		}
	}
	return nil
}

// knownRules cuts CSS into its rules, without those whose selectors Chromium
// doesn't know: they aren't in a sheet's list, and can't be inserted.
func knownRules(text string) []string {
	return slices.DeleteFunc(css.SplitRules(text), func(r string) bool { return !css.KnownRule(r) })
}

func ruleList(rules []string) []any {
	out := make([]any, len(rules))
	for i, t := range rules {
		out[i] = t
	}
	return out
}
