package content

import (
	"fmt"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// sheet is a stylesheet of the page: of a style or link element, or made by
// a script.
type sheet struct {
	nr       int64     // see serial
	owner    *dom.Node // nil if a script made it
	written  *dom.Node // what a style element has its text in
	text     string    // as it came; stale once split
	media    string    // of the owner
	disabled bool
	said     string // by the attribute media
	opaque   bool   // it came from another site, which didn't let scripts read it
	gen      int    // changes when text is replaced

	quirks bool     // it's for a document in quirks mode
	off    bool     // the link has the attribute disabled
	split  bool     // scripts look at its rules one by one
	rules  []string // if split
	blocks []*css.Block

	touched bool   // scripts have changed the rules
	raw     string // the text as it came, if text is another
	edited  bool   // the developer tools gave it its text,
	own     string // and this is what its element had
	ours    bool   // they made it

	imports []*importedSheet  // its @import rules
	first   *css.Block        // the order of layers that stands before them
	src     *sheetFetch       // how it came; nil if it's not known
	module  string            // the address of the module that it is
	came    string            // and its text, before the addresses in it were made absolute
	failed  bool              // one of its imports did not come
	up      *sheet            // the sheet that imports it,
	rule    *importedSheet    // with this
	at      *dom.Node         // the parent of owner, or the shadow root it is right in, when blocks were made
	inner   bool              // it is in a shadow tree
	open    int               // imports that scripts have put in, and that are to come
	number  int               // that scripts have for an imported sheet
	env     map[string]string // what env() stands for on an emulated device
}

// sheets are the stylesheets of a page.
type sheets struct {
	of       map[*dom.Node]*sheet
	made     map[int]*sheet         // by the number the script gave it
	adopted  map[*dom.Node][]*sheet // by document or shadow root
	ua       *css.Block
	quirky   bool                // ua is for quirks mode
	env      map[string]string   // what env() stands for, nil on a common window
	fonts    map[*css.Block]bool // whose @font-face rules are declared
	dirty    bool
	gen      int
	imported int // sheets that scripts have a number for
	watch    []*func()
	styled   []*func() // of WatchStyled
	looks    []*LookWatcher
	lost     map[*dom.Node]*sheet // of links whose file can't be had
	stirred  bool                 // watch is to be told of a change
	checked  bool                 // checkSheets has seen the document as it is
	ours     []*sheet             // of the developer tools
	wrote    map[string]string    // rules as cssText has them
	modules  map[string]string    // the texts of the style sheets that scripts import, by address
}

func (p *Page) setSheet(owner *dom.Node, text string) *sheet {
	sh := p.newSheet(owner, text)
	p.sheetsChanged(owner)
	return sh
}

func (p *Page) newSheet(owner *dom.Node, text string) *sheet {
	s := &p.sheets
	if s.of == nil {
		s.of = map[*dom.Node]*sheet{}
	}
	s.gen++
	media := strings.TrimSpace(owner.Get("media"))
	sh := &sheet{owner: owner, text: text, media: media, said: media, gen: s.gen, quirks: quirky(p.Doc)}
	sh.readHead()
	s.of[owner] = sh
	s.stirred = true
	return sh
}

// sheetsChanged notes that the styles at n, or in the shadow tree it is in,
// may differ.
func (p *Page) sheetsChanged(n *dom.Node) {
	p.sheets.checked = false
	p.sheets.stirred = true
	p.stylesDirty = true
	p.frameDirty = true
	if n != nil {
		for n.Parent != nil {
			n = n.Parent
		}
		if n.ShadowHost != nil {
			n.ShadowHost.MarkStyle(dom.StyleKids)
			return // the document's own are as they were
		}
	}
	p.sheets.dirty = true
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

func ofSheet(n *dom.Node) bool { return n.Tag == "style" || n.Tag == "link" }

// inSheet reports whether n is an element with a stylesheet, or in one.
func inSheet(n *dom.Node) bool {
	for ; n != nil; n = n.Parent {
		if ofSheet(n) {
			return true
		}
	}
	return false
}

// holdSheet reports whether an element with a stylesheet may be among kids or in
// them. It doesn't look through many.
func holdSheet(kids []*dom.Node) bool {
	left := 1000
	var held func(n *dom.Node) bool
	held = func(n *dom.Node) bool {
		if left--; left < 0 || ofSheet(n) {
			return true
		}
		return slices.ContainsFunc(n.Children, held) || n.ShadowRoot != nil && held(n.ShadowRoot)
	}
	return slices.ContainsFunc(kids, held)
}

// checkSheets notices elements with a stylesheet that left the page, or whose
// text or media changed.
func (p *Page) checkSheets() {
	p.sheets.checked = true
	p.checkEnv()
	for n := range p.sheets.lost {
		if !isConnected(n) || p.sheets.of[n] != nil {
			delete(p.sheets.lost, n)
			p.sheets.stirred = true
		}
	}
	for n, s := range p.sheets.of {
		if !isConnected(n) {
			delete(p.sheets.of, n)
			p.styleSeen.drop(n)
			p.sheets.dirty = p.sheets.dirty || !s.inner
			p.sheets.stirred = true
			continue
		}
		if n.Tag == "style" {
			if t := p.styleText(n); t != s.given() {
				p.changeStyle(n, t)
				continue
			}
			if len(n.Children) > 0 && n.Children[0] != s.written { // put in again, as it was
				s.written = n.Children[0]
				p.sheets.dirty = p.sheets.dirty || p.otherLocals
			}
		}
		if s.at != nil && s.at != n.Parent && s.implicit() { // it is for what is around it
			p.sheetsChanged(s.at)
			p.sheetsChanged(n)
			s.forget()
		}
		if off := n.Tag == "link" && n.HasAttr("disabled"); off != s.off {
			s.off = off
			p.sheetsChanged(n)
		}
		if m := strings.TrimSpace(n.Get("media")); m != s.said {
			s.media, s.said = m, m
			s.forget()
			p.sheetsChanged(n)
		}
	}
}

// css returns the parsed rules of the sheet.
func (s *sheet) css() []*css.Block {
	if s.disabled || isNonScreenMedia(s.media) || s.owner != nil && s.owner.Tag == "link" && s.owner.HasAttr("disabled") {
		return nil
	}
	if s.owner != nil {
		s.at = s.owner.Parent
	}
	if s.split {
		for i, t := range s.rules {
			if s.blocks[i] == nil {
				s.blocks[i] = s.block(t)
			}
		}
		if len(s.imports) > 0 {
			var out []*css.Block
			k := 0
			for i, t := range s.rules {
				if isImport(t) {
					out = append(out, s.imports[k].css()...)
					k++
				} else {
					out = append(out, s.blocks[i])
				}
			}
			return out
		}
	} else if s.blocks == nil && s.text != "" {
		s.blocks = []*css.Block{s.block(s.text)}
	}
	if !s.split && len(s.imports) > 0 {
		var out []*css.Block
		if s.first == nil {
			head, _ := css.ImportHead(s.text)
			s.first = s.block(strings.Join(head, "\n"))
		}
		out = append(out, s.first)
		for _, i := range s.imports {
			out = append(out, i.css()...)
		}
		return append(out, s.blocks...)
	}
	return s.blocks
}

func (s *sheet) block(text string) *css.Block {
	if !s.quirks {
		return s.blockOf(text)
	}
	b := s.blockOf(css.Quirky(text, false))
	b.FoldNames()
	return b
}

// implicit reports whether a rule of the sheet depends on where its element is.
func (s *sheet) implicit() bool {
	if slices.ContainsFunc(s.blocks, func(b *css.Block) bool { return b != nil && b.Implicit() }) {
		return true
	}
	return slices.ContainsFunc(s.imports, func(i *importedSheet) bool { return i.sheet != nil && i.sheet.implicit() })
}

func (s *sheet) blockOf(text string) *css.Block {
	text = withEnv(text, s.root().env)
	if s.up != nil {
		return css.NewBlockIn(text, css.OriginAuthor, s.around()).OwnedBy(s.root().owner)
	}
	if s.media != "" && !strings.EqualFold(s.media, "all") {
		text = "@media " + s.media + " { " + text + " }"
	}
	return css.NewBlock(text, css.OriginAuthor).OwnedBy(s.owner)
}

// list splits the sheet into rules.
func (s *sheet) list() []string {
	if !s.split {
		head, rest := css.ImportHead(s.text)
		if len(s.imports) == 0 { // a script made it
			head = slices.DeleteFunc(head, isImport)
		}
		s.rules = append(head, slices.DeleteFunc(knownRules(rest), func(r string) bool {
			return isImport(r) || r != "" && r[0] != '@' && !strings.Contains(r, "{") || len(r) > 8 && strings.EqualFold(r[:8], "@charset")
		})...)
		s.split = true
		s.blocks = make([]*css.Block, len(s.rules))
	}
	return s.rules
}

// fontsAgain has all font rules declared anew.
func (p *Page) fontsAgain() {
	if len(p.webFonts) > 0 {
		p.webFonts, p.fonts = nil, skia.NewFonts()
		p.genericFonts()
		p.addScriptFonts()
	}
	p.sheets.fonts = map[*css.Block]bool{}
}

// loadSheets gives the styler the rules of all stylesheets.
func (p *Page) loadSheets() {
	s := &p.sheets
	if q := quirky(p.Doc); p.styler == nil || q != s.quirky { // document.write changes the mode
		ua := css.UserAgent
		if s.quirky = q; q {
			ua += css.QuirkySheet
		}
		s.ua = css.NewBlock(ua, css.OriginUA)
	}
	if p.styler == nil {
		for _, sh := range s.of {
			sh.forget()
		}
		for _, sh := range s.made {
			sh.forget()
		}
		p.fontsAgain()
		p.styler = css.NewStyler(css.NewRuleSet(nil))
		p.styler.Shadow = p.shadowCSS
		p.styler.Animate, p.styler.Moving = p.animated, p.hasMotion
		p.styler.Measure(p.fontMetrics)
		p.styler.Register(p.registered)
	}
	if p.otherLocals { // a rule of a sheet that changes finds other fonts now
		p.otherLocals = false
		p.fontsAgain()
	}
	blocks := []*css.Block{s.ua}
	add := func(sh *sheet) {
		parsed := p.traceSheet(sh)
		sh.env = s.env
		l := sh.css()
		parsed()
		for _, b := range l {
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
	for _, sh := range s.ours {
		add(sh)
	}
	p.styler.SetSheets(p.Doc, blocks)
	for who := range p.motions.moving { // the keyframes may be others
		p.styler.Tick(who.n)
	}
	s.dirty, s.stirred = false, true
}

// forget drops the parsed rules.
func (s *sheet) forget() {
	s.blocks, s.first = nil, nil
	if s.split {
		s.blocks = make([]*css.Block, len(s.rules))
	}
	for _, i := range s.imports {
		if i.sheet != nil {
			i.sheet.forget()
		}
	}
}

// shadowCSS are the stylesheets of a shadow tree.
func (p *Page) shadowCSS(root *dom.Node) (l []*css.Block) {
	root.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || n.Tag != "style" && n.Tag != "link" {
			return
		}
		sh := p.sheets.of[n]
		if n.Tag == "style" {
			if text := p.styleText(n); sh == nil && importsIn(text) { // they aren't there yet
				l = append(l, css.NewBlock(withEnv(text, p.sheets.env), css.OriginAuthor).OwnedBy(n))
			} else if sh == nil || sh.given() != text {
				sh = p.newSheet(n, text)
			}
		}
		if sh != nil {
			sh.inner, sh.env = true, p.sheets.env
			l = append(l, sh.css()...)
		}
	})
	for _, sh := range p.sheets.adopted[root] {
		sh.env = p.sheets.env
		l = append(l, sh.css()...)
	}
	return l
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
	if op == "frames" { // [frames, 0, prelude]: the name in it
		_, name, _ := strings.Cut(strings.ReplaceAll(fmt.Sprint(a[2]), "keyframes", "\x00"), "\x00")
		name, _ = css.KeyframesName(name)
		return name
	}
	if op == "plain" { // [plain, 0, body]: without the important declarations, which keyframes don't have
		return css.PlainBody(fmt.Sprint(a[2]))
	}
	if op == "import" { // [import, 0, text]
		return importText(fmt.Sprint(a[2]))
	}
	if op == "container" { // [container, 0, prelude]
		text, asks := css.ContainerText(fmt.Sprint(a[2]))
		out := []any{text}
		for _, q := range asks {
			out = append(out, q[0], q[1])
		}
		return out
	}
	if op == "property" { // [property, 0, text]
		return propertyRule(fmt.Sprint(a[2]))
	}
	if op == "adopt" { // [adopt, document or shadow root, sheets]
		root := p.JSDOM.Node(id)
		ids, _ := a[2].([]any)
		if root == nil {
			return nil
		}
		var list []*sheet
		for _, v := range ids {
			nr := toIntAny(v)
			sh := s.made[nr]
			if sh == nil && nr < 0 { // nothing was put in it yet
				if s.made == nil {
					s.made = map[int]*sheet{}
				}
				sh = &sheet{quirks: quirky(p.Doc)}
				s.made[nr] = sh
			}
			if sh != nil {
				list = append(list, sh)
			}
		}
		if s.adopted == nil {
			s.adopted = map[*dom.Node][]*sheet{}
		}
		if s.adopted[root] = list; list == nil {
			delete(s.adopted, root)
		}
		p.tellWatchers()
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
			sh = &sheet{quirks: quirky(p.Doc)}
			s.made[id] = sh
		}
	} else {
		if owner = p.JSDOM.Node(id); owner == nil || !isConnected(owner) {
			if op == "insert" && len(a) > 3 && len(knownRules(fmt.Sprint(a[3]))) != 1 {
				return "SyntaxError"
			}
			return nil
		}
		if owner.Tag == "style" {
			if sh = s.of[owner]; sh == nil || sh.given() != p.styleText(owner) {
				if text := p.styleText(owner); importsIn(text) {
					p.changeStyle(owner, text)
				} else {
					p.setSheet(owner, text)
				}
			}
		}
		if sh = s.of[owner]; sh == nil {
			return nil
		}
	}
	changed := func() {
		if root := sh.root(); root != sh {
			if root.owner != nil {
				p.sheetsChanged(root.owner)
			}
			return
		}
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
	case "imported": // [imported, sheet, index]
		return p.importedID(sh, at)
	case "rules":
		return ruleList(sh.list())
	case "replace": // [replace, sheet, text]
		if len(a) > 2 {
			s.gen++
			sh.text, sh.split, sh.rules, sh.blocks, sh.gen = fmt.Sprint(a[2]), false, nil, nil, s.gen
			sh.touched, sh.raw = false, ""
			if len(s.watch) > 0 {
				sh.raw = sh.text // the developer tools show it as it came
			}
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
		im, isIm := css.ParseImport(text[0])
		if name := strings.ToLower(text[0]); strings.HasPrefix(name, "@charset") || isImport(name) && !isIm {
			return "SyntaxError"
		}
		if op == "insert" {
			if isIm && owner == nil && sh.up == nil {
				return "Constructed"
			}
			if !mayInsert(sh.rules, at, text[0]) {
				return "HierarchyRequestError"
			}
			if isIm {
				i := newImport(im)
				sh.imports = slices.Insert(sh.imports, countImports(sh.rules[:at]), i)
				defer p.insertImport(sh, i)
			}
			sh.rules = append(sh.rules, "")
			copy(sh.rules[at+1:], sh.rules[at:])
			sh.blocks = append(sh.blocks, nil)
			copy(sh.blocks[at+1:], sh.blocks[at:])
		}
		sh.rules[at], sh.blocks[at], sh.touched = text[0], nil, true
		changed()
		return ""
	case "delete": // [delete, sheet, index]
		if at < 0 || at >= len(sh.list()) {
			return "IndexSizeError"
		}
		if isImport(sh.rules[at]) {
			k := countImports(sh.rules[:at])
			sh.imports = slices.Delete(sh.imports, k, k+1)
		}
		sh.rules = append(sh.rules[:at], sh.rules[at+1:]...)
		sh.blocks = append(sh.blocks[:at], sh.blocks[at+1:]...)
		sh.touched = true
		changed()
		return ""
	case "media":
		return sh.media
	case "module": // [module, sheet, address]
		if len(a) > 2 {
			sh.module = fmt.Sprint(a[2])
			if sh.came = s.modules[sh.module]; sh.raw != "" {
				sh.raw = sh.came
			}
		}
	case "setMedia": // [setMedia, sheet, text]
		if len(a) > 2 && sh.media != fmt.Sprint(a[2]) {
			sh.media = fmt.Sprint(a[2])
			sh.forget()
			changed()
		}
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

// propertyRule is the text of a @property rule as scripts see it: its name, its
// syntax, "true" or "false" for inherits, its initial value, and its text.
func propertyRule(text string) []any {
	head, body, _ := strings.Cut(strings.TrimSpace(text), "{")
	if len(head) < len("@property") {
		return nil
	}
	r := css.ReadPropertyRule(head[len("@property"):], strings.TrimSuffix(strings.TrimSpace(body), "}"))
	out := []any{r.Name, nil, r.Inherits, nil, r.String()}
	if r.Syntax != nil {
		out[1] = *r.Syntax
	}
	if r.Initial != nil {
		out[3] = *r.Initial
	}
	return out
}
