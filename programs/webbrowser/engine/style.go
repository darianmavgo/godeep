package engine

import (
	"image/color"
	"math"
	"sort"
	"strings"

	"golang.org/x/net/html"
)

// Len is a computed length: pixels, a percentage, or auto/none.
type Len struct {
	V    float64
	Pct  bool
	Auto bool // auto, or none for max-width/max-height
}

func px(v float64) Len { return Len{V: v} }

var autoLen = Len{Auto: true}

// resolve returns the length in pixels against base (for percentages).
// Auto resolves to def.
func (l Len) resolve(base, def float64) float64 {
	switch {
	case l.Auto:
		return def
	case l.Pct:
		return l.V * base / 100
	}
	return l.V
}

// Style is an element's computed style.
type Style struct {
	Display, Position, Float, Clear string
	Top, Right, Bottom, Left        Len
	ZIndex                          int
	ZAuto                           bool
	Width, Height                   Len
	MinW, MinH, MaxW, MaxH          Len
	Margin, Padding                 [4]Len // top, right, bottom, left
	BorderW                         [4]float64
	BorderS                         [4]string
	BorderC                         [4]color.NRGBA
	OutlineW, OutlineOffset         float64
	OutlineS                        string
	OutlineC                        color.NRGBA

	Color      color.NRGBA
	BgColor    color.NRGBA
	BgImage    string
	BgRepeat   string
	BgAttach   string
	BgPos      [2]Len
	FontFamily []string
	FontSize   float64
	FontStyle  string
	FontVar    string
	FontWeight int

	LHNormal bool
	LHIsNum  bool    // line-height is a number (inherited as the number)
	LHNum    float64 // the number when LHIsNum
	LHPx     float64 // computed length otherwise

	VAlign         string // keyword, or "" when VAlignLen is set
	VAlignLen      Len
	TextAlign      string
	TextIndent     Len
	TextDecoration []string
	TextTransform  string
	LetterSpacing  float64
	WordSpacing    float64
	WhiteSpace     string
	Visibility     string
	Overflow       string
	ClipAuto       bool
	Clip           [4]Len // Auto per side
	ListType       string
	ListPos        string
	ListImage      string
	Content        any // kw("normal"/"none") or []contentItem
	CounterReset   counterList
	CounterInc     counterList
	Quotes         quotePairs
	QuotesNone     bool
	Direction      string
	UnicodeBidi    string
	TableLayout    string
	BorderCollapse string
	BorderSpacing  [2]float64
	CaptionSide    string
	EmptyCells     string
	Opacity        float64
	BoxSizing      string
}

// styleEnv carries what computing values needs beyond the parent.
type styleEnv struct {
	vw, vh   float64
	rootSize float64
	exRatio  func(families []string, weight int, italic bool) float64 // x-height / em
}

func initialStyle() *Style {
	s := &Style{
		Display: "inline", Position: "static", Float: "none", Clear: "none",
		Top: autoLen, Right: autoLen, Bottom: autoLen, Left: autoLen, ZAuto: true,
		Width: autoLen, Height: autoLen, MaxW: autoLen, MaxH: autoLen,
		Color:      color.NRGBA{0, 0, 0, 255},
		BgRepeat:   "repeat", BgAttach: "scroll", BgPos: [2]Len{{Pct: true}, {Pct: true}},
		FontFamily: []string{"serif"}, FontSize: 16, FontStyle: "normal", FontVar: "normal", FontWeight: 400,
		LHNormal: true, VAlign: "baseline", TextAlign: "start", TextTransform: "none",
		WhiteSpace: "normal", Visibility: "visible", Overflow: "visible", ClipAuto: true,
		ListType: "disc", ListPos: "outside", Content: kw("normal"), Direction: "ltr", UnicodeBidi: "normal",
		TableLayout: "auto", BorderCollapse: "separate", CaptionSide: "top", EmptyCells: "show",
		Opacity: 1, BoxSizing: "content-box", OutlineS: "none",
	}
	for i := range s.BorderS {
		s.BorderS[i] = "none"
	}
	return s
}

// inheritFrom returns a new style with inherited properties copied from
// parent and the rest at their initial values.
func inheritFrom(p *Style) *Style {
	s := initialStyle()
	if p == nil {
		return s
	}
	s.Color = p.Color
	s.FontFamily, s.FontSize, s.FontStyle, s.FontVar, s.FontWeight = p.FontFamily, p.FontSize, p.FontStyle, p.FontVar, p.FontWeight
	s.LHNormal, s.LHIsNum, s.LHNum, s.LHPx = p.LHNormal, p.LHIsNum, p.LHNum, p.LHPx
	s.TextAlign, s.TextIndent, s.TextTransform = p.TextAlign, p.TextIndent, p.TextTransform
	s.LetterSpacing, s.WordSpacing, s.WhiteSpace, s.Visibility = p.LetterSpacing, p.WordSpacing, p.WhiteSpace, p.Visibility
	s.ListType, s.ListPos, s.ListImage = p.ListType, p.ListPos, p.ListImage
	s.Quotes, s.QuotesNone, s.Direction = p.Quotes, p.QuotesNone, p.Direction
	s.BorderCollapse, s.BorderSpacing, s.CaptionSide, s.EmptyCells = p.BorderCollapse, p.BorderSpacing, p.CaptionSide, p.EmptyCells
	return s
}

// LineHeight returns the computed line-height in pixels; normal uses the
// font's own value.
func (s *Style) LineHeight(normal float64) float64 {
	switch {
	case s.LHNormal:
		return normal
	case s.LHIsNum:
		return s.LHNum * s.FontSize
	}
	return s.LHPx
}

// --- cascade ---

type origin uint8

const (
	originUA origin = iota
	originAuthor
)

type cssRule struct {
	sel    *complexSel
	decls  []decl
	origin origin
	order  int
}

// ruleSet indexes style rules by their rightmost compound selector.
type ruleSet struct {
	byID, byClass, byTag map[string][]*cssRule
	other                []*cssRule
	n                    int
	xml                  bool
}

func newRuleSet(xml bool) *ruleSet {
	return &ruleSet{byID: map[string][]*cssRule{}, byClass: map[string][]*cssRule{}, byTag: map[string][]*cssRule{}, xml: xml}
}

func (rs *ruleSet) add(sel *complexSel, decls []decl, o origin) {
	r := &cssRule{sel: sel, decls: decls, origin: o, order: rs.n}
	rs.n++
	last := sel.parts[len(sel.parts)-1]
	for _, s := range last.simples {
		if s.kind == sID {
			rs.byID[s.name] = append(rs.byID[s.name], r)
			return
		}
	}
	for _, s := range last.simples {
		if s.kind == sClass {
			rs.byClass[s.name] = append(rs.byClass[s.name], r)
			return
		}
	}
	for _, s := range last.simples {
		if s.kind == sTag {
			name := s.name
			if !rs.xml {
				name = strings.ToLower(name)
			}
			rs.byTag[name] = append(rs.byTag[name], r)
			return
		}
	}
	rs.other = append(rs.other, r)
}

// candidates returns the rules that might match n.
func (rs *ruleSet) candidates(n *html.Node) []*cssRule {
	var out []*cssRule
	if id, ok := attr(n, "id"); ok {
		out = append(out, rs.byID[id]...)
	}
	if cl, ok := attr(n, "class"); ok {
		seen := map[string]bool{}
		for _, c := range strings.FieldsFunc(cl, isHTMLSpace) {
			if !seen[c] {
				seen[c] = true
				out = append(out, rs.byClass[c]...)
			}
		}
	}
	name := n.Data
	if !rs.xml {
		name = strings.ToLower(name)
	}
	out = append(out, rs.byTag[name]...)
	out = append(out, rs.other...)
	return out
}

type matchedDecl struct {
	d     decl
	prio  int // 0 UA normal, 1 presentational, 2 author normal, 3 author important, 4 UA important
	spec  int
	order int
}

// cascade returns the winning declaration for each property for element n
// and pseudo-element pe ("" for the element itself).
func (d *Document) cascade(n *html.Node, pe string) map[string]any {
	var md []matchedDecl
	for _, r := range d.rules.candidates(n) {
		if r.sel.pseudo != pe {
			continue
		}
		if !d.matcher.matches(r.sel, n) {
			continue
		}
		for _, dc := range r.decls {
			p := 0
			if r.origin == originAuthor {
				p = 2
			}
			if dc.important {
				if r.origin == originAuthor {
					p = 3
				} else {
					p = 4
				}
			}
			md = append(md, matchedDecl{dc, p, r.sel.spec, r.order})
		}
	}
	if pe == "" {
		for i, dc := range d.presentational(n) {
			md = append(md, matchedDecl{dc, 1, 0, i})
		}
		if st, ok := attr(n, "style"); ok {
			for _, x := range parseDeclarations(parseComponentValues(st)) {
				for _, dc := range expandDecl(x) {
					p := 2
					if dc.important {
						p = 3
					}
					md = append(md, matchedDecl{dc, p, 1 << 30, 1 << 30})
				}
			}
		}
	}
	if len(md) == 0 {
		return nil
	}
	sort.SliceStable(md, func(i, j int) bool {
		a, b := md[i], md[j]
		if a.prio != b.prio {
			return a.prio < b.prio
		}
		if a.spec != b.spec {
			return a.spec < b.spec
		}
		return a.order < b.order
	})
	out := make(map[string]any, len(md))
	for _, m := range md {
		out[m.d.prop] = m.d.val
	}
	return out
}

// computeStyle computes the style for declared values over parent.
func computeStyle(declared map[string]any, parent *Style, env *styleEnv, isRoot bool) *Style {
	s := inheritFrom(parent)
	if parent == nil {
		parent = initialStyle()
	}
	// Order matters: font-size before anything using em, color before
	// currentcolor.
	first := []string{"font-family", "font-style", "font-weight", "font-variant", "font-size", "color"}
	for _, name := range first {
		if v, ok := declared[name]; ok {
			applyProp(s, parent, name, v, env, isRoot)
		}
	}
	// Border colors default to currentcolor.
	for i := range s.BorderC {
		s.BorderC[i] = s.Color
	}
	s.OutlineC = s.Color
	// Keep deterministic order for the rest.
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		switch name {
		case "font-family", "font-style", "font-weight", "font-variant", "font-size", "color":
			continue
		}
		applyProp(s, parent, name, declared[name], env, isRoot)
	}
	fixup(s, isRoot)
	return s
}

var borderWidthKw = map[kw]float64{"thin": 1, "medium": 3, "thick": 5}

func fixup(s *Style, isRoot bool) {
	for i := 0; i < 4; i++ {
		if s.BorderS[i] == "none" || s.BorderS[i] == "hidden" {
			s.BorderW[i] = 0
		}
	}
	if s.OutlineS == "none" {
		s.OutlineW = 0
	}
	if s.Position == "absolute" || s.Position == "fixed" {
		s.Float = "none"
	}
	if s.Display != "none" && (s.Float != "none" || s.Position == "absolute" || s.Position == "fixed" || isRoot) {
		s.Display = blockify(s.Display)
	}
	switch s.TextAlign {
	case "-webkit-center", "-moz-center":
		s.TextAlign = "center"
	}
}

func blockify(d string) string {
	switch d {
	case "inline", "inline-block", "run-in", "table-row-group", "table-column", "table-column-group",
		"table-header-group", "table-footer-group", "table-row", "table-cell", "table-caption", "contents":
		return "block"
	case "inline-table":
		return "table"
	case "inline-flex":
		return "flex"
	case "inline-grid":
		return "grid"
	}
	return d
}

// toPx converts a dim to pixels for an element with font size fs.
func toPx(d dim, fs float64, s *Style, env *styleEnv) float64 {
	switch d.Unit {
	case "px", "":
		return d.V
	case "in":
		return d.V * 96
	case "cm":
		return d.V * 96 / 2.54
	case "mm":
		return d.V * 96 / 25.4
	case "q":
		return d.V * 96 / 101.6
	case "pt":
		return d.V * 96 / 72
	case "pc":
		return d.V * 16
	case "em":
		return d.V * fs
	case "rem":
		return d.V * env.rootSize
	case "ex":
		r := 0.5
		if env.exRatio != nil && s != nil {
			r = env.exRatio(s.FontFamily, s.FontWeight, s.FontStyle != "normal")
		}
		return d.V * fs * r
	case "ch":
		return d.V * fs * 0.5
	case "vw":
		return d.V * env.vw / 100
	case "vh":
		return d.V * env.vh / 100
	case "vmin":
		return d.V * math.Min(env.vw, env.vh) / 100
	case "vmax":
		return d.V * math.Max(env.vw, env.vh) / 100
	}
	return d.V
}

// toLen converts a declared length-ish value.
func toLen(v any, s *Style, env *styleEnv) Len {
	switch x := v.(type) {
	case kw:
		if x == "auto" || x == "none" {
			return autoLen
		}
	case dim:
		if x.Unit == "%" {
			return Len{V: x.V, Pct: true}
		}
		return Len{V: toPx(x, s.FontSize, s, env)}
	}
	return Len{}
}

func toColor(v any, s *Style) color.NRGBA {
	switch x := v.(type) {
	case colorV:
		return color.NRGBA(x)
	case kw:
		if x == "currentcolor" {
			return s.Color
		}
	}
	return color.NRGBA{}
}

var sideIndex = map[string]int{"top": 0, "right": 1, "bottom": 2, "left": 3}

func applyProp(s, p *Style, name string, v any, env *styleEnv, isRoot bool) {
	if k, ok := v.(kw); ok {
		switch k {
		case "inherit":
			inheritProp(s, p, name)
			return
		case "unset":
			if props[name].inherited {
				inheritProp(s, p, name)
				return
			}
			v = props[name].initial
		case "initial":
			v = props[name].initial
		}
	}
	if v == nil {
		return
	}
	kwv, _ := v.(kw)
	ks := string(kwv)
	switch name {
	case "display":
		s.Display = ks
	case "position":
		s.Position = ks
	case "float":
		s.Float = ks
	case "clear":
		s.Clear = ks
	case "top":
		s.Top = toLen(v, s, env)
	case "right":
		s.Right = toLen(v, s, env)
	case "bottom":
		s.Bottom = toLen(v, s, env)
	case "left":
		s.Left = toLen(v, s, env)
	case "z-index":
		if d, ok := v.(dim); ok {
			s.ZIndex, s.ZAuto = int(d.V), false
		} else {
			s.ZIndex, s.ZAuto = 0, true
		}
	case "width":
		s.Width = toLen(v, s, env)
	case "height":
		s.Height = toLen(v, s, env)
	case "min-width":
		s.MinW = toLen(v, s, env)
	case "min-height":
		s.MinH = toLen(v, s, env)
	case "max-width":
		s.MaxW = toLen(v, s, env)
	case "max-height":
		s.MaxH = toLen(v, s, env)
	case "margin-top", "margin-right", "margin-bottom", "margin-left":
		s.Margin[sideIndex[name[7:]]] = toLen(v, s, env)
	case "padding-top", "padding-right", "padding-bottom", "padding-left":
		s.Padding[sideIndex[name[8:]]] = toLen(v, s, env)
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width":
		i := sideIndex[strings.TrimSuffix(name[7:], "-width")]
		if w, ok := borderWidthKw[kwv]; ok {
			s.BorderW[i] = w
		} else {
			s.BorderW[i] = snapBorder(toLen(v, s, env).V)
		}
	case "border-top-style", "border-right-style", "border-bottom-style", "border-left-style":
		s.BorderS[sideIndex[strings.TrimSuffix(name[7:], "-style")]] = ks
	case "border-top-color", "border-right-color", "border-bottom-color", "border-left-color":
		s.BorderC[sideIndex[strings.TrimSuffix(name[7:], "-color")]] = toColor(v, s)
	case "outline-width":
		if w, ok := borderWidthKw[kwv]; ok {
			s.OutlineW = w
		} else {
			s.OutlineW = snapBorder(toLen(v, s, env).V)
		}
	case "outline-style":
		s.OutlineS = ks
	case "outline-color":
		s.OutlineC = toColor(v, s)
	case "outline-offset":
		s.OutlineOffset = toLen(v, s, env).V
	case "color":
		if kwv == "currentcolor" {
			s.Color = p.Color
		} else {
			s.Color = toColor(v, s)
		}
	case "background-color":
		s.BgColor = toColor(v, s)
	case "background-image":
		if u, ok := v.(urlV); ok {
			s.BgImage = string(u)
		} else {
			s.BgImage = ""
		}
	case "background-repeat":
		s.BgRepeat = ks
	case "background-attachment":
		s.BgAttach = ks
	case "background-position":
		pp := v.(posPair)
		s.BgPos = [2]Len{toLen(pp[0], s, env), toLen(pp[1], s, env)}
	case "font-family":
		s.FontFamily = v.(fontFamilies)
	case "font-size":
		ps := p.FontSize
		switch {
		case kwv == "larger":
			s.FontSize = ps * 1.2
		case kwv == "smaller":
			s.FontSize = ps / 1.2
		case ks != "":
			s.FontSize = fontSizeKw[ks]
		default:
			d := v.(dim)
			switch d.Unit {
			case "%":
				s.FontSize = ps * d.V / 100
			case "em":
				s.FontSize = ps * d.V
			case "ex":
				r := 0.5
				if env.exRatio != nil {
					r = env.exRatio(p.FontFamily, p.FontWeight, p.FontStyle != "normal")
				}
				s.FontSize = ps * d.V * r
			case "rem":
				if isRoot {
					s.FontSize = 16 * d.V
				} else {
					s.FontSize = env.rootSize * d.V
				}
			default:
				s.FontSize = toPx(d, ps, p, env)
			}
		}
	case "font-style":
		s.FontStyle = ks
	case "font-variant":
		s.FontVar = ks
	case "font-weight":
		switch kwv {
		case "normal":
			s.FontWeight = 400
		case "bold":
			s.FontWeight = 700
		case "bolder":
			w := p.FontWeight
			switch {
			case w < 350:
				s.FontWeight = 400
			case w < 550:
				s.FontWeight = 700
			default:
				s.FontWeight = max(w, 900)
			}
		case "lighter":
			w := p.FontWeight
			switch {
			case w < 550:
				s.FontWeight = min(w, 100)
			case w < 750:
				s.FontWeight = 400
			default:
				s.FontWeight = 700
			}
		default:
			s.FontWeight = int(v.(dim).V)
		}
	case "line-height":
		s.LHNormal, s.LHIsNum, s.LHNum, s.LHPx = false, false, 0, 0
		switch x := v.(type) {
		case kw:
			s.LHNormal = true
		case dim:
			switch x.Unit {
			case "":
				s.LHIsNum, s.LHNum = true, x.V
			case "%":
				s.LHPx = s.FontSize * x.V / 100
			default:
				s.LHPx = toPx(x, s.FontSize, s, env)
			}
		}
	case "vertical-align":
		if ks != "" {
			s.VAlign = ks
		} else {
			s.VAlign = ""
			s.VAlignLen = toLen(v, s, env)
		}
	case "text-align":
		s.TextAlign = ks
	case "text-indent":
		s.TextIndent = toLen(v, s, env)
	case "text-decoration":
		if d, ok := v.(decorations); ok {
			s.TextDecoration = d
		} else {
			s.TextDecoration = nil
		}
	case "text-transform":
		s.TextTransform = ks
	case "letter-spacing":
		if ks == "normal" {
			s.LetterSpacing = 0
		} else {
			s.LetterSpacing = toLen(v, s, env).V
		}
	case "word-spacing":
		if ks == "normal" {
			s.WordSpacing = 0
		} else {
			s.WordSpacing = toLen(v, s, env).V
		}
	case "white-space":
		s.WhiteSpace = ks
	case "visibility":
		s.Visibility = ks
	case "overflow":
		s.Overflow = ks
	case "clip":
		if r, ok := v.(clipRect); ok {
			s.ClipAuto = false
			for i := range r {
				s.Clip[i] = toLen(r[i], s, env)
			}
		} else {
			s.ClipAuto = true
		}
	case "list-style-type":
		s.ListType = ks
	case "list-style-position":
		s.ListPos = ks
	case "list-style-image":
		if u, ok := v.(urlV); ok {
			s.ListImage = string(u)
		} else {
			s.ListImage = ""
		}
	case "content":
		s.Content = v
	case "counter-reset":
		s.CounterReset, _ = v.(counterList)
	case "counter-increment":
		s.CounterInc, _ = v.(counterList)
	case "quotes":
		s.Quotes, s.QuotesNone = nil, false
		if q, ok := v.(quotePairs); ok {
			s.Quotes = q
		} else if kwv == "none" {
			s.QuotesNone = true
		}
	case "direction":
		s.Direction = ks
	case "unicode-bidi":
		s.UnicodeBidi = ks
	case "table-layout":
		s.TableLayout = ks
	case "border-collapse":
		s.BorderCollapse = ks
	case "border-spacing":
		pp := v.(pair)
		s.BorderSpacing = [2]float64{toPx(pp[0], s.FontSize, s, env), toPx(pp[1], s.FontSize, s, env)}
	case "caption-side":
		s.CaptionSide = ks
	case "empty-cells":
		s.EmptyCells = ks
	case "opacity":
		s.Opacity = v.(dim).V
	case "box-sizing":
		s.BoxSizing = ks
	}
}

// snapBorder rounds border widths like browsers: widths in (0,1) become 1,
// others floor to whole pixels.
func snapBorder(w float64) float64 {
	if w <= 0 {
		return 0
	}
	if w < 1 {
		return 1
	}
	return math.Floor(w + 1e-6)
}

func inheritProp(s, p *Style, name string) {
	switch name {
	case "display":
		s.Display = p.Display
	case "position":
		s.Position = p.Position
	case "float":
		s.Float = p.Float
	case "clear":
		s.Clear = p.Clear
	case "top":
		s.Top = p.Top
	case "right":
		s.Right = p.Right
	case "bottom":
		s.Bottom = p.Bottom
	case "left":
		s.Left = p.Left
	case "z-index":
		s.ZIndex, s.ZAuto = p.ZIndex, p.ZAuto
	case "width":
		s.Width = p.Width
	case "height":
		s.Height = p.Height
	case "min-width":
		s.MinW = p.MinW
	case "min-height":
		s.MinH = p.MinH
	case "max-width":
		s.MaxW = p.MaxW
	case "max-height":
		s.MaxH = p.MaxH
	case "margin-top", "margin-right", "margin-bottom", "margin-left":
		i := sideIndex[name[7:]]
		s.Margin[i] = p.Margin[i]
	case "padding-top", "padding-right", "padding-bottom", "padding-left":
		i := sideIndex[name[8:]]
		s.Padding[i] = p.Padding[i]
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width":
		i := sideIndex[strings.TrimSuffix(name[7:], "-width")]
		s.BorderW[i] = p.BorderW[i]
		if p.BorderS[i] == "none" || p.BorderS[i] == "hidden" {
			// The parent's computed width is 0 only because of its style; the
			// specified width is lost, so use medium.
			s.BorderW[i] = 0
		}
	case "border-top-style", "border-right-style", "border-bottom-style", "border-left-style":
		i := sideIndex[strings.TrimSuffix(name[7:], "-style")]
		s.BorderS[i] = p.BorderS[i]
	case "border-top-color", "border-right-color", "border-bottom-color", "border-left-color":
		i := sideIndex[strings.TrimSuffix(name[7:], "-color")]
		s.BorderC[i] = p.BorderC[i]
	case "outline-width":
		s.OutlineW = p.OutlineW
	case "outline-style":
		s.OutlineS = p.OutlineS
	case "outline-color":
		s.OutlineC = p.OutlineC
	case "outline-offset":
		s.OutlineOffset = p.OutlineOffset
	case "color":
		s.Color = p.Color
	case "background-color":
		s.BgColor = p.BgColor
	case "background-image":
		s.BgImage = p.BgImage
	case "background-repeat":
		s.BgRepeat = p.BgRepeat
	case "background-attachment":
		s.BgAttach = p.BgAttach
	case "background-position":
		s.BgPos = p.BgPos
	case "font-family":
		s.FontFamily = p.FontFamily
	case "font-size":
		s.FontSize = p.FontSize
	case "font-style":
		s.FontStyle = p.FontStyle
	case "font-variant":
		s.FontVar = p.FontVar
	case "font-weight":
		s.FontWeight = p.FontWeight
	case "line-height":
		s.LHNormal, s.LHIsNum, s.LHNum, s.LHPx = p.LHNormal, p.LHIsNum, p.LHNum, p.LHPx
	case "vertical-align":
		s.VAlign, s.VAlignLen = p.VAlign, p.VAlignLen
	case "text-align":
		s.TextAlign = p.TextAlign
	case "text-indent":
		s.TextIndent = p.TextIndent
	case "text-decoration":
		s.TextDecoration = p.TextDecoration
	case "text-transform":
		s.TextTransform = p.TextTransform
	case "letter-spacing":
		s.LetterSpacing = p.LetterSpacing
	case "word-spacing":
		s.WordSpacing = p.WordSpacing
	case "white-space":
		s.WhiteSpace = p.WhiteSpace
	case "visibility":
		s.Visibility = p.Visibility
	case "overflow":
		s.Overflow = p.Overflow
	case "clip":
		s.Clip, s.ClipAuto = p.Clip, p.ClipAuto
	case "list-style-type":
		s.ListType = p.ListType
	case "list-style-position":
		s.ListPos = p.ListPos
	case "list-style-image":
		s.ListImage = p.ListImage
	case "content":
		s.Content = p.Content
	case "counter-reset":
		s.CounterReset = p.CounterReset
	case "counter-increment":
		s.CounterInc = p.CounterInc
	case "quotes":
		s.Quotes, s.QuotesNone = p.Quotes, p.QuotesNone
	case "direction":
		s.Direction = p.Direction
	case "unicode-bidi":
		s.UnicodeBidi = p.UnicodeBidi
	case "table-layout":
		s.TableLayout = p.TableLayout
	case "border-collapse":
		s.BorderCollapse = p.BorderCollapse
	case "border-spacing":
		s.BorderSpacing = p.BorderSpacing
	case "caption-side":
		s.CaptionSide = p.CaptionSide
	case "empty-cells":
		s.EmptyCells = p.EmptyCells
	case "opacity":
		s.Opacity = p.Opacity
	case "box-sizing":
		s.BoxSizing = p.BoxSizing
	}
}
