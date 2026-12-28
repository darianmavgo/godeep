package content

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// The sheets that a style sheet imports download with it: it has come once they
// all have, and what waits for it (scripts, the first picture, its load event) waits
// for them too. Their rules stand before its own.

// importedSheet is an @import rule of a sheet.
type importedSheet struct {
	css.Import
	layer string // that its rules are in
	sheet *sheet // nil until it has come, and if there is none
}

// importsIn reports whether text has @import rules that count.
func importsIn(text string) bool {
	head, _ := css.ImportHead(text)
	return head != nil
}

// importsStyle reports whether the style element n imports sheets for the screen.
func (p *Page) importsStyle(n *dom.Node) bool {
	return n.Tag == "style" && !isNonScreenMedia(strings.TrimSpace(n.Get("media"))) && importsIn(p.styleText(n))
}

// parseImports are the @import rules among rules.
func parseImports(rules []string) (list []*importedSheet) {
	for _, r := range rules {
		if im, ok := css.ParseImport(r); ok {
			list = append(list, newImport(im))
		}
	}
	return list
}

func newImport(im css.Import) *importedSheet {
	i := &importedSheet{Import: im, layer: im.Layer}
	if im.Layered && i.layer == "" {
		i.layer = css.ImportLayer()
	}
	return i
}

// styleFetch is a style element as a sheet to come.
func (p *Page) styleFetch(n *dom.Node, text string) *sheetFetch {
	return &sheetFetch{done: make(chan struct{}), text: text, inline: true, readable: true, from: p.from(n)}
}

// importFetch is the sheet that s imports with im, or nil if that is s itself or one
// that s is there for. at is the line and column of the rule in a file, which who asked is
// said to be at only if shown. It runs on any goroutine.
func (s *sheetFetch) importFetch(im css.Import, at [2]int, shown bool) *sheetFetch {
	base := s.url
	if s.inline {
		base = s.from.doc.base
	}
	u, err := url.Parse(strings.TrimSpace(im.URL))
	if err != nil || base == nil || base.Opaque != "" && !u.IsAbs() {
		return nil
	}
	abs := fetch.Resolve(base, u)
	bare := func(u *url.URL) string {
		v := *u
		v.Fragment, v.RawFragment = "", ""
		return v.String()
	}
	for up := s; up != nil; up = up.up {
		if up.url != nil && bare(up.url) == bare(abs) || up.asked != nil && bare(up.asked) == bare(abs) {
			return nil
		}
	}
	f := fetchFrom{doc: s.from.doc, csp: s.from.csp, begun: time.Now(), charset: s.from.charset,
		sheetRule: at,
		cors:      im.CrossOrigin != "", crossorigin: im.CrossOrigin, integrity: im.Integrity}
	f.doc.base = base
	if s.up == nil {
		f.at = s.from.at
	}
	if f.by = s.from.by; f.by != nil {
		by := *f.by
		if !s.inline {
			by = fetch.Initiator{Type: "parser", URL: by.URL, Line: 1, Col: 1, Blocks: by.Blocks}
			if shown && at[0] != 0 {
				by.Line, by.Col = at[0], at[1]
			}
		}
		if f.by = &by; isNonScreenMedia(im.Media) {
			by.Blocks = "NonBlocking"
		}
	}
	if f.sheetAt = s.from.sheetAt; !s.inline {
		f.sheetAt = place{file: base.String(), line: 1, col: 1}
	}
	c := &sheetFetch{href: im.URL, up: s, asked: abs, from: f}
	if s.inline {
		c.from.policy = s.from.doc.policy
	} else {
		c.referrer, c.from.policy = s.url.String(), s.policy
		if c.from.policy == "" {
			c.from.policy = s.from.doc.policy
		}
	}
	if im.ReferrerPolicy != "" {
		c.from.policy = im.ReferrerPolicy
	}
	return c
}

// fetchSheetImports downloads what s, whose text is there, imports. It runs on any goroutine.
func (p *Page) fetchSheetImports(ctx context.Context, s *sheetFetch) {
	head, _ := css.ImportHead(s.text)
	places := css.ImportPlaces(s.text)
	for _, r := range head {
		if im, ok := css.ParseImport(r); ok {
			var at [2]int
			if n := len(s.imports); !s.inline && n < len(places) {
				before := s.text[:places[n]]
				line := before[strings.LastIndexByte(before, '\n')+1:]
				at = [2]int{strings.Count(before, "\n") + 1, len(utf16.Encode([]rune(line))) + 1}
			}
			s.imports = append(s.imports, s.importFetch(im, at, fetch.Styled(ctx)))
		}
	}
	var get []*sheetFetch
	for _, c := range s.imports {
		if c != nil {
			get = append(get, c)
		}
	}
	runPool(ctx, p.spawn, len(get), len(get), func(ctx context.Context, i int) { p.fetchSheet(ctx, get[i]) })
}

// cssOf is the text of s with the addresses in it made absolute, but for those of its
// imports.
func (p *Page) cssOf(s *sheetFetch) string {
	if s.inline || s.url == nil {
		return s.text
	}
	if p.cssReferrers == nil {
		p.cssReferrers = map[string]cssReferrer{}
	}
	head, rest := css.ImportHead(s.text)
	rest = rewriteStylesheetURLs(rest, s.url, s.policy, p.cssReferrers)
	if head == nil {
		return rest
	}
	return strings.Join(head, "\n") + "\n" + rest
}

// takeImports gives sh what has come for it as s.
func (p *Page) takeImports(sh *sheet, s *sheetFetch) {
	sh.src, sh.failed = s, false
	for i, c := range s.imports {
		if i < len(sh.imports) && c != nil {
			p.takeImport(sh, sh.imports[i], c)
		}
	}
}

func (p *Page) takeImport(sh *sheet, i *importedSheet, c *sheetFetch) {
	sh.failed = sh.failed || c.warn != ""
	if c.warn != "" {
		p.Warnings = append(p.Warnings, c.warn)
	}
	if c.refused {
		return
	}
	p.sheets.gen++
	i.sheet = &sheet{up: sh, rule: i, text: p.cssOf(c), opaque: !c.readable || c.warn != "", gen: p.sheets.gen, quirks: sh.quirks}
	i.sheet.readHead()
	p.takeImports(i.sheet, c)
}

// readHead finds the imports of a sheet.
func (s *sheet) readHead() {
	head, _ := css.ImportHead(s.text)
	s.imports = parseImports(head)
}

// root is the sheet that s is imported for, or s.
func (s *sheet) root() *sheet {
	for s.up != nil {
		s = s.up
	}
	return s
}

// around is what the rules of s are in.
func (s *sheet) around() []css.Around {
	if s.up == nil {
		if s.media == "" {
			return nil
		}
		return []css.Around{{Media: s.media}}
	}
	a := css.Around{Media: s.rule.Media, Layer: s.rule.layer}
	if a.Media == "all" {
		a.Media = ""
	}
	return append(s.up.around(), a)
}

// css are the rules that i brings.
func (i *importedSheet) css() []*css.Block {
	if i.sheet == nil || !i.Supported || isNonScreenMedia(i.Media) {
		return nil
	}
	return i.sheet.css()
}

// changeStyle gives the style element n, which scripts work on, the sheet text. What it
// imports comes later. Then, or soon if there is nothing to come, scripts are told.
func (p *Page) changeStyle(n *dom.Node, text string) {
	sh := p.setSheet(n, text)
	if p.Runtime == nil || p.JSDOM == nil || !isConnected(n) {
		return
	}
	if a := p.arriving; a != nil && a.sheets[n] != nil && a.sheets[n].text == text {
		return // the parser sees to it
	}
	if len(sh.imports) == 0 {
		p.Runtime.PostAll(func() {
			if p.sheets.of[n] == sh {
				p.linkDone(n, p.styleOK(n))
			}
		})
		return
	}
	s := p.styleFetch(n, text)
	p.later(func(ctx context.Context) { p.fetchSheetImports(ctx, s) }, func() {
		if p.sheets.of[n] != sh {
			return // it has other text by now
		}
		p.takeImports(sh, s)
		p.sheetsChanged(n)
		p.linkDone(n, p.styleOK(n))
	})
}

// styleOK reports whether what is in the style element n could be used, and what it
// imports has come.
func (p *Page) styleOK(n *dom.Node) bool {
	if c, seen := p.styleSeen.find(n); seen && !c.ok {
		return false
	}
	sh := p.sheets.of[n]
	return sh == nil || !sh.failed
}

// later does get on another goroutine, and then done. The load event waits.
func (p *Page) later(get func(context.Context), done func()) {
	rt := p.Runtime
	if rt == nil || p.fetcher == nil {
		return
	}
	ctx := p.loading()
	rt.Begin()
	p.holdLoad(1)
	p.spawn(func(context.Context) {
		get(ctx)
		rt.Post(func() {
			defer rt.Done()
			defer p.holdLoad(-1)
			done()
		})
	})
}

// insertImport loads what a script has put into sh as i.
func (p *Page) insertImport(sh *sheet, i *importedSheet) {
	root := sh.root()
	src := sh.src
	if src == nil {
		if root != sh || root.owner == nil || root.owner.Tag != "style" {
			return
		}
		src = p.styleFetch(root.owner, "")
		sh.src = src
	}
	c := src.importFetch(i.Import, [2]int{}, false)
	if c == nil {
		return
	}
	root.open++
	p.later(func(ctx context.Context) { p.fetchSheet(ctx, c) }, func() {
		root.open--
		if !slices.Contains(sh.imports, i) {
			return
		}
		p.takeImport(sh, i, c)
		if root.owner != nil && p.sheets.of[root.owner] == root {
			p.sheetsChanged(root.owner)
			if root.open == 0 {
				p.linkDone(root.owner, c.warn == "")
			}
		}
	})
}

// importedID is the number that scripts have for the sheet of rule at of sh, and its
// address.
func (p *Page) importedID(sh *sheet, at int) any {
	rules := sh.list()
	if at < 0 || at >= len(rules) || !isImport(rules[at]) {
		return nil
	}
	i := sh.imports[countImports(rules[:at])]
	c := i.sheet
	if c == nil || !i.Supported {
		return nil
	}
	s := &p.sheets
	if c.number == 0 {
		if s.made == nil {
			s.made = map[int]*sheet{}
		}
		s.imported++
		c.number = -importedIDs - s.imported
		s.made[c.number] = c
	}
	return []any{c.number, c.src.asked.String()}
}

// importedIDs is above the numbers of the sheets that scripts make.
const importedIDs = 1 << 40

func isImport(rule string) bool {
	return len(rule) > 7 && strings.EqualFold(rule[:7], "@import")
}

func countImports(rules []string) (n int) {
	for _, r := range rules {
		if isImport(r) {
			n++
		}
	}
	return n
}

// mayInsert reports whether rule can stand at place at in the rules of a sheet (Chromium's
// StyleSheetContents::WrapperInsertRule).
func mayInsert(rules []string, at int, rule string) bool {
	lead := slices.IndexFunc(rules, isImport)
	if lead < 0 {
		return !isImport(rule) || at == 0
	}
	end := lead + countImports(rules)
	order := len(rule) > 6 && strings.EqualFold(rule[:6], "@layer") && !strings.Contains(rule, "{")
	switch {
	case at < lead, at == lead && order:
		return order
	case at < end, at == end && isImport(rule):
		return isImport(rule)
	}
	return !isImport(rule)
}

// importText is what scripts read of an @import rule: [address, layer, supports, media,
// text], where layer and supports are nil if it has none.
func importText(rule string) any {
	im, ok := css.ParseImport(rule)
	if !ok {
		return nil
	}
	out := []any{im.URL, nil, nil, im.Media, im.String()}
	if im.Layered {
		out[1] = im.Layer
	}
	if im.Conditional {
		out[2] = im.Supports
	}
	return out
}

// usableStyle reports whether what came with h is a style sheet for a browser. refused: it is
// not to be had at all. own: the page's own server sent it.
func usableStyle(h http.Header, quirks, own bool) (ok, refused bool) {
	kind, _, _ := strings.Cut(fetch.ContentType(h), ";")
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "text/css" {
		return true, false
	}
	if strings.EqualFold(strings.TrimSpace(h.Get("X-Content-Type-Options")), "nosniff") {
		return false, true
	}
	return kind == "" || kind == "application/x-unknown-content-type" || quirks && own, false
}

// quirky reports whether the document has no doctype.
func quirky(doc *dom.Node) bool { return doc != nil && doc.Quirks() }
