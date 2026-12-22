package css

import (
	"image"
	"image/color"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Style is the computed style used by layout. Lengths that depend on the
// containing block stay unresolved; font-size is in pixels.
// RadialGradient represents a CSS radial-gradient() background image.
type RadialGradient struct {
	CX, CY     float64 // center as fraction of box width/height (e.g. 0.5, -0.2)
	RX, RY     float64 // radii as fraction of box width/height (e.g. 1.2, 1.4)
	StartColor color.NRGBA
	EndColor   color.NRGBA
	EndStop    float64 // fraction [0..1] where EndColor is reached (default 1.0)
}

// GradientStop is one color stop in a CSS gradient.
type GradientStop struct {
	Color  color.NRGBA
	Pos    float64 // normalized [0..1]
	HasPos bool
}

// LinearGradient represents a CSS linear-gradient() background image.
// AngleDeg uses CSS bearing degrees (0deg = to top, 90deg = to right, 180deg = to bottom).
type LinearGradient struct {
	AngleDeg float64
	Stops    []GradientStop
}

// BoxShadow represents one parsed CSS box-shadow layer.
type BoxShadow struct {
	OffsetX float64
	OffsetY float64
	Blur    float64
	Spread  float64
	Color   color.NRGBA
	HasCol  bool // false means use element's currentcolor
	Inset   bool
}

type Style struct {
	Display         string
	Color           color.NRGBA
	ColorScheme     string // CSS color-scheme (e.g. "normal", "light", "dark", "light dark")
	UsedDarkScheme  bool   // resolved used color-scheme: true when dark
	Background      color.NRGBA
	HasBG           bool
	RadialGrad      *RadialGradient
	LinearGrad      *LinearGradient
	BackgroundImage string
	MaskImage       string
	BGImg           image.Image // decoded CSS background-image (also used for ::before/::after)
	MaskImg         image.Image // decoded CSS mask-image (alpha mask applied to background)
	BoxShadows      []BoxShadow
	Opacity         float64

	FontSize      float64
	FontWeight    int
	FontStyle     string // normal or italic
	FontFamily    string
	TextAlign     string // left, right, center
	VerticalAlign string // baseline, top, middle, bottom, sub, super, text-top, text-bottom
	WhiteSpace    string // normal, pre, nowrap
	LineHeight    Length

	BoxSizing string // content-box or border-box
	Position  string // static, relative, absolute, fixed
	Float     string // none, left, right
	Clear     string // none, left, right, both
	ZIndex    int
	HasZIndex bool
	Top       Length
	Right     Length
	Bottom    Length
	Left      Length

	Width, Height        Length
	MinWidth, MaxWidth   Length
	MinHeight, MaxHeight Length
	AspectRatio          float64   // width / height when > 0
	ObjectFit            string    // fill, cover, contain
	Overflow             string    // visible, hidden
	Margin               [4]Length // top right bottom left
	Padding              [4]Length
	BorderWidth          [4]float64 // pixels
	BorderColor          color.NRGBA
	BorderColors         [4]color.NRGBA // top right bottom left
	BorderRadius         Length

	FlexDirection     string // row, column, row-reverse, column-reverse
	FlexWrap          string // nowrap, wrap, wrap-reverse
	JustifyContent    string // flex-start, center, flex-end, space-between, space-around
	JustifyItems      string // stretch, flex-start, center, flex-end
	JustifySelf       string // auto, stretch, flex-start, center, flex-end
	AlignItems        string // stretch, flex-start, center, flex-end
	AlignSelf         string // auto, stretch, flex-start, center, flex-end
	FlexGrow          float64
	FlexShrink        float64
	FlexBasis         Length
	Order             int
	Visibility        string // visible, hidden, collapse
	PointerEvents     string // auto, none
	Transform         string // raw transform value (translate/translateX/translateY/scale)
	Gap               float64
	RowGap            float64
	ColGap            float64
	GridTemplateCols  string
	GridTemplateRows  string
	GridTemplateAreas string
	GridArea          string
	GridColumn        string
	GridColumnStart   string
	GridColumnEnd     string
	GridRow           string
	GridRowStart      string
	GridRowEnd        string

	Vars map[string]string

	Content    string
	HasContent bool
	Before     *Style
	After      *Style
}

// LayoutEqual reports whether a and b have identical layout-affecting properties
// (ignoring paint-only properties like Color, Background, BorderColors, Opacity).
func (a *Style) LayoutEqual(b *Style) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Display == b.Display &&
		a.BoxSizing == b.BoxSizing &&
		a.Position == b.Position &&
		a.Float == b.Float && a.Clear == b.Clear &&
		a.Top == b.Top && a.Right == b.Right && a.Bottom == b.Bottom && a.Left == b.Left &&
		a.Width == b.Width && a.Height == b.Height &&
		a.MinWidth == b.MinWidth && a.MaxWidth == b.MaxWidth &&
		a.MinHeight == b.MinHeight && a.MaxHeight == b.MaxHeight &&
		a.Margin == b.Margin && a.Padding == b.Padding && a.BorderWidth == b.BorderWidth &&
		a.FontSize == b.FontSize && a.FontWeight == b.FontWeight &&
		a.FontStyle == b.FontStyle && a.FontFamily == b.FontFamily &&
		a.TextAlign == b.TextAlign && a.VerticalAlign == b.VerticalAlign && a.WhiteSpace == b.WhiteSpace && a.LineHeight == b.LineHeight &&
		a.FlexDirection == b.FlexDirection && a.FlexWrap == b.FlexWrap &&
		a.JustifyContent == b.JustifyContent && a.JustifyItems == b.JustifyItems && a.JustifySelf == b.JustifySelf &&
		a.AlignItems == b.AlignItems && a.AlignSelf == b.AlignSelf &&
		a.FlexGrow == b.FlexGrow && a.FlexShrink == b.FlexShrink && a.FlexBasis == b.FlexBasis &&
		a.Order == b.Order && a.Gap == b.Gap && a.RowGap == b.RowGap && a.ColGap == b.ColGap &&
		a.GridTemplateCols == b.GridTemplateCols && a.GridTemplateRows == b.GridTemplateRows &&
		a.GridTemplateAreas == b.GridTemplateAreas &&
		a.GridArea == b.GridArea && a.GridColumn == b.GridColumn &&
		a.GridColumnStart == b.GridColumnStart && a.GridColumnEnd == b.GridColumnEnd &&
		a.GridRow == b.GridRow && a.GridRowStart == b.GridRowStart && a.GridRowEnd == b.GridRowEnd &&
		a.AspectRatio == b.AspectRatio &&
		a.Transform == b.Transform && a.Visibility == b.Visibility &&
		a.Content == b.Content && a.HasContent == b.HasContent &&
		a.Before.LayoutEqual(b.Before) && a.After.LayoutEqual(b.After)
}

// Initial is the root style before the user-agent sheet (medium font, black).
func Initial() *Style {
	black := color.NRGBA{A: 255}
	return &Style{
		Display:        "block",
		Color:          black,
		Opacity:        1,
		FontSize:       16,
		FontWeight:     400,
		FontStyle:      "normal",
		FontFamily:     "sans-serif",
		TextAlign:      "left",
		VerticalAlign:  "baseline",
		WhiteSpace:     "normal",
		LineHeight:     Length{Unit: UnitAuto},
		BoxSizing:      "content-box",
		Position:       "static",
		Float:          "none",
		Clear:          "none",
		ObjectFit:      "fill",
		Overflow:       "visible",
		BorderColor:    black,
		BorderColors:   [4]color.NRGBA{black, black, black, black},
		FlexDirection:  "row",
		FlexWrap:       "nowrap",
		FlexShrink:     1,
		FlexBasis:      Length{Unit: UnitAuto},
		Visibility:     "visible",
		PointerEvents:  "auto",
		JustifyContent: "flex-start",
		JustifyItems:   "stretch",
		JustifySelf:    "auto",
		AlignItems:     "stretch",
		AlignSelf:      "auto",
	}
}

type ruleIndex struct {
	byID      map[string][]Rule
	byClass   map[string][]Rule
	byTag     map[string][]Rule
	universal []Rule
	count     int
}

func (idx *ruleIndex) add(r Rule) {
	idx.count++
	if len(r.Sel.Parts) == 0 {
		idx.universal = append(idx.universal, r)
		return
	}
	key := r.Sel.Parts[len(r.Sel.Parts)-1]
	switch {
	case key.ID != "":
		if idx.byID == nil {
			idx.byID = map[string][]Rule{}
		}
		idx.byID[key.ID] = append(idx.byID[key.ID], r)
	case len(key.Classes) > 0:
		if idx.byClass == nil {
			idx.byClass = map[string][]Rule{}
		}
		idx.byClass[key.Classes[0]] = append(idx.byClass[key.Classes[0]], r)
	case key.Tag != "" && key.Tag != "*":
		if idx.byTag == nil {
			idx.byTag = map[string][]Rule{}
		}
		idx.byTag[key.Tag] = append(idx.byTag[key.Tag], r)
	default:
		idx.universal = append(idx.universal, r)
	}
}

func (idx *ruleIndex) gather(n *dom.Node, dst []Rule) []Rule {
	dst = append(dst[:0], idx.universal...)
	if tagRules := idx.byTag[n.Tag]; len(tagRules) > 0 {
		dst = append(dst, tagRules...)
	}
	if id := n.Get("id"); id != "" {
		if idRules := idx.byID[id]; len(idRules) > 0 {
			dst = append(dst, idRules...)
		}
	}
	if clsAttr := n.Get("class"); clsAttr != "" && len(idx.byClass) > 0 {
		var seen map[string]bool
		firstClass := ""
		i := 0
		for i < len(clsAttr) {
			for i < len(clsAttr) && isSpace(clsAttr[i]) {
				i++
			}
			start := i
			for i < len(clsAttr) && !isSpace(clsAttr[i]) {
				i++
			}
			if i == start {
				break
			}
			c := clsAttr[start:i]
			cr := idx.byClass[c]
			if len(cr) == 0 {
				continue
			}
			if firstClass == "" {
				firstClass = c
			} else if firstClass == c {
				continue
			} else {
				if seen == nil {
					seen = map[string]bool{firstClass: true, c: true}
				} else if seen[c] {
					continue
				} else {
					seen[c] = true
				}
			}
			dst = append(dst, cr...)
		}
	}
	return dst
}

// RuleSet indexes CSS rules by the rightmost compound selector's ID, class,
// or tag name (mirroring Blink's RuleSet) so style computation avoids scanning
// unrelated rules on every element.
type RuleSet struct {
	byID          map[string][]Rule
	byClass       map[string][]Rule
	byTag         map[string][]Rule
	universal     []Rule
	before        ruleIndex
	after         ruleIndex
	hasPositional bool
	darkMode      bool
	darkModeSet   bool
}

// SetDarkMode overrides prefers-color-scheme evaluation for this RuleSet.
func (rs *RuleSet) SetDarkMode(dark bool) {
	if rs == nil {
		return
	}
	rs.darkMode = dark
	rs.darkModeSet = true
}

// DarkMode reports whether prefers-color-scheme: dark is active for this RuleSet.
func (rs *RuleSet) DarkMode() bool {
	if rs != nil && rs.darkModeSet {
		return rs.darkMode
	}
	return DarkMode()
}

// NewRuleSet builds an indexed RuleSet from rules.
func NewRuleSet(rules []Rule) *RuleSet {
	rs := &RuleSet{
		byID:    map[string][]Rule{},
		byClass: map[string][]Rule{},
		byTag:   map[string][]Rule{},
	}
	for _, r := range rules {
		if selectorIsPositional(r.Sel) {
			rs.hasPositional = true
		}
		if r.Sel.PseudoElem == "before" {
			rs.before.add(r)
			continue
		}
		if r.Sel.PseudoElem == "after" {
			rs.after.add(r)
			continue
		}
		if len(r.Sel.Parts) == 0 {
			rs.universal = append(rs.universal, r)
			continue
		}
		key := r.Sel.Parts[len(r.Sel.Parts)-1]
		switch {
		case key.ID != "":
			rs.byID[key.ID] = append(rs.byID[key.ID], r)
		case len(key.Classes) > 0:
			rs.byClass[key.Classes[0]] = append(rs.byClass[key.Classes[0]], r)
		case key.Tag != "" && key.Tag != "*":
			rs.byTag[key.Tag] = append(rs.byTag[key.Tag], r)
		default:
			rs.universal = append(rs.universal, r)
		}
	}
	return rs
}

func selectorIsPositional(sel Selector) bool {
	for _, comb := range sel.Combs {
		if comb == '+' || comb == '~' {
			return true
		}
	}
	for _, part := range sel.Parts {
		for _, p := range part.Pseudos {
			switch p.Name {
			case "first-child", "last-child", "only-child",
				"first-of-type", "last-of-type", "only-of-type",
				"nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type",
				"empty", "has":
				return true
			case "not", "is", "where":
				for _, a := range p.Args {
					if selectorIsPositional(a) {
						return true
					}
				}
			}
		}
	}
	return false
}

type shareKey struct {
	parentCanon uint32
	tag         string
	class       string
}

type shareEntry struct {
	st    *Style
	canon uint32
}

// onlyClassOrEmpty reports whether n has no attributes other than "class"
// (so no #id, inline style, or [attr] selector can distinguish it from a
// sibling with the same tag and class).
func onlyClassOrEmpty(n *dom.Node) bool {
	switch len(n.Attr) {
	case 0:
		return true
	case 1:
		_, ok := n.Attr["class"]
		return ok
	default:
		return false
	}
}

// HasPositional reports whether the RuleSet contains sibling or structural
// positional selectors (:first-child, :nth-child, +, ~) that prevent
// subtree-local incremental style recalculation.
func (rs *RuleSet) HasPositional() bool { return rs != nil && rs.hasPositional }

// ApplySubtree recomputes styles for root and its descendants in place inside
// out using sibling style sharing, returning true if any layout-affecting property changed.
func (rs *RuleSet) ApplySubtree(root *dom.Node, parent *Style, out map[*dom.Node]*Style) (layoutChanged bool) {
	if root == nil || out == nil {
		return false
	}
	return rs.ApplyDirtyNodes([]*dom.Node{root}, out)
}

// ApplyDirtyNodes recomputes styles for a batch of dirty subtrees in place inside
// out with cross-subtree style sharing, returning true if any layout-affecting
// property changed.
func (rs *RuleSet) ApplyDirtyNodes(nodes []*dom.Node, out map[*dom.Node]*Style) (layoutChanged bool) {
	if len(nodes) == 0 || out == nil {
		return false
	}
	var cand []Rule
	share := make(map[shareKey]shareEntry, 16)
	parentCanonMap := make(map[*Style]uint32, 8)
	var nextCanon uint32 = 1
	vw, vh := Viewport()
	dark := rs.DarkMode()

	var walk func(*dom.Node, *Style, uint32)
	walk = func(n *dom.Node, par *Style, parCanon uint32) {
		if par == nil {
			par = Initial()
		}
		next := par
		curCanon := parCanon
		if n.Type == dom.TypeElement {
			shareable := onlyClassOrEmpty(n)
			var sk shareKey
			if shareable {
				sk = shareKey{parentCanon: parCanon, tag: n.Tag, class: n.Attr["class"]}
				if ent, ok := share[sk]; ok {
					oldSt := out[n]
					out[n] = ent.st
					if !ent.st.LayoutEqual(oldSt) {
						layoutChanged = true
					}
					next = ent.st
					curCanon = ent.canon
					for _, c := range n.Children {
						walk(c, next, curCanon)
					}
					return
				}
			}
			cand = cand[:0]
			cand = append(cand, rs.universal...)
			if tagRules := rs.byTag[n.Tag]; len(tagRules) > 0 {
				cand = append(cand, tagRules...)
			}
			if id := n.Get("id"); id != "" {
				if idRules := rs.byID[id]; len(idRules) > 0 {
					cand = append(cand, idRules...)
				}
			}
			if clsAttr := n.Get("class"); clsAttr != "" && len(rs.byClass) > 0 {
				var seen map[string]bool
				firstClass := ""
				i := 0
				for i < len(clsAttr) {
					for i < len(clsAttr) && isSpace(clsAttr[i]) {
						i++
					}
					start := i
					for i < len(clsAttr) && !isSpace(clsAttr[i]) {
						i++
					}
					if i == start {
						break
					}
					c := clsAttr[start:i]
					cr := rs.byClass[c]
					if len(cr) == 0 {
						continue
					}
					if firstClass == "" {
						firstClass = c
					} else if firstClass == c {
						continue
					} else {
						if seen == nil {
							seen = map[string]bool{firstClass: true, c: true}
						} else if seen[c] {
							continue
						} else {
							seen[c] = true
						}
					}
					cand = append(cand, cr...)
				}
			}
			oldSt := out[n]
			st := computeWithMedia(n, par, cand, vw, vh, dark)
			rs.attachPseudos(n, st, vw, vh, dark)
			out[n] = st
			if !st.LayoutEqual(oldSt) {
				layoutChanged = true
			}
			next = st
			nextCanon++
			curCanon = nextCanon
			if shareable {
				share[sk] = shareEntry{st: st, canon: curCanon}
			}
		}
		for _, c := range n.Children {
			walk(c, next, curCanon)
		}
		if n.ShadowRoot != nil {
			order := 0
			shadowRules := Parse(UserAgent, OriginUA, &order)
			n.ShadowRoot.Walk(func(sn *dom.Node) {
				if sn.Type == dom.TypeElement && sn.Tag == "style" {
					shadowRules = append(shadowRules, Parse(sn.TextContent(), OriginAuthor, &order)...)
				}
			})
			srs := NewRuleSet(shadowRules)
			if rs.darkModeSet {
				srs.SetDarkMode(dark)
			}
			for k, v := range srs.applyWithParent(n.ShadowRoot, next) {
				out[k] = v
			}
		}
	}

	for _, dn := range nodes {
		if dn == nil {
			continue
		}
		var par *Style
		if dn.Parent != nil {
			par = out[dn.Parent]
		}
		if par == nil {
			par = Initial()
		}
		pc, ok := parentCanonMap[par]
		if !ok {
			nextCanon++
			pc = nextCanon
			parentCanonMap[par] = pc
		}
		walk(dn, par, pc)
	}
	return layoutChanged
}

// Apply computes a style for every element in doc using the indexed RuleSet
// and ancestor-exact style sharing when no positional selectors are active.
func (rs *RuleSet) Apply(doc *dom.Node) map[*dom.Node]*Style {
	return rs.applyWithParent(doc, nil)
}

func (rs *RuleSet) applyWithParent(doc *dom.Node, rootParent *Style) map[*dom.Node]*Style {
	out := map[*dom.Node]*Style{}
	var cand []Rule
	var share map[shareKey]shareEntry
	if !rs.hasPositional {
		share = map[shareKey]shareEntry{}
	}
	var nextCanon uint32 = 1
	vw, vh := Viewport()
	dark := rs.DarkMode()

	var walk func(*dom.Node, *Style, uint32)
	walk = func(n *dom.Node, parent *Style, parentCanon uint32) {
		if parent == nil {
			parent = Initial()
		}
		next := parent
		curCanon := parentCanon
		if n.Type == dom.TypeElement {
			shareable := share != nil && n.ShadowRoot == nil && onlyClassOrEmpty(n) && n.Tag != "td" && n.Tag != "th"
			var sk shareKey
			if shareable {
				sk = shareKey{parentCanon: parentCanon, tag: n.Tag, class: n.Attr["class"]}
				if ent, ok := share[sk]; ok {
					out[n] = ent.st
					next = ent.st
					curCanon = ent.canon
					for _, c := range n.Children {
						walk(c, next, curCanon)
					}
					return
				}
			}
			cand = cand[:0]
			cand = append(cand, rs.universal...)
			if tagRules := rs.byTag[n.Tag]; len(tagRules) > 0 {
				cand = append(cand, tagRules...)
			}
			if id := n.Get("id"); id != "" {
				if idRules := rs.byID[id]; len(idRules) > 0 {
					cand = append(cand, idRules...)
				}
			}
			if clsAttr := n.Get("class"); clsAttr != "" && len(rs.byClass) > 0 {
				// Zero-allocation whitespace scan of class attribute.
				var seen map[string]bool
				firstClass := ""
				i := 0
				for i < len(clsAttr) {
					for i < len(clsAttr) && isSpace(clsAttr[i]) {
						i++
					}
					start := i
					for i < len(clsAttr) && !isSpace(clsAttr[i]) {
						i++
					}
					if i == start {
						break
					}
					c := clsAttr[start:i]
					cr := rs.byClass[c]
					if len(cr) == 0 {
						continue
					}
					if firstClass == "" {
						firstClass = c
					} else if firstClass == c {
						continue
					} else {
						if seen == nil {
							seen = map[string]bool{firstClass: true, c: true}
						} else if seen[c] {
							continue
						} else {
							seen[c] = true
						}
					}
					cand = append(cand, cr...)
				}
			}
			st := computeWithMedia(n, parent, cand, vw, vh, dark)
			rs.attachPseudos(n, st, vw, vh, dark)
			out[n] = st
			next = st
			nextCanon++
			curCanon = nextCanon
			if shareable {
				share[sk] = shareEntry{st: st, canon: curCanon}
			}
		}
		for _, c := range n.Children {
			walk(c, next, curCanon)
		}
		if n.ShadowRoot != nil {
			order := 0
			shadowRules := Parse(UserAgent, OriginUA, &order)
			n.ShadowRoot.Walk(func(sn *dom.Node) {
				if sn.Type == dom.TypeElement && sn.Tag == "style" {
					shadowRules = append(shadowRules, Parse(sn.TextContent(), OriginAuthor, &order)...)
				}
			})
			srs := NewRuleSet(shadowRules)
			if rs.darkModeSet {
				srs.SetDarkMode(dark)
			}
			for k, v := range srs.applyWithParent(n.ShadowRoot, next) {
				out[k] = v
			}
		}
	}
	walk(doc, rootParent, 0)
	return out
}

// Apply computes a style for every element, parent before child.
func Apply(doc *dom.Node, rules []Rule) map[*dom.Node]*Style {
	return NewRuleSet(rules).Apply(doc)
}

type winner struct {
	rank   int
	spec   [3]int
	order  int
	val    string
	parsed declParsed
}

func better(a, b winner) bool {
	if a.rank != b.rank {
		return a.rank > b.rank
	}
	if a.spec[0] != b.spec[0] {
		return a.spec[0] > b.spec[0]
	}
	if a.spec[1] != b.spec[1] {
		return a.spec[1] > b.spec[1]
	}
	if a.spec[2] != b.spec[2] {
		return a.spec[2] > b.spec[2]
	}
	return a.order > b.order
}

// Compute returns the computed style of element n.
func Compute(n *dom.Node, parent *Style, rules []Rule) *Style {
	vw, vh := Viewport()
	return computeWithMedia(n, parent, rules, vw, vh, darkModeEnabled.Load())
}

func (rs *RuleSet) attachPseudos(n *dom.Node, st *Style, vw, vh float64, dark bool) {
	if rs.before.count > 0 {
		cand := rs.before.gather(n, nil)
		if len(cand) > 0 {
			if pst := computeStyle(n, st, cand, "before", vw, vh, dark); pst != nil && pst.HasContent && pst.Display != "none" {
				st.Before = pst
			}
		}
	}
	if rs.after.count > 0 {
		cand := rs.after.gather(n, nil)
		if len(cand) > 0 {
			if pst := computeStyle(n, st, cand, "after", vw, vh, dark); pst != nil && pst.HasContent && pst.Display != "none" {
				st.After = pst
			}
		}
	}
}

// computeWithMedia returns the computed style of element n evaluated against
// explicit viewport dimensions and prefers-color-scheme preference.
func computeWithMedia(n *dom.Node, parent *Style, rules []Rule, vw, vh float64, dark bool) *Style {
	return computeStyle(n, parent, rules, "", vw, vh, dark)
}

func computeStyle(n *dom.Node, parent *Style, rules []Rule, pseudoElem string, vw, vh float64, dark bool) *Style {
	if parent == nil {
		parent = Initial()
	}
	st := &Style{
		Display:        "inline",
		Color:          parent.Color,
		ColorScheme:    parent.ColorScheme,
		UsedDarkScheme: parent.UsedDarkScheme,
		Opacity:        1,
		FontSize:       parent.FontSize,
		FontWeight:     parent.FontWeight,
		FontStyle:      parent.FontStyle,
		FontFamily:     parent.FontFamily,
		TextAlign:      parent.TextAlign,
		VerticalAlign:  "baseline",
		WhiteSpace:     parent.WhiteSpace,
		LineHeight:     parent.LineHeight,
		BoxSizing:      "content-box",
		Position:       "static",
		Float:          "none",
		Clear:          "none",
		ObjectFit:      "fill",
		Overflow:       "visible",
		Top:            Length{Unit: UnitAuto},
		Right:          Length{Unit: UnitAuto},
		Bottom:         Length{Unit: UnitAuto},
		Left:           Length{Unit: UnitAuto},
		Width:          Length{Unit: UnitAuto},
		Height:         Length{Unit: UnitAuto},
		MinWidth:       Length{Unit: UnitAuto},
		MaxWidth:       Length{Unit: UnitAuto},
		MinHeight:      Length{Unit: UnitAuto},
		MaxHeight:      Length{Unit: UnitAuto},
		FlexDirection:  "row",
		FlexWrap:       "nowrap",
		FlexShrink:     1,
		FlexBasis:      Length{Unit: UnitAuto},
		Visibility:     parent.Visibility,
		PointerEvents:  parent.PointerEvents,
		JustifyContent: "flex-start",
		JustifyItems:   "stretch",
		JustifySelf:    "auto",
		AlignItems:     "stretch",
		AlignSelf:      "auto",
		Margin: [4]Length{
			{Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx},
		},
		Padding: [4]Length{
			{Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx},
		},
		Vars: parent.Vars,
	}

	var wins [propCount]winner
	var mask [2]uint64
	var customWins map[string]winner

	consider := func(d Decl, origin Origin, spec [3]int, order int) {
		rank := 1
		if origin == OriginAuthor {
			rank = 2
		}
		if d.Important {
			if origin == OriginAuthor {
				rank = 4
			} else {
				rank = 3
			}
		}
		dp := d.parsed
		if dp.id == propCustom && !strings.HasPrefix(d.Prop, "--") {
			// Handle synthetic Decl constructed outside Parse().
			dp = preparseDecl(d.Prop, d.Value)
		}
		w := winner{rank: rank, spec: spec, order: order, val: d.Value, parsed: dp}
		if dp.id == propCustom {
			if !strings.HasPrefix(d.Prop, "--") {
				return
			}
			if customWins == nil {
				customWins = map[string]winner{}
			}
			if old, ok := customWins[d.Prop]; !ok || better(w, old) {
				customWins[d.Prop] = w
			}
			return
		}
		word := dp.id >> 6
		bit := uint64(1) << (dp.id & 63)
		if (mask[word]&bit) == 0 || better(w, wins[dp.id]) {
			wins[dp.id] = w
			mask[word] |= bit
		}
	}

	matchedAny := false
	for _, r := range rules {
		if r.Media != "" && !EvalMediaFor(r.Media, vw, vh, dark) {
			continue
		}
		if pseudoElem != "" {
			if !MatchPseudoElem(r.Sel, n, pseudoElem) {
				continue
			}
		} else if !Match(r.Sel, n) {
			continue
		}
		matchedAny = true
		for _, d := range r.Decls {
			consider(d, r.Origin, r.Spec, d.Order)
		}
	}
	if pseudoElem != "" && !matchedAny {
		return nil
	}
	// Blink quirks.css: in quirks mode (document without <!DOCTYPE>),
	// form has margin-block-end: 1em (margin-bottom: 1em).
	if pseudoElem == "" && n.Tag == "form" && isQuirksMode(n) {
		consider(Decl{Prop: "margin-bottom", Value: "1em"}, OriginUA, [3]int{0, 0, 1}, -3)
	}
	// Legacy HTML presentational attributes (specificity 0,0,0, Author origin).
	if pseudoElem == "" {
		if bg := strings.TrimSpace(n.Get("bgcolor")); bg != "" {
			consider(Decl{Prop: "background-color", Value: bg}, OriginAuthor, [3]int{0, 0, 0}, -2)
		}
		if n.Tag == "table" || n.Tag == "td" || n.Tag == "th" || n.Tag == "tr" {
			if wa := strings.TrimSpace(n.Get("width")); wa != "" && n.Tag != "tr" {
				if _, err := strconv.ParseFloat(wa, 64); err == nil {
					wa += "px"
				}
				consider(Decl{Prop: "width", Value: wa}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if ha := strings.TrimSpace(n.Get("height")); ha != "" {
				if _, err := strconv.ParseFloat(ha, 64); err == nil {
					ha += "px"
				}
				consider(Decl{Prop: "height", Value: ha}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if n.Tag == "table" && (strings.EqualFold(strings.TrimSpace(n.Get("align")), "center") || (n.Parent != nil && n.Parent.Tag == "center")) {
				consider(Decl{Prop: "margin-left", Value: "auto"}, OriginAuthor, [3]int{0, 0, 0}, -1)
				consider(Decl{Prop: "margin-right", Value: "auto"}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if n.Tag == "td" || n.Tag == "th" || n.Tag == "tr" {
				switch strings.ToLower(strings.TrimSpace(n.Get("align"))) {
				case "left", "right", "center", "justify":
					consider(Decl{Prop: "text-align", Value: strings.ToLower(strings.TrimSpace(n.Get("align")))}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
				switch va := strings.ToLower(strings.TrimSpace(n.Get("valign"))); va {
				case "top", "middle", "bottom", "baseline":
					consider(Decl{Prop: "vertical-align", Value: va}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
			if n.Tag == "td" || n.Tag == "th" {
				if cp := ancestorTableCellPadding(n); cp != "" {
					for _, p := range []string{"padding-top", "padding-right", "padding-bottom", "padding-left"} {
						consider(Decl{Prop: p, Value: cp}, OriginAuthor, [3]int{0, 0, 0}, -2)
					}
				}
			}
		}
		if inline := strings.TrimSpace(n.Get("style")); inline != "" {
			ord := 0
			for _, d := range parseDecls(inline, &ord) {
				consider(d, OriginAuthor, [3]int{1, 0, 0}, 1<<30+d.Order)
			}
		}
	}

	// Inherit and override CSS custom properties (--*).
	if len(customWins) > 0 {
		ownVars := make(map[string]string, len(parent.Vars)+len(customWins))
		for k, v := range parent.Vars {
			ownVars[k] = v
		}
		for prop, w := range customWins {
			ownVars[prop] = strings.TrimSpace(w.val)
		}
		st.Vars = ownVars
	}

	has := func(id propID) bool { return (mask[id>>6] & (uint64(1) << (id & 63))) != 0 }
	strVal := func(id propID) string {
		w := wins[id]
		if w.parsed.hasVar {
			return resolveVars(w.val, st.Vars, 0)
		}
		return w.val
	}
	lenVal := func(id propID) (Length, bool) {
		w := wins[id]
		if !w.parsed.hasVar {
			return w.parsed.lenVal, w.parsed.lenOK
		}
		return parseLen(resolveVars(w.val, st.Vars, 0))
	}
	// Resolve CSS color-scheme before evaluating colors so light-dark() and
	// dark CanvasText defaults match Chromium/Blink.
	if has(propColorScheme) {
		st.ColorScheme = strings.ToLower(strings.TrimSpace(strVal(propColorScheme)))
	}
	st.UsedDarkScheme = resolveUsedDarkScheme(st.ColorScheme, dark)
	if st.UsedDarkScheme != parent.UsedDarkScheme {
		black := color.NRGBA{A: 255}
		white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		if st.UsedDarkScheme && st.Color == black {
			st.Color = white
		} else if !st.UsedDarkScheme && st.Color == white {
			st.Color = black
		}
	}

	colVal := func(id propID) (color.NRGBA, bool, bool) {
		w := wins[id]
		if !w.parsed.hasVar {
			return w.parsed.colVal, w.parsed.colCurrent, w.parsed.colOK
		}
		return ParseColorForScheme(resolveVars(w.val, st.Vars, 0), st.UsedDarkScheme)
	}

	if has(propFontSize) {
		st.FontSize = resolveFontSize(strVal(propFontSize), parent.FontSize)
		if st.FontSize < 0 {
			st.FontSize = 0
		}
	}
	if has(propFontWeight) {
		st.FontWeight = resolveWeight(strVal(propFontWeight), parent.FontWeight)
	}
	if has(propFontStyle) {
		w := wins[propFontStyle]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.FontStyle = w.parsed.strVal
		} else {
			switch strings.ToLower(strings.TrimSpace(strVal(propFontStyle))) {
			case "italic", "oblique":
				st.FontStyle = "italic"
			default:
				st.FontStyle = "normal"
			}
		}
	}
	if has(propFontFamily) {
		w := wins[propFontFamily]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.FontFamily = w.parsed.strVal
		} else {
			st.FontFamily = firstFamily(strVal(propFontFamily))
		}
	}
	if has(propColor) {
		if c, current, ok := colVal(propColor); ok && !current {
			st.Color = c
		}
	}
	if has(propBackgroundColor) {
		if c, current, ok := colVal(propBackgroundColor); ok {
			if current {
				c = st.Color
			}
			st.Background = c
			st.HasBG = c.A > 0
		}
	}
	if has(propOpacity) {
		w := wins[propOpacity]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.Opacity = w.parsed.numVal
		} else if f, err := strconv.ParseFloat(strings.TrimSpace(strVal(propOpacity)), 64); err == nil {
			if f < 0 {
				f = 0
			} else if f > 1 {
				f = 1
			}
			st.Opacity = f
		}
	}
	if has(propDisplay) {
		w := wins[propDisplay]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.Display = w.parsed.strVal
		} else {
			st.Display = normalizeDisplay(strVal(propDisplay))
		}
	}
	if has(propBoxSizing) {
		w := wins[propBoxSizing]
		if !w.parsed.hasVar {
			if w.parsed.strVal == "border-box" {
				st.BoxSizing = "border-box"
			}
		} else if strings.EqualFold(strings.TrimSpace(strVal(propBoxSizing)), "border-box") {
			st.BoxSizing = "border-box"
		}
	}
	if has(propPosition) {
		w := wins[propPosition]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.Position = w.parsed.strVal
			}
		} else {
			switch p := strings.ToLower(strings.TrimSpace(strVal(propPosition))); p {
			case "static", "relative", "absolute", "fixed", "sticky":
				st.Position = p
			}
		}
	}
	if has(propZIndex) {
		w := wins[propZIndex]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.ZIndex = int(w.parsed.numVal)
			st.HasZIndex = true
		} else if zi, err := strconv.Atoi(strings.TrimSpace(strVal(propZIndex))); err == nil {
			st.ZIndex = zi
			st.HasZIndex = true
		}
	}
	if has(propTop) {
		if l, ok := lenVal(propTop); ok {
			st.Top = l
		}
	}
	if has(propRight) {
		if l, ok := lenVal(propRight); ok {
			st.Right = l
		}
	}
	if has(propBottom) {
		if l, ok := lenVal(propBottom); ok {
			st.Bottom = l
		}
	}
	if has(propLeft) {
		if l, ok := lenVal(propLeft); ok {
			st.Left = l
		}
	}
	if has(propFlexDirection) {
		w := wins[propFlexDirection]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.FlexDirection = w.parsed.strVal
			}
		} else {
			switch d := strings.ToLower(strings.TrimSpace(strVal(propFlexDirection))); d {
			case "row", "column", "row-reverse", "column-reverse":
				st.FlexDirection = d
			}
		}
	}
	if has(propFlexWrap) {
		w := wins[propFlexWrap]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.FlexWrap = w.parsed.strVal
			}
		} else {
			switch fw := strings.ToLower(strings.TrimSpace(strVal(propFlexWrap))); fw {
			case "nowrap", "wrap", "wrap-reverse":
				st.FlexWrap = fw
			}
		}
	}
	if has(propJustifyContent) {
		w := wins[propJustifyContent]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.JustifyContent = w.parsed.strVal
			}
		} else if j := normalizeJustify(strVal(propJustifyContent)); j != "" {
			st.JustifyContent = j
		}
	}
	if has(propAlignItems) {
		w := wins[propAlignItems]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.AlignItems = w.parsed.strVal
			}
		} else if a := normalizeAlign(strVal(propAlignItems)); a != "" {
			st.AlignItems = a
		}
	}
	if has(propAlignSelf) {
		w := wins[propAlignSelf]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.AlignSelf = w.parsed.strVal
			}
		} else {
			v := strings.ToLower(strings.TrimSpace(strVal(propAlignSelf)))
			if v == "auto" {
				st.AlignSelf = "auto"
			} else if a := normalizeAlign(v); a != "" {
				st.AlignSelf = a
			}
		}
	}
	if has(propJustifyItems) {
		w := wins[propJustifyItems]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.JustifyItems = w.parsed.strVal
			}
		} else if a := normalizeAlign(strVal(propJustifyItems)); a != "" {
			st.JustifyItems = a
		}
	}
	if has(propJustifySelf) {
		w := wins[propJustifySelf]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.JustifySelf = w.parsed.strVal
			}
		} else {
			v := strings.ToLower(strings.TrimSpace(strVal(propJustifySelf)))
			if v == "auto" {
				st.JustifySelf = "auto"
			} else if a := normalizeAlign(v); a != "" {
				st.JustifySelf = a
			}
		}
	}
	if has(propFloat) {
		w := wins[propFloat]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.Float = w.parsed.strVal
			}
		} else {
			switch f := strings.ToLower(strings.TrimSpace(strVal(propFloat))); f {
			case "left", "inline-start":
				st.Float = "left"
			case "right", "inline-end":
				st.Float = "right"
			case "none":
				st.Float = "none"
			}
		}
	}
	if has(propClear) {
		w := wins[propClear]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.Clear = w.parsed.strVal
			}
		} else {
			switch c := strings.ToLower(strings.TrimSpace(strVal(propClear))); c {
			case "left", "inline-start":
				st.Clear = "left"
			case "right", "inline-end":
				st.Clear = "right"
			case "both", "none":
				st.Clear = c
			}
		}
	}
	if has(propFlexGrow) {
		w := wins[propFlexGrow]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.FlexGrow = w.parsed.numVal
		} else {
			low := strings.ToLower(strings.TrimSpace(strVal(propFlexGrow)))
			if low == "unset" || low == "initial" {
				st.FlexGrow = 0
			} else if f, err := strconv.ParseFloat(low, 64); err == nil && f >= 0 {
				st.FlexGrow = f
			}
		}
	}
	if has(propFlexShrink) {
		w := wins[propFlexShrink]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.FlexShrink = w.parsed.numVal
		} else {
			low := strings.ToLower(strings.TrimSpace(strVal(propFlexShrink)))
			if low == "unset" || low == "initial" {
				st.FlexShrink = 1
			} else if f, err := strconv.ParseFloat(low, 64); err == nil && f >= 0 {
				st.FlexShrink = f
			}
		}
	}
	if has(propFlexBasis) {
		if l, ok := lenVal(propFlexBasis); ok {
			st.FlexBasis = l
		}
	}
	if has(propOrder) {
		w := wins[propOrder]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.Order = int(w.parsed.numVal)
		} else if ord, err := strconv.Atoi(strings.TrimSpace(strVal(propOrder))); err == nil {
			st.Order = ord
		}
	}
	if has(propVisibility) {
		w := wins[propVisibility]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.Visibility = w.parsed.strVal
			}
		} else {
			switch v := strings.ToLower(strings.TrimSpace(strVal(propVisibility))); v {
			case "visible", "hidden", "collapse":
				st.Visibility = v
			}
		}
	}
	if has(propPointerEvents) {
		w := wins[propPointerEvents]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.PointerEvents = w.parsed.strVal
			}
		} else {
			switch pe := strings.ToLower(strings.TrimSpace(strVal(propPointerEvents))); pe {
			case "none", "auto":
				st.PointerEvents = pe
			}
		}
	}
	if has(propTransform) {
		w := wins[propTransform]
		if !w.parsed.hasVar {
			st.Transform = w.parsed.strVal
		} else {
			st.Transform = strings.TrimSpace(strVal(propTransform))
		}
	}
	if has(propGap) {
		fields := strings.Fields(strVal(propGap))
		if len(fields) > 0 {
			if l, ok := parseLen(fields[0]); ok {
				if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
					st.Gap = px
					st.RowGap = px
					st.ColGap = px
				}
			}
		}
		if len(fields) > 1 {
			if l, ok := parseLen(fields[1]); ok {
				if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
					st.ColGap = px
				}
			}
		}
	}
	if has(propRowGap) {
		if l, ok := parseLen(strVal(propRowGap)); ok {
			if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
				st.RowGap = px
			}
		}
	}
	if has(propColumnGap) {
		if l, ok := parseLen(strVal(propColumnGap)); ok {
			if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
				st.ColGap = px
			}
		}
	}
	if has(propGridTemplateCols) {
		w := wins[propGridTemplateCols]
		if !w.parsed.hasVar {
			st.GridTemplateCols = w.parsed.strVal
		} else {
			st.GridTemplateCols = strings.TrimSpace(strVal(propGridTemplateCols))
		}
	}
	if has(propGridTemplateRows) {
		w := wins[propGridTemplateRows]
		if !w.parsed.hasVar {
			st.GridTemplateRows = w.parsed.strVal
		} else {
			st.GridTemplateRows = strings.TrimSpace(strVal(propGridTemplateRows))
		}
	}
	if has(propGridTemplateAreas) {
		w := wins[propGridTemplateAreas]
		if !w.parsed.hasVar {
			st.GridTemplateAreas = w.parsed.strVal
		} else {
			st.GridTemplateAreas = strings.TrimSpace(strVal(propGridTemplateAreas))
		}
	}
	if has(propGridArea) {
		w := wins[propGridArea]
		if !w.parsed.hasVar {
			st.GridArea = w.parsed.strVal
		} else {
			st.GridArea = strings.TrimSpace(strVal(propGridArea))
		}
	}
	if has(propGridColumn) {
		w := wins[propGridColumn]
		if !w.parsed.hasVar {
			st.GridColumn = w.parsed.strVal
		} else {
			st.GridColumn = strings.TrimSpace(strVal(propGridColumn))
		}
	}
	if has(propGridColumnStart) {
		w := wins[propGridColumnStart]
		if !w.parsed.hasVar {
			st.GridColumnStart = w.parsed.strVal
		} else {
			st.GridColumnStart = strings.TrimSpace(strVal(propGridColumnStart))
		}
	}
	if has(propGridColumnEnd) {
		w := wins[propGridColumnEnd]
		if !w.parsed.hasVar {
			st.GridColumnEnd = w.parsed.strVal
		} else {
			st.GridColumnEnd = strings.TrimSpace(strVal(propGridColumnEnd))
		}
	}
	if has(propGridRow) {
		w := wins[propGridRow]
		if !w.parsed.hasVar {
			st.GridRow = w.parsed.strVal
		} else {
			st.GridRow = strings.TrimSpace(strVal(propGridRow))
		}
	}
	if has(propGridRowStart) {
		w := wins[propGridRowStart]
		if !w.parsed.hasVar {
			st.GridRowStart = w.parsed.strVal
		} else {
			st.GridRowStart = strings.TrimSpace(strVal(propGridRowStart))
		}
	}
	if has(propGridRowEnd) {
		w := wins[propGridRowEnd]
		if !w.parsed.hasVar {
			st.GridRowEnd = w.parsed.strVal
		} else {
			st.GridRowEnd = strings.TrimSpace(strVal(propGridRowEnd))
		}
	}
	if has(propBorderRadius) {
		w := wins[propBorderRadius]
		if !w.parsed.hasVar {
			if w.parsed.lenOK {
				st.BorderRadius = w.parsed.lenVal
			}
		} else if fields := strings.Fields(strVal(propBorderRadius)); len(fields) > 0 {
			if l, ok := parseLen(fields[0]); ok {
				st.BorderRadius = l
			}
		}
	}
	if has(propOverflow) {
		w := wins[propOverflow]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.Overflow = w.parsed.strVal
		} else {
			switch strings.ToLower(strings.TrimSpace(strVal(propOverflow))) {
			case "hidden", "clip", "scroll", "auto":
				st.Overflow = "hidden"
			default:
				st.Overflow = "visible"
			}
		}
	}
	if has(propAspectRatio) {
		w := wins[propAspectRatio]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.AspectRatio = w.parsed.numVal
		} else if r, ok := parseAspectRatio(strVal(propAspectRatio)); ok {
			st.AspectRatio = r
		}
	}
	if has(propContent) {
		raw := strings.TrimSpace(strVal(propContent))
		low := strings.ToLower(raw)
		if low != "" && low != "none" && low != "normal" {
			if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
				st.Content = raw[1 : len(raw)-1]
				st.HasContent = true
			}
		}
	}
	if has(propObjectFit) {
		w := wins[propObjectFit]
		if !w.parsed.hasVar {
			if w.parsed.strVal != "" {
				st.ObjectFit = w.parsed.strVal
			}
		} else {
			switch f := strings.ToLower(strings.TrimSpace(strVal(propObjectFit))); f {
			case "cover", "contain", "fill":
				st.ObjectFit = f
			}
		}
	}
	if has(propBackgroundImage) {
		w := wins[propBackgroundImage]
		if !w.parsed.hasVar {
			st.RadialGrad = w.parsed.grad
			st.LinearGrad = w.parsed.linGrad
			st.BackgroundImage = w.parsed.strVal
		} else {
			v := strVal(propBackgroundImage)
			st.RadialGrad = parseRadialGradient(v)
			st.LinearGrad = parseLinearGradient(v)
			st.BackgroundImage = parseBackgroundURL(v)
		}
	}
	if has(propMaskImage) {
		w := wins[propMaskImage]
		if !w.parsed.hasVar {
			st.MaskImage = w.parsed.strVal
		} else {
			st.MaskImage = parseBackgroundURL(strVal(propMaskImage))
		}
	}
	if has(propBoxShadow) {
		w := wins[propBoxShadow]
		var shadows []BoxShadow
		if !w.parsed.hasVar {
			shadows = w.parsed.shadows
		} else {
			shadows = parseBoxShadows(strVal(propBoxShadow), st.FontSize)
		}
		if len(shadows) > 0 {
			resolved := make([]BoxShadow, len(shadows))
			copy(resolved, shadows)
			for i := range resolved {
				if !resolved[i].HasCol {
					resolved[i].Color = st.Color
					resolved[i].HasCol = true
				}
			}
			st.BoxShadows = resolved
		}
	}
	if has(propTextAlign) {
		w := wins[propTextAlign]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.TextAlign = w.parsed.strVal
		} else {
			switch strings.ToLower(strings.TrimSpace(strVal(propTextAlign))) {
			case "right", "end":
				st.TextAlign = "right"
			case "center":
				st.TextAlign = "center"
			default:
				st.TextAlign = "left"
			}
		}
	}
	if has(propVerticalAlign) {
		w := wins[propVerticalAlign]
		va := w.parsed.strVal
		if w.parsed.hasVar || va == "" {
			va = normalizeVerticalAlign(strVal(propVerticalAlign))
		}
		if va == "inherit" {
			st.VerticalAlign = parent.VerticalAlign
		} else if va != "" {
			st.VerticalAlign = va
		}
	}
	if has(propWhiteSpace) {
		w := wins[propWhiteSpace]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.WhiteSpace = w.parsed.strVal
		} else {
			switch strings.ToLower(strings.TrimSpace(strVal(propWhiteSpace))) {
			case "pre", "pre-wrap":
				st.WhiteSpace = "pre"
			case "nowrap":
				st.WhiteSpace = "nowrap"
			default:
				st.WhiteSpace = "normal"
			}
		}
	}
	if has(propLineHeight) {
		st.LineHeight = parseLineHeight(strVal(propLineHeight), st.FontSize)
	}
	if has(propWidth) {
		if l, ok := lenVal(propWidth); ok {
			st.Width = l
		}
	}
	if has(propHeight) {
		if l, ok := lenVal(propHeight); ok {
			st.Height = l
		}
	}
	if has(propMinWidth) {
		if l, ok := lenVal(propMinWidth); ok {
			st.MinWidth = l
		}
	}
	if has(propMaxWidth) {
		if l, ok := lenVal(propMaxWidth); ok {
			st.MaxWidth = l
		}
	}
	if has(propMinHeight) {
		if l, ok := lenVal(propMinHeight); ok {
			st.MinHeight = l
		}
	}
	if has(propMaxHeight) {
		if l, ok := lenVal(propMaxHeight); ok {
			st.MaxHeight = l
		}
	}
	marginProps := [4]propID{propMarginTop, propMarginRight, propMarginBottom, propMarginLeft}
	for i, pid := range marginProps {
		if has(pid) {
			if l, ok := lenVal(pid); ok {
				st.Margin[i] = l
			}
		}
	}
	padProps := [4]propID{propPaddingTop, propPaddingRight, propPaddingBottom, propPaddingLeft}
	for i, pid := range padProps {
		if has(pid) {
			if l, ok := lenVal(pid); ok {
				st.Padding[i] = l
			}
		}
	}
	bwProps := [4]propID{propBorderTopWidth, propBorderRightWidth, propBorderBottomWidth, propBorderLeftWidth}
	for i, pid := range bwProps {
		if has(pid) {
			w := wins[pid]
			if !w.parsed.hasVar && w.parsed.numOK {
				st.BorderWidth[i] = w.parsed.numVal
			} else {
				st.BorderWidth[i] = parseBorderWidth(strVal(pid), st.FontSize)
			}
		}
	}
	st.BorderColor = st.Color
	if has(propBorderColor) {
		if c, current, ok := colVal(propBorderColor); ok && !current {
			st.BorderColor = c
		}
	}
	st.BorderColors = [4]color.NRGBA{st.BorderColor, st.BorderColor, st.BorderColor, st.BorderColor}
	bcProps := [4]propID{propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor}
	for i, pid := range bcProps {
		if has(pid) {
			if c, current, ok := colVal(pid); ok {
				if current {
					c = st.Color
				}
				st.BorderColors[i] = c
			}
		}
	}
	if has(propBorderTopColor) {
		st.BorderColor = st.BorderColors[0]
	}
	return st
}

func parseAspectRatio(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if a, b, ok := strings.Cut(s, "/"); ok {
		fa, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		fb, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
		if err1 == nil && err2 == nil && fa > 0 && fb > 0 {
			return fa / fb, true
		}
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err == nil && f > 0 {
		return f, true
	}
	return 0, false
}

// ancestorTableCellPadding returns the CSS length value of the nearest
// enclosing <table>'s cellpadding attribute (e.g. "0px", "4px"), or "" if unset.
func ancestorTableCellPadding(n *dom.Node) string {
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		if cur.Type != dom.TypeElement {
			continue
		}
		if cur.Tag == "table" {
			cp := strings.TrimSpace(cur.Get("cellpadding"))
			if cp == "" {
				return ""
			}
			if _, err := strconv.ParseFloat(cp, 64); err == nil {
				return cp + "px"
			}
			return cp
		}
	}
	return ""
}

// parseBackgroundURL extracts the first url(...) image reference from a CSS
// background or background-image value.
func parseBackgroundURL(s string) string {
	low := strings.ToLower(s)
	idx := strings.Index(low, "url(")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(s[idx+4:])
	if rest == "" {
		return ""
	}
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		end := strings.IndexByte(rest[1:], q)
		if end < 0 {
			return ""
		}
		return strings.TrimSpace(rest[1 : 1+end])
	}
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

// parseRadialGradient parses simple radial-gradient([rx% ry% at cx% cy%,] startCol, endCol [stop%]).
func parseRadialGradient(s string) *RadialGradient {
	low := strings.ToLower(s)
	idx := strings.Index(low, "radial-gradient(")
	if idx < 0 {
		return nil
	}
	start := idx + len("radial-gradient(")
	depth, end := 1, start
	for end < len(s) && depth > 0 {
		if s[end] == '(' {
			depth++
		} else if s[end] == ')' {
			depth--
			if depth == 0 {
				break
			}
		}
		end++
	}
	if depth != 0 {
		return nil
	}
	args := splitTopCommas(s[start:end])
	if len(args) < 2 {
		return nil
	}
	g := &RadialGradient{CX: 0.5, CY: 0.5, RX: 0.8, RY: 0.8, EndStop: 1.0}
	colIdx := 0
	if strings.Contains(strings.ToLower(args[0]), "at ") || strings.HasSuffix(strings.TrimSpace(args[0]), "%") {
		colIdx = 1
		shape, pos, hasAt := strings.Cut(strings.ToLower(args[0]), "at")
		shFields := strings.Fields(shape)
		if len(shFields) >= 1 {
			if v, ok := parsePctFrac(shFields[0]); ok && v > 0 {
				g.RX = v
				g.RY = v
			}
		}
		if len(shFields) >= 2 {
			if v, ok := parsePctFrac(shFields[1]); ok && v > 0 {
				g.RY = v
			}
		}
		if hasAt {
			pFields := strings.Fields(pos)
			if len(pFields) >= 1 {
				if v, ok := parsePctFrac(pFields[0]); ok {
					g.CX = v
				}
			}
			if len(pFields) >= 2 {
				if v, ok := parsePctFrac(pFields[1]); ok {
					g.CY = v
				}
			}
		}
	}
	if colIdx+1 >= len(args) {
		return nil
	}
	c1Toks := tokenize(args[colIdx])
	c2Toks := tokenize(args[colIdx+1])
	if len(c1Toks) == 0 || len(c2Toks) == 0 {
		return nil
	}
	c1, _, ok1 := ParseColor(c1Toks[0])
	c2, _, ok2 := ParseColor(c2Toks[0])
	if !ok1 || !ok2 {
		return nil
	}
	g.StartColor = c1
	g.EndColor = c2
	if len(c2Toks) >= 2 {
		if v, ok := parsePctFrac(c2Toks[1]); ok && v > 0 {
			g.EndStop = v
		}
	}
	return g
}

// parseLinearGradient parses CSS linear-gradient([angle | to <side-or-corner>,] stop, stop...).
func parseLinearGradient(s string) *LinearGradient {
	low := strings.ToLower(s)
	idx := strings.Index(low, "linear-gradient(")
	if idx < 0 {
		return nil
	}
	start := idx + len("linear-gradient(")
	depth, end := 1, start
	for end < len(s) && depth > 0 {
		if s[end] == '(' {
			depth++
		} else if s[end] == ')' {
			depth--
			if depth == 0 {
				break
			}
		}
		end++
	}
	if depth != 0 {
		return nil
	}
	args := splitTopCommas(s[start:end])
	if len(args) < 2 {
		return nil
	}
	angle := 180.0 // CSS default: to bottom
	stopIdx := 0
	if ang, ok := parseGradientAngle(args[0]); ok {
		angle = ang
		stopIdx = 1
	}
	var stops []GradientStop
	for _, arg := range args[stopIdx:] {
		toks := tokenize(arg)
		if len(toks) == 0 {
			continue
		}
		c, _, ok := ParseColor(toks[0])
		if !ok {
			continue
		}
		st := GradientStop{Color: c}
		if len(toks) >= 2 {
			if p, ok := parsePctFrac(toks[1]); ok {
				st.Pos = p
				st.HasPos = true
			}
		}
		stops = append(stops, st)
	}
	if len(stops) < 2 {
		return nil
	}
	// Normalize unspecified stop positions per CSS Images 3.
	if !stops[0].HasPos {
		stops[0].Pos = 0
		stops[0].HasPos = true
	}
	if !stops[len(stops)-1].HasPos {
		stops[len(stops)-1].Pos = 1
		stops[len(stops)-1].HasPos = true
	}
	for i := 0; i < len(stops); {
		if stops[i].HasPos {
			i++
			continue
		}
		j := i + 1
		for j < len(stops) && !stops[j].HasPos {
			j++
		}
		startPos := stops[i-1].Pos
		endPos := stops[j].Pos
		span := float64(j - (i - 1))
		for k := i; k < j; k++ {
			stops[k].Pos = startPos + (endPos-startPos)*float64(k-(i-1))/span
			stops[k].HasPos = true
		}
		i = j
	}
	return &LinearGradient{AngleDeg: angle, Stops: stops}
}

func parseGradientAngle(s string) (float64, bool) {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(low, "to ") {
		fields := strings.Fields(low[3:])
		dx, dy := 0.0, 0.0
		for _, f := range fields {
			switch f {
			case "top":
				dy = -1
			case "bottom":
				dy = 1
			case "left":
				dx = -1
			case "right":
				dx = 1
			default:
				return 0, false
			}
		}
		if dx == 0 && dy == 0 {
			return 0, false
		}
		switch {
		case dx == 0 && dy == -1:
			return 0, true
		case dx == 1 && dy == -1:
			return 45, true
		case dx == 1 && dy == 0:
			return 90, true
		case dx == 1 && dy == 1:
			return 135, true
		case dx == 0 && dy == 1:
			return 180, true
		case dx == -1 && dy == 1:
			return 225, true
		case dx == -1 && dy == 0:
			return 270, true
		case dx == -1 && dy == -1:
			return 315, true
		}
		return 180, true
	}
	switch {
	case strings.HasSuffix(low, "deg"):
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(low, "deg")), 64)
		return v, err == nil
	case strings.HasSuffix(low, "turn"):
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(low, "turn")), 64)
		return v * 360.0, err == nil
	case strings.HasSuffix(low, "rad"):
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(low, "rad")), 64)
		return v * 180.0 / 3.141592653589793, err == nil
	case strings.HasSuffix(low, "grad"):
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(low, "grad")), 64)
		return v * 0.9, err == nil
	}
	return 0, false
}

// parseBoxShadows parses comma-separated CSS box-shadow layers.
func parseBoxShadows(s string, fontSize float64) []BoxShadow {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "none") || strings.EqualFold(s, "initial") || strings.EqualFold(s, "unset") {
		return nil
	}
	var out []BoxShadow
	for _, layer := range splitTopCommas(s) {
		toks := tokenize(layer)
		if len(toks) < 2 {
			continue
		}
		var sh BoxShadow
		var nums []float64
		valid := true
		for _, tok := range toks {
			low := strings.ToLower(tok)
			if low == "inset" {
				sh.Inset = true
				continue
			}
			if l, ok := parseLen(tok); ok && l.Unit != UnitAuto && l.Unit != UnitPercent {
				if px, ok := Resolve(l, fontSize, 0); ok {
					nums = append(nums, px)
					continue
				}
			}
			if c, current, ok := ParseColor(tok); ok {
				if !current {
					sh.Color = c
					sh.HasCol = true
				}
				continue
			}
			valid = false
			break
		}
		if !valid || len(nums) < 2 || len(nums) > 4 {
			continue
		}
		sh.OffsetX = nums[0]
		sh.OffsetY = nums[1]
		if len(nums) >= 3 {
			if nums[2] < 0 {
				continue // negative blur radius is invalid per CSS Backgrounds 3
			}
			sh.Blur = nums[2]
		}
		if len(nums) >= 4 {
			sh.Spread = nums[3]
		}
		out = append(out, sh)
	}
	return out
}

func parsePctFrac(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil {
		return 0, false
	}
	return v / 100.0, true
}

// resolveVars expands CSS var(--name[, fallback]) expressions up to depth 8.
func resolveVars(s string, vars map[string]string, depth int) string {
	if depth > 8 || !strings.Contains(s, "var(") {
		return s
	}
	var out strings.Builder
	i := 0
	for i < len(s) {
		idx := strings.Index(s[i:], "var(")
		if idx < 0 {
			out.WriteString(s[i:])
			break
		}
		out.WriteString(s[i : i+idx])
		start := i + idx + 4
		// Find matching ')' accounting for nested parens.
		pDepth := 1
		end := start
		for end < len(s) && pDepth > 0 {
			if s[end] == '(' {
				pDepth++
			} else if s[end] == ')' {
				pDepth--
				if pDepth == 0 {
					break
				}
			}
			end++
		}
		if pDepth != 0 {
			out.WriteString(s[i+idx:])
			break
		}
		inner := s[start:end]
		name := inner
		fallback := ""
		if comma := strings.IndexByte(inner, ','); comma >= 0 {
			name = inner[:comma]
			fallback = strings.TrimSpace(inner[comma+1:])
		}
		name = strings.TrimSpace(name)
		if val, ok := vars[name]; ok && val != "" {
			out.WriteString(resolveVars(val, vars, depth+1))
		} else if fallback != "" {
			out.WriteString(resolveVars(fallback, vars, depth+1))
		}
		i = end + 1
	}
	return out.String()
}

func resolveFontSize(s string, parent float64) float64 {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "xx-small":
		return 9
	case "x-small":
		return 10
	case "small":
		return 13
	case "medium":
		return 16
	case "large":
		return 18
	case "x-large":
		return 24
	case "xx-large":
		return 32
	case "xxx-large":
		return 48
	case "smaller":
		return parent / 1.2
	case "larger":
		return parent * 1.2
	}
	if l, ok := parseLen(s); ok {
		if v, ok := Resolve(l, parent, parent); ok && v >= 0 {
			return v
		}
	}
	return parent
}

func resolveWeight(s string, parent int) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "normal":
		return 400
	case "bold":
		return 700
	case "bolder":
		if parent >= 600 {
			return 900
		}
		return 700
	case "lighter":
		if parent <= 500 {
			return 300
		}
		return 400
	default:
		v, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return 400
		}
		return v
	}
}

func parseLineHeight(s string, font float64) Length {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "normal" {
		return Length{Unit: UnitAuto}
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil {
			return Length{Unit: UnitAuto}
		}
		return Length{Unit: UnitPx, Value: font * v / 100}
	}
	if l, ok := parseLen(s); ok {
		switch l.Unit {
		case UnitEm:
			return Length{Unit: UnitPx, Value: l.Value * font}
		case UnitRem:
			return Length{Unit: UnitPx, Value: l.Value * RootFontSize}
		}
		return l
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return Length{Unit: UnitNumber, Value: v}
	}
	return Length{Unit: UnitAuto}
}

func parseBorderWidth(s string, font float64) float64 {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "thin":
		return 1
	case "medium":
		return 3
	case "thick":
		return 5
	case "0":
		return 0
	}
	if l, ok := parseLen(s); ok {
		if v, ok := Resolve(l, font, -1); ok {
			if v < 0 {
				return 0
			}
			return v
		}
	}
	return 0
}

func firstFamily(s string) string {
	var families []string
	for _, part := range strings.Split(s, ",") {
		f := strings.TrimSpace(part)
		f = strings.Trim(f, `"' `)
		if f == "" {
			continue
		}
		families = append(families, strings.ToLower(f))
	}
	if len(families) == 0 {
		return "sans-serif"
	}
	return strings.Join(families, ", ")
}

// resolveUsedDarkScheme determines whether an element's used color-scheme is
// dark given its computed color-scheme value and the page's prefers-color-scheme.
// Matches CSS Color Adjustment Level 1 §2.2:
//   - "dark" or "only dark": always dark
//   - "light dark" or "dark light": dark iff prefersDark
//   - "normal", "light", "only light", or "": always light
func resolveUsedDarkScheme(scheme string, prefersDark bool) bool {
	if scheme == "" || scheme == "normal" {
		return false
	}
	hasLight, hasDark := false, false
	for _, tok := range strings.Fields(scheme) {
		switch tok {
		case "light":
			hasLight = true
		case "dark":
			hasDark = true
		}
	}
	if hasDark && !hasLight {
		return true
	}
	if hasDark && hasLight {
		return prefersDark
	}
	return false
}

// isQuirksMode reports whether node n belongs to a document in HTML quirks mode
// (a Document node with no <!DOCTYPE> child).
func isQuirksMode(n *dom.Node) bool {
	if n == nil {
		return false
	}
	doc := n.Owner
	if doc == nil {
		for cur := n; cur != nil; cur = cur.Parent {
			if cur.Type == dom.TypeDocument {
				doc = cur
				break
			}
		}
	}
	if doc == nil || doc.Type != dom.TypeDocument {
		return false
	}
	for _, c := range doc.Children {
		if c.Type == dom.TypeDoctype {
			return false
		}
	}
	return true
}
