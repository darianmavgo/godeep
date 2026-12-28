package devtools

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// CSS: what stands beside the tree of elements. Sheets are here; cssrules.go has the
// rules that are for an element, and cssedit.go changes them. It follows Chromium's
// inspector_css_agent.cc and inspector_style_sheet.cc.

func init() { Register("CSS", newStyles) }

// styles is the domain CSS of a session.
type styles struct {
	unplace  func() // see placeless
	s        *Session
	on       bool
	wanted   bool          // enable was asked for
	fetched  *content.Page // whose texts Chromium would have fetched for this client
	quiet    bool          // the client's own change
	due      bool          // sync is to run
	p        *content.Page // of the command's node, or the tab's
	stops    []func()
	heard    map[*content.Page]bool
	sheets   []*openSheet  // the strongest last
	inTrees  []placedSheet // those sheets, once for each tree
	by       map[any]*openSheet
	named    map[string]*openSheet
	ua       map[string]*openSheet // the browser's own, by their texts
	inline   map[string]*dom.Node
	inlines  map[*dom.Node]string
	ours     map[any]bool // sheets for new rules
	forced   map[*dom.Node][]string
	placed   map[*dom.Node]bool     // that are at a place they were told to be at
	starting map[*dom.Node][]string // that have @starting-style, or whose pseudo-elements do
	above    []*dom.Node            // are :focus-within for them
	used     map[*css.SourceRule]bool
	track    bool // which rules are used
	watched  [][2]string
	seen     map[*dom.Node]string // what of the watched properties each has
	styledAt int
	asked    func(any, error) // answers takeComputedStyleUpdates
	looks    bool             // is to see whether it can
	told     int              // the node whose styles the client hears of
	toldSeen content.StyleSeen
	telling  bool
}

// openSheet is a sheet as the client knows it.
type openSheet struct {
	content.InspectedSheet
	id     string
	origin string
	p      *content.Page
	src    *css.Source
	lines  []int // where each line starts
}

// sheetID is the styleSheetId of the sheet with a number.
func sheetID(nr int64) string { return fmt.Sprintf("style-sheet-%d-%d", os.Getpid(), nr) }

// placedSheet is a sheet in one of the trees that it is for.
type placedSheet struct {
	*openSheet
	root *dom.Node
}

func newStyles(s *Session) Part {
	a := &styles{s: s}
	a.clear()
	return Part{
		Commands: a.commands(),
		Page: func(*content.Page) {
			a.leave()
			if a.on {
				a.soon()
			}
		},
		Close: func() { a.restore(); a.leave(); a.placeless() },
	}
}

func (a *styles) commands() Commands {
	all := Commands{
		"getMatchedStylesForNode":          a.matched,
		"getInlineStylesForNode":           a.inlineStyles,
		"getComputedStyleForNode":          a.computed,
		"getStyleSheetText":                a.sheetText,
		"getLayersForNode":                 a.layers,
		"getLonghandProperties":            a.longhands,
		"getEnvironmentVariables":          a.environment,
		"getBackgroundColors":              a.backgrounds,
		"getAnimatedStylesForNode":         a.animated,
		"getPlatformFontsForNode":          a.fonts,
		"getLocationForSelector":           a.places,
		"collectClassNames":                a.classNames,
		"resolveValues":                    a.resolve,
		"setStyleTexts":                    a.quietly(a.setStyles),
		"setStyleSheetText":                a.quietly(a.setSheet),
		"setRuleSelector":                  a.quietly(a.setSelector),
		"setKeyframeKey":                   a.quietly(a.setKey),
		"setPropertyRulePropertyName":      a.quietly(a.setPropertyName),
		"setMediaText":                     a.setHead("media", "media"),
		"setSupportsText":                  a.setHead("supports", "supports"),
		"setScopeText":                     a.setHead("scope", "scope"),
		"setContainerQueryText":            a.setHead("container", "containerQuery"),
		"setContainerQueryConditionText":   a.setHead("container", "containerQuery"),
		"addRule":                          a.quietly(a.addRule),
		"createStyleSheet":                 a.create,
		"forcePseudoState":                 a.force,
		"forceStartingStyle":               a.forceStarting,
		"forcePositionTryOption":           a.forcePlace,
		"setEffectivePropertyValueForNode": a.setEffective,
		"trackComputedStyleUpdatesForNode": a.trackNode,
		"trackComputedStyleUpdates":        a.trackComputed,
		"takeComputedStyleUpdates":         a.takeComputed,
		"startRuleUsageTracking":           a.startUsage,
		"takeCoverageDelta":                a.takeUsage,
		"stopRuleUsageTracking":            a.stopUsage,
	}
	for name, do := range all {
		all[name] = func(c *Call) (any, error) {
			if !a.on {
				return nil, errors.New("CSS agent was not enabled")
			}
			if c.Page == nil {
				return nil, errors.New("Document is not active")
			}
			a.p = c.Page
			a.sync()
			return do(c)
		}
	}
	all["enable"] = a.enable
	all["disable"] = a.disable
	all["getMediaQueries"] = a.mediaQueries // knows of none before enable
	all["setLocalFontsEnabled"] = func(c *Call) (any, error) { return a.s.device.localFonts(c) }
	return all
}

// enable switches the domain on. Chromium first fetches the page and its sheets once more,
// for their texts (inspector_resource_content_loader.cc). They are here, but a client may
// count on the answers to what it asked for with this coming before the sheets.
func (a *styles) enable(c *Call) (any, error) {
	if !a.s.nodes.on {
		return nil, errors.New("DOM agent needs to be enabled first.")
	}
	p := a.s.page
	on := func() {
		if !a.on {
			a.on = true
			a.unplace = a.s.target.Watch().Styles()
			a.s.stylesOn.Store(true)
			a.watch()
		}
	}
	if a.on || a.fetched == p || p == nil || p.URL == "" || strings.HasPrefix(p.URL, "about:") || a.s.Paused() != "" {
		on()
		return nil, nil
	}
	a.wanted = true
	answer := c.Later()
	a.s.target.Do(func(*content.Page) {
		if a.s.over {
			return
		}
		if a.fetched = a.s.page; a.wanted { // else it was switched off again
			on()
		}
		answer(nil, nil)
	})
	return nil, nil
}

// placeless ends that @import rules are looked for (fetch.Watch.Styles).
func (a *styles) placeless() {
	if a.unplace != nil {
		a.unplace()
		a.unplace = nil
	}
}

func (a *styles) disable(*Call) (any, error) {
	if e := a.s.device; e != nil && e.now.NoLocalFonts {
		e.now.NoLocalFonts = false
		e.apply()
	}
	a.restore()
	a.leave()
	a.placeless()
	a.on, a.wanted = false, false
	a.s.stylesOn.Store(false)
	return nil, nil
}

func (a *styles) clear() {
	a.sheets, a.inTrees, a.ua, a.heard, a.p, a.due, a.used, a.seen, a.above = nil, nil, map[string]*openSheet{}, map[*content.Page]bool{}, nil, false, nil, nil, nil
	if a.track { // goes on in the next page
		a.used = map[*css.SourceRule]bool{}
	}
	a.by, a.named = map[any]*openSheet{}, map[string]*openSheet{}
	a.inline, a.inlines = map[string]*dom.Node{}, map[*dom.Node]string{}
	a.told, a.toldSeen, a.telling, a.looks = 0, content.StyleSeen{}, false, false
	if a.asked != nil {
		a.asked(obj{"nodeIds": []int{}}, nil)
		a.asked = nil
	}
	a.ours, a.forced = map[any]bool{}, map[*dom.Node][]string{}
	a.placed = map[*dom.Node]bool{}
	a.starting = map[*dom.Node][]string{}
}

// leave forgets the page.
func (a *styles) leave() {
	for _, stop := range a.stops {
		stop()
	}
	a.stops = nil
	a.clear()
}

func (a *styles) nodes() *Nodes { return a.s.Nodes() }

// pageOf is the page that n is in: the tab's or that of a frame.
func (a *styles) pageOf(n *dom.Node) *content.Page {
	if n != nil {
		if p := a.nodes().Page(n); p != nil {
			return p
		}
	}
	return a.s.page
}

func (a *styles) watch() { a.sync() }

func (a *styles) hear(p *content.Page) {
	tab := a.s.page
	a.heard[p] = true
	a.stops = append(a.stops, p.WatchLooks(&content.LookWatcher{
		Fonts: a.tellFont,
		Media: func() { a.s.Event("CSS.mediaQueryResultChanged", obj{}) },
	}))
	a.stops = append(a.stops, p.WatchStyled(func() { a.restyled(p) }))
	a.stops = append(a.stops, p.WatchSheets(func() { // in the middle of finding the styles
		if a.s.page == tab {
			a.soon()
		}
	}))
}

// soon tells of the sheets once what the page does now is done. Chromium too collects the
// news of sheets until the task ends, so scripts that run in it are told of first.
func (a *styles) soon() {
	tab := a.s.page
	if a.due || tab == nil {
		return
	}
	a.due = true
	a.s.target.Do(func(now *content.Page) {
		if a.due && a.on && now == tab && a.s.page == tab && !a.s.over {
			a.sync()
		}
	})
}

// tellFont tells of a font that has come, or with nil that there are others now.
func (a *styles) tellFont(n *content.FontNews) {
	if n == nil {
		a.s.Event("CSS.fontsUpdated", obj{})
		return
	}
	f := obj{"fontFamily": n.Family, "fontStyle": n.Style, "fontVariant": "normal", "fontWeight": n.Weight, "fontStretch": n.Stretch, "fontDisplay": n.Display,
		"unicodeRange": n.Range, "src": n.URL, "platformFontFamily": n.Platform}
	if len(n.Axes) > 0 {
		var l []obj
		for _, x := range n.Axes {
			l = append(l, obj{"tag": x.Tag, "name": x.Name, "minValue": x.Min, "maxValue": x.Max, "defaultValue": x.Default})
		}
		f["fontVariationAxes"] = l
	}
	a.s.Event("CSS.fontsUpdated", obj{"font": f})
}

// sync tells the client of sheets that came, went or changed.
func (a *styles) sync() {
	p := a.s.page
	if p == nil {
		return
	}
	a.due = false
	there := map[any]bool{}
	var list []*openSheet
	a.inTrees = nil
	var each func(p *content.Page)
	each = func(p *content.Page) {
		first := !a.heard[p]
		if first {
			a.hear(p)
		}
		list = a.know(p, list, there)
		if first {
			for _, f := range p.LoadedFonts() {
				a.tellFont(f)
			}
		}
		p.Frames(func(_ *dom.Node, sub *content.Page) { each(sub) })
	}
	each(p)
	for key, o := range a.by {
		if !there[key] {
			delete(a.by, key)
			delete(a.named, o.id)
			a.s.Event("CSS.styleSheetRemoved", map[string]any{"styleSheetId": o.id})
		}
	}
	a.sheets = list
}

// know adds the sheets of p to list.
func (a *styles) know(p *content.Page, list []*openSheet, there map[any]bool) []*openSheet {
	for _, in := range p.InspectSheets() {
		seen := there[in.Key()] // another tree has it too
		there[in.Key()] = true
		o := a.by[in.Key()]
		if o == nil {
			o = &openSheet{InspectedSheet: in, p: p, id: sheetID(in.Number()), origin: "regular"}
			if in.Ours {
				o.origin = "inspector"
			}
			o.read(p)
			a.by[in.Key()], a.named[o.id] = o, o
			a.s.Event("CSS.styleSheetAdded", map[string]any{"header": a.header(o)})
		} else if o.Text != in.Text {
			o.InspectedSheet = in
			o.read(p)
			if !a.quiet {
				a.s.Event("CSS.styleSheetChanged", map[string]any{"styleSheetId": o.id})
			}
		} else if !seen {
			other := !slices.Equal(o.Gone, in.Gone)
			if o.InspectedSheet = in; other {
				o.read(p)
			}
		}
		a.inTrees = append(a.inTrees, placedSheet{o, in.Root})
		if !seen {
			list = append(list, o)
		}
	}
	return list
}

func (o *openSheet) read(p *content.Page) {
	o.src = css.NewSource(o.Text, css.OriginAuthor, o.In, o.Root)
	o.src.Drop(o.Gone)
	o.src.OwnedBy(o.Holder())
	if p.Quirks() {
		o.src.Quirks()
	}
	o.lines = lineStarts(o.Text)
	for _, r := range o.src.Wrong {
		line, col := place(o.Text, o.lines, r.At)
		if line == 0 {
			col += o.Col
		}
		p.SheetIssue(r, o.Address, o.Line+line+1, col+1)
	}
}

func lineStarts(text string) []int {
	l := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			l = append(l, i+1)
		}
	}
	return l
}

// units is the length of s in UTF-16.
func units(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

// place is a position in a text: line and column, in UTF-16, from 0.
func place(text string, lines []int, at int) (line, col int) {
	line = sort.SearchInts(lines, at+1) - 1
	return line, units(text[lines[line]:at])
}

// offset is the position in bytes of a line and column, or -1.
func offset(text string, lines []int, line, col int) int {
	if line < 0 || line >= len(lines) || col < 0 {
		return -1
	}
	i := lines[line]
	for ; col > 0 && i < len(text); col-- {
		r, n := utf8.DecodeRuneInString(text[i:])
		if r > 0xffff {
			col--
		}
		if i += n; r == '\n' {
			return -1
		}
	}
	if col > 0 {
		return -1
	}
	return i
}

type sourceRange struct {
	StartLine   int `json:"startLine" need:""`
	StartColumn int `json:"startColumn" need:""`
	EndLine     int `json:"endLine" need:""`
	EndColumn   int `json:"endColumn" need:""`
}

func (o *openSheet) at(s css.Span) *sourceRange {
	var r sourceRange
	r.StartLine, r.StartColumn = place(o.Text, o.lines, s.From)
	r.EndLine, r.EndColumn = place(o.Text, o.lines, s.To)
	return &r
}

// span is r in bytes.
func (r sourceRange) span(text string) (css.Span, error) {
	for i, n := range []int{r.StartLine, r.StartColumn, r.EndLine, r.EndColumn} {
		if n < 0 {
			return css.Span{}, errors.New("range." + []string{"startLine", "startColumn", "endLine", "endColumn"}[i] + " must be a non-negative integer")
		}
	}
	lines := lineStarts(text)
	s := css.Span{From: offset(text, lines, r.StartLine, r.StartColumn), To: offset(text, lines, r.EndLine, r.EndColumn)}
	if s.From < 0 || s.To < 0 {
		return s, errors.New("Specified range is out of bounds")
	}
	if s.To < s.From {
		return s, errors.New("Range start must not succeed its end")
	}
	return s, nil
}

func (a *styles) header(o *openSheet) map[string]any {
	line, col := place(o.Text, o.lines, len(o.Text))
	if line == 0 {
		col += o.Col
	}
	h := map[string]any{
		"styleSheetId": o.id, "frameId": a.nodes().FrameIDOf(o.p.Doc), "sourceURL": o.Address, "origin": o.origin, "title": "",
		"disabled": o.Disabled, "isInline": o.Inline && (o.Line != 0 || o.Col != 0), "isMutable": o.Changed || o.Constructed || o.Ours, "isConstructed": o.Constructed,
		"startLine": o.Line, "startColumn": o.Col, "length": units(o.Text), "endLine": o.Line + line, "endColumn": col,
	}
	if o.Constructed || o.Importer() != nil {
		h["loadingFailed"] = false
	}
	if o.Constructed && !o.Module || o.Ours || o.Inline && o.Line == 0 && o.Col == 0 {
		h["sourceURL"] = ""
	}
	if o.Owner != nil {
		h["ownerNode"] = a.nodes().Backend(o.Owner)
		h["title"] = o.Owner.Get("title")
		if o.Owner.Tag == "link" {
			h["loadingFailed"] = o.Failed
		}
	}
	if u := lastPragma(o.Text, "sourceURL"); u != "" {
		h["sourceURL"], h["hasSourceURL"] = u, true
	}
	if u := lastPragma(o.Text, "sourceMappingURL"); u != "" {
		h["sourceMapURL"] = u
	}
	return h
}

// lastPragma is what the last comment like /*# name=value */ says.
func lastPragma(text, name string) string {
	for {
		i := strings.LastIndex(text, "/*")
		if i < 0 {
			return ""
		}
		body, _, _ := strings.Cut(text[i+2:], "*/")
		if len(body) > 1 && (body[0] == '#' || body[0] == '@') {
			if v, ok := strings.CutPrefix(strings.TrimSpace(body[1:]), name+"="); ok && !strings.ContainsAny(v, "\"' \t\n") {
				return v
			}
		}
		text = text[:i]
	}
}

func (a *styles) sheet(id string) (*openSheet, error) {
	if o := a.named[id]; o != nil {
		return o, nil
	}
	return nil, errors.New("No style sheet with given id found")
}

func (a *styles) sheetText(c *Call) (any, error) {
	var in struct{ StyleSheetID string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if n := a.inline[in.StyleSheetID]; n != nil {
		return map[string]any{"text": n.Get("style")}, nil
	}
	o, err := a.sheet(in.StyleSheetID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"text": o.Text}, nil
}

// inlineID names the attribute style of n as a sheet.
func (a *styles) inlineID(n *dom.Node) string {
	id := a.inlines[n]
	if id == "" {
		id = fmt.Sprintf("%d.%d", os.Getpid(), len(a.inlines))
		a.inlines[n], a.inline[id] = id, n
	}
	return id
}

// markerSheet is Blink's marker.css: what each marker begins with. The layout has it built in.
const markerSheet = `
::marker, ::before::marker, ::after::marker {
  unicode-bidi: isolate;
  font-variant-numeric: tabular-nums;
  text-transform: none;
  text-indent: 0 !important;
  text-align: start !important;
  text-align-last: auto !important;
}
`

// agent is the browser's own sheet.
func (a *styles) agent(p *content.Page) *openSheet {
	text := p.UserAgentSheet() + markerSheet
	o := a.ua[text]
	if o == nil {
		o = &openSheet{p: p, origin: "user-agent", src: css.NewSource(text, css.OriginUA, nil, nil), lines: lineStarts(text)}
		o.Text = text
		a.ua[text] = o
	}
	return o
}
