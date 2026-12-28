package css

import (
	"image/color"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
	snaps "godeep/pkg/web/snap"
)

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
	on                      *Screen  // what it was computed for; not a part of what it says
	starting                bool     // with the rules of @starting-style
	forced                  *forcing // with forced colors only
	Display                 string
	Color                   color.NRGBA
	Shades                  map[propID]*shade // the colors that aren't one of the old ones, as they were written
	bodyColor               *color.NRGBA      // of the body around, in quirks mode, for tables
	ColorScheme             string            // CSS color-scheme (e.g. "normal", "light", "dark", "light dark")
	UsedDarkScheme          bool              // resolved used color-scheme: true when dark
	Darkened                bool              // by automatic dark mode, which paints it as Painted says
	Background              color.NRGBA
	HasBG                   bool
	BG                      []BGLayer // the pictures over the color
	Masks                   []BGLayer
	MaskOp                  string      // how masks are put together: add, subtract, intersect or exclude, or the older words
	TextFill                color.NRGBA // what text is painted with, if HasFill
	HasFill                 bool
	KeepScroll              bool      // overscroll-behavior: the page doesn't scroll on when it is at its end
	NoAnchor                bool      // overflow-anchor: none: the window doesn't stay at it when what is above it grows
	ScrollMargin, ScrollPad [4]Length // the space around the element, and in it, when it is scrolled to
	SnapType                SnapType
	SnapAlign               [2]snaps.Align // block and inline
	SnapStop                bool           // scroll-snap-stop: always
	ScrollFirst             bool           // scroll-initial-target: nearest
	BoxShadows              []BoxShadow
	TextShadows             []BoxShadow
	Decoration              Decoration
	UnderlineOffset         Length     // auto if it goes by the font
	InkThrough              bool       // a line below the text goes through its letters
	Clip                    *ClipShape // what can be seen of it, nil for all
	Filters                 []Filter
	Backdrop                []Filter // backdrop-filter
	Outline                 Outline
	Opacity                 float64

	zoomed         float64 // see Zoomed; 0 for 1
	ownZoom        float64 // the property zoom, 0 if nothing says it
	FontSize       float64
	FontWeight     int
	FontStyle      string // normal or italic
	FontFamily     string
	mono           bool   // the family is monospace and nothing else
	fixedSize      bool   // the font size doesn't go by the browser's own
	AlignLast      string // of the last line: "" if it goes by TextAlign
	Cursor         string // the word for it, which follows pictures: "" if it is auto
	Emphasis       Emphasis
	TextStroke     TextStroke
	TextAlign      string // left, right, center, justify
	AlignWord      string // start or end, if that is what TextAlign comes from, or -webkit-left, -right or -center, which align blocks too
	RTL            bool   // direction: text and boxes go from right to left
	Bidi           string // unicode-bidi, "" if it isn't said, which is normal
	rowTurned      bool   // FlexDirection is turned round, as the direction asks
	VerticalAlign  string // baseline, top, middle, bottom, sub, super, text-top, text-bottom
	WhiteSpace     string // normal, nowrap, pre, pre-wrap, pre-line
	TabSize        Length // a number is spaces, auto 8 of them
	OverflowWrap   string // normal, break-word, anywhere
	BaselineSource string // "" for auto, first, last
	LineBreak      string // "" for auto, loose, normal, strict, anywhere, after-white-space
	WordBreak      string // normal, break-all, keep-all, break-word
	LetterSpacing  float64
	WordSpacing    float64
	ContainerType  string // "", inline-size or size
	ContainerKinds string // all that container-type says, also what no query here asks
	ContainerName  string
	Contain        Containment
	ContainSize    [2]Length // contain-intrinsic-width and -height, without auto
	ContainAuto    [2]bool
	TextIndent     Length // of the first line of a block
	IndentHangs    bool   // of all others instead
	IndentEach     bool   // of the first after each line break, too
	ByFont         bool   // a length was counted in the metrics of a font
	TextWrap       string // auto, balance, pretty, stable
	SmallCaps      string // "", small-caps, or all-small-caps for capitals too
	FontNumeric    string // font-variant-numeric, "" for normal
	FontLigatures  string // font-variant-ligatures, "" for normal
	FontFeatures   string // font-feature-settings, "" for normal
	FontAxes       Axes
	TrimOver       string // what is above this goes from the first line: text, cap or ex
	TrimUnder      string // below the last line: text or alphabetic
	TextTransform  string // uppercase, lowercase, capitalize, or none of them
	LineHeight     Length

	BoxSizing  string // content-box or border-box
	Position   string // static, relative, absolute, fixed
	Float      string // none, left, right
	Clear      string // none, left, right, both
	ZIndex     int
	HasZIndex  bool
	Blend      string // mix-blend-mode, "" for normal
	Isolate    bool   // isolation: isolate
	Isolated   bool   // isolation: isolate, or anything else that only makes a stacking context
	OwnLayer   bool   // Chromium gives it a picture of its own, which can move and fade without being painted again
	WillChange string // as it is written, "" if it isn't said
	Top        Length
	Right      Length
	Bottom     Length
	Left       Length

	Width, Height        Length
	MinWidth, MaxWidth   Length
	MinHeight, MaxHeight Length
	AspectRatio          float64     // width / height when > 0
	AspectAuto           bool        // a picture's own shape goes before that
	ObjectFit            string      // fill, cover, contain, none, scale-down
	ObjectPosition       string      // as written, "" is the middle
	Appearance           string      // none: a form field is drawn by the page
	Restyled             bool        // the page has given it a background or border, so a form field isn't drawn as the browser's
	FieldByText          bool        // a form field is as large as what is in it
	Accent               color.NRGBA // of check boxes, sliders and the like, if it has one
	Caret                color.NRGBA // if HasCaret, else it has the text's color
	HasCaret             bool
	Bars                 Bars       // those that the page styled itself
	BarRoom              [4]float64 // what they take of BorderWidth, in a style of Barred
	Unbarred             *Style     // what that was made of
	barred               *barredAs
	Resize               string    // none: the corner of a textarea can't be dragged
	Overflow             string    // visible, hidden (also for auto and scroll)
	OverflowX, OverflowY string    // as they are written, or empty
	FlowRoot             bool      // display is flow-root; Display says block
	OldBox               bool      // display is -webkit-box or -webkit-inline-box; Display says flex
	ScrollY              bool      // overflow-y is auto or scroll
	TextOverflow         string    // clip, ellipsis
	ListType             string    // of the marker of a list item; "" is disc
	Numerals             *Numerals // the counter styles of the page
	Anchor               *Anchor   // what it says of anchors, nil for nothing
	tries                map[string][]Decl
	ListInside           bool      // the marker is on the first line
	LineClamp            int       // the lines to show at most (-webkit-line-clamp), 0: all
	Margin               [4]Length // top right bottom left
	Padding              [4]Length
	BorderWidth          [4]float64 // pixels
	BorderColor          color.NRGBA
	BorderColors         [4]color.NRGBA // top right bottom left
	carved               uint8          // of the sides whose color is currentcolor, those that look carved: that is drawn in a gray
	BorderStyles         [4]LineStyle   // of sides that have a width
	BorderRadius         Length         // of all corners, unless CornersDiffer
	CornerRadius         [4]Length      // top left, top right, bottom right, bottom left
	CornersDiffer        bool
	CornerTall           [4]Length // how far down the corners go, if HasCornerTall. Otherwise it is by the same lengths as across
	HasCornerTall        bool
	CornerShape          [4]float64 // one less than the parameter of superellipse(), so that 0 is round

	FlexDirection     string // row, column, row-reverse, column-reverse
	FlexWrap          string // nowrap, wrap, wrap-reverse
	JustifyContent    string // normal, flex-start, center, flex-end, space-between, space-around
	AlignContent      string // as JustifyContent, or "" for normal
	AlignUnsafe       bool   // AlignContent was said to be unsafe, which tells only in blocks
	GridAutoFlow      string // row, column, row dense, column dense, or "" for row
	GridAutoCols      string // the sizes of the columns the template doesn't name
	GridAutoRows      string
	JustifyItems      string // stretch, flex-start, center, flex-end
	JustifySelf       string // auto, stretch, flex-start, center, flex-end
	AlignItems        string // stretch, flex-start, center, flex-end
	AlignSelf         string // auto, stretch, flex-start, center, flex-end
	FlexGrow          float64
	FlexShrink        float64
	FlexBasis         Length
	Order             int
	Visibility        string     // visible, hidden, collapse
	PointerEvents     string     // auto, none
	UserSelect        string     // auto, text, none, contain, all
	moves             int        // how much of Transform isn't of the property transform
	own               *[3]string // see moveNames
	Transform         string     // the functions of translate, rotate, scale and transform, as they are written
	TransformOrigin   string
	Space             *Space // nil if it is flat
	RowGap            Gap
	ColGap            Gap
	HasColGap         bool    // it isn't normal, which is 1em between columns of text
	HasRowGap         bool    // it isn't normal
	ColumnCount       int     // 0: auto
	ColumnWidth       float64 // 0: auto
	ColumnRule        ColumnRule
	Frame             *BorderImage // what is painted for the border
	ColumnSpan        bool         // over all columns
	Unbroken          bool         // it stays in one column
	Cloned            bool         // each part of it has all of the border and padding
	ShapeOutside      string       // what lines beside the float go along, "" for its margin box
	ShapeMargin       Length       // around that
	GridTemplateCols  string
	GridTemplateRows  string
	GridTemplateAreas string
	GridColumnStart   string
	GridColumnEnd     string
	GridRowStart      string
	GridRowEnd        string

	Vars *Vars // inherited custom properties

	Motion *Motion // nil if nothing of it takes time
	seldom []*Rule // of the element, those that declare such properties
	// animated are the declarations of Step.With.
	animated []Decl
	Lines    *Lines // that animations can follow, nil if it names none

	Content        string
	HasContent     bool
	ContentParts   []ContentPart // if it isn't only text
	ContentPics    []BGLayer     // the pictures in ContentParts
	ListPic        []BGLayer     // the picture that stands for a bullet, one at most
	Counters       *Counters
	Quotes         []string // nil: “ ” and ‘ ’
	TableLayout    string   // fixed, or empty for auto
	BorderCollapse bool
	BorderSpacing  [2]float64 // between columns, between rows
	CaptionBottom  bool
	HideEmpty      bool      // cells with nothing in them
	SVG            *SVGStyle // nil when nothing is set
	Before         *Style
	HeightFits     bool   // the height is auto, but goes by the content also between two edges
	HeightFills    bool   // the height is stretch: all there is, where that is known
	Behind         *Style // of the ::backdrop of an element in the top layer
	After          *Style
	Marker         *Style            // ::marker, when a rule sets it
	Placeholder    *Style            // ::placeholder, when a rule sets it: only its color is used
	FieldParts     *Parts            // of a field, when a rule of the page sets one or the browser's look is off
	Selected       *Style            // ::selection, when a rule sets it for the element or one it is in: only its colors are used
	Lit            map[string]*Style // of ::highlight(), by Selector.PseudoElem
	lit            litSet            // of such a style: what its rules set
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
		a.FlowRoot == b.FlowRoot && a.OldBox == b.OldBox && a.BoxSizing == b.BoxSizing &&
		a.Position == b.Position && a.SnapType == b.SnapType && a.SnapAlign == b.SnapAlign && a.SnapStop == b.SnapStop && a.ScrollFirst == b.ScrollFirst && a.ScrollMargin == b.ScrollMargin && a.ScrollPad == b.ScrollPad &&
		a.Float == b.Float && a.Clear == b.Clear &&
		a.Top == b.Top && a.Right == b.Right && a.Bottom == b.Bottom && a.Left == b.Left &&
		a.Width == b.Width && a.Height == b.Height &&
		a.MinWidth == b.MinWidth && a.MaxWidth == b.MaxWidth &&
		a.MinHeight == b.MinHeight && a.MaxHeight == b.MaxHeight &&
		a.Margin == b.Margin && a.Padding == b.Padding && a.BorderWidth == b.BorderWidth &&
		a.FontSize == b.FontSize && a.FontWeight == b.FontWeight &&
		a.FontStyle == b.FontStyle && a.FontFamily == b.FontFamily &&
		a.TextAlign == b.TextAlign && a.VerticalAlign == b.VerticalAlign && a.BaselineSource == b.BaselineSource && a.WhiteSpace == b.WhiteSpace && a.TabSize == b.TabSize && a.LineHeight == b.LineHeight &&
		a.TableLayout == b.TableLayout && a.BorderCollapse == b.BorderCollapse && a.BorderSpacing == b.BorderSpacing && a.CaptionBottom == b.CaptionBottom && a.HideEmpty == b.HideEmpty && a.FieldByText == b.FieldByText &&
		a.OverflowWrap == b.OverflowWrap && a.WordBreak == b.WordBreak && a.LineBreak == b.LineBreak && a.LetterSpacing == b.LetterSpacing && a.WordSpacing == b.WordSpacing && a.TextIndent == b.TextIndent && a.IndentHangs == b.IndentHangs && a.IndentEach == b.IndentEach && a.ContainerType == b.ContainerType && a.Contain == b.Contain && a.ContainSize == b.ContainSize && a.ContainerName == b.ContainerName && a.TextWrap == b.TextWrap && a.SmallCaps == b.SmallCaps && a.FontNumeric == b.FontNumeric && a.FontLigatures == b.FontLigatures && a.FontFeatures == b.FontFeatures && a.FontAxes == b.FontAxes && a.RTL == b.RTL && a.Bidi == b.Bidi && a.TrimOver == b.TrimOver && a.TrimUnder == b.TrimUnder && a.TextTransform == b.TextTransform && a.ListType == b.ListType && a.ListInside == b.ListInside && sameLayers(a.ListPic, b.ListPic) && a.Marker.LayoutEqual(b.Marker) && a.HeightFits == b.HeightFits && a.HeightFills == b.HeightFills && (a.Behind == nil) == (b.Behind == nil) && a.Behind.LayoutEqual(b.Behind) && a.TextOverflow == b.TextOverflow && a.Overflow == b.Overflow && a.Bars == b.Bars && (a.Filters == nil) == (b.Filters == nil) && a.Masked() == b.Masked() && (a.Backdrop == nil) == (b.Backdrop == nil) && a.ScrollY == b.ScrollY && a.LineClamp == b.LineClamp &&
		a.FlexDirection == b.FlexDirection && a.FlexWrap == b.FlexWrap &&
		a.JustifyContent == b.JustifyContent && a.JustifyItems == b.JustifyItems && a.JustifySelf == b.JustifySelf &&
		a.AlignContent == b.AlignContent && a.AlignUnsafe == b.AlignUnsafe && a.GridAutoFlow == b.GridAutoFlow && a.GridAutoCols == b.GridAutoCols && a.GridAutoRows == b.GridAutoRows &&
		a.AlignItems == b.AlignItems && a.AlignSelf == b.AlignSelf &&
		a.FlexGrow == b.FlexGrow && a.FlexShrink == b.FlexShrink && a.FlexBasis == b.FlexBasis &&
		a.Order == b.Order && a.RowGap == b.RowGap && a.ColGap == b.ColGap && a.HasColGap == b.HasColGap && a.HasRowGap == b.HasRowGap &&
		a.ColumnCount == b.ColumnCount && a.ColumnWidth == b.ColumnWidth && a.ColumnSpan == b.ColumnSpan && a.ColumnRule == b.ColumnRule && a.AlignLast == b.AlignLast && a.Emphasis == b.Emphasis && a.TextStroke == b.TextStroke && a.Anchor.Equal(b.Anchor) && a.Unbroken == b.Unbroken && a.Cloned == b.Cloned && a.ShapeOutside == b.ShapeOutside && a.ShapeMargin == b.ShapeMargin &&
		a.GridTemplateCols == b.GridTemplateCols && a.GridTemplateRows == b.GridTemplateRows &&
		a.GridTemplateAreas == b.GridTemplateAreas &&
		a.GridColumnStart == b.GridColumnStart && a.GridColumnEnd == b.GridColumnEnd &&
		a.GridRowStart == b.GridRowStart && a.GridRowEnd == b.GridRowEnd &&
		a.zoomed == b.zoomed && a.ownZoom == b.ownZoom && a.AspectRatio == b.AspectRatio && a.AspectAuto == b.AspectAuto && a.Appearance == b.Appearance &&
		a.Transform == b.Transform && a.TransformOrigin == b.TransformOrigin && sameSpace(a.Space, b.Space) && a.Visibility == b.Visibility &&
		a.Content == b.Content && a.HasContent == b.HasContent && slices.Equal(a.ContentParts, b.ContentParts) && a.Counters.equal(b.Counters) && slices.Equal(a.Quotes, b.Quotes) &&
		a.Before.LayoutEqual(b.Before) && a.After.LayoutEqual(b.After) && a.FieldParts.equal(b.FieldParts, (*Style).LayoutEqual)
}

// Initial is the root style before the user-agent sheet (medium font, black).
func Initial() *Style { return (*Screen)(nil).initial() }

func (on *Screen) initial() *Style {
	black := color.NRGBA{A: 255}
	return &Style{
		Display:        "block",
		Color:          black,
		Opacity:        1,
		on:             on,
		FontSize:       on.medium(),
		FontWeight:     400,
		FontStyle:      "normal",
		FontFamily:     "serif", // Chrome's standard font
		TextAlign:      "left",
		AlignWord:      "start",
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
		UserSelect:     "auto",
		JustifyContent: "normal",
		JustifyItems:   "stretch",
		JustifySelf:    "auto",
		AlignItems:     "stretch",
		AlignSelf:      "auto",
	}
}

// winner is the declaration ahead in the cascade for one property. key packs
// rank and specificity so comparing two is one integer comparison.
type winner struct {
	key    uint64
	near   uint16
	order  int
	val    string
	parsed *declParsed
}

func cascadeKey(rank int, spec [3]int) uint64 {
	return uint64(rank)<<48 | uint64(min(spec[0], 0xffff))<<32 | uint64(min(spec[1], 0xffff))<<16 | uint64(min(spec[2], 0xffff))
}

func (w *winner) beatenBy(key uint64, near uint16, order int) bool {
	return key > w.key || key == w.key && (near > w.near || near == w.near && order > w.order)
}

// styling is what makes a form field one that the page draws.
var styling = [...]propID{propBackgroundColor, propBackgroundImage, propBGSize, propBGRepeat, propBGX, propBGY, propBGOrigin, propBGClip, propBGFixed,
	propBorderTopWidth, propBorderRightWidth, propBorderBottomWidth, propBorderLeftWidth, propBorderTopStyle, propBorderRightStyle, propBorderBottomStyle, propBorderLeftStyle,
	propBorderColor, propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor, propRadiusTL, propRadiusTR, propRadiusBR, propRadiusBL,
	propBorderImageSource, propBorderImageSlice, propBorderImageWidth, propBorderImageOutset, propBorderImageRepeat}

// Compute returns the computed style of element n.
func Compute(n *dom.Node, parent *Style, rules []Rule) *Style {
	on := &Screen{Dark: darkModeEnabled.Load()}
	var matched []*Rule
	for i := range rules {
		r := &rules[i]
		if (r.Media == "" || on.Matches(r.Media)) && r.Matches(n) {
			matched = append(matched, r)
		}
	}
	return computeStyle(n, parent, matched, "", on, RootFontSize, nil, nil)
}

// computeStyle cascades the matched rules into the style of element n, or of
// its pseudoElem ("before" or "after"). rootFont is what 1rem is, in px, and
// remCache (optional) keeps declarations rewritten for that size and for on.
func computeStyle(n *dom.Node, parent *Style, matched []*Rule, pseudoElem string, on *Screen, rootFont float64, remCache map[*declParsed]*remDecl, units *fontUnits) *Style {
	if parent == nil {
		parent = on.initial()
	}
	dark := on.Dark
	around := n // whose container the lengths are parts of
	if pseudoElem == "" {
		around = n.Above()
	}
	st := &Style{
		on:              on,
		Display:         "inline",
		Color:           parent.Color,
		Shades:          parent.inkOnly(),
		bodyColor:       parent.bodyColor,
		ColorScheme:     parent.ColorScheme,
		UsedDarkScheme:  parent.UsedDarkScheme,
		Darkened:        parent.Darkened,
		Opacity:         1,
		zoomed:          parent.zoomed,
		FontSize:        parent.FontSize,
		FontWeight:      parent.FontWeight,
		FontStyle:       parent.FontStyle,
		FontFamily:      parent.FontFamily,
		mono:            parent.mono,
		fixedSize:       parent.fixedSize,
		TextAlign:       parent.TextAlign,
		AlignLast:       parent.AlignLast,
		Cursor:          parent.Cursor,
		Emphasis:        parent.Emphasis,
		TextStroke:      parent.TextStroke,
		AlignWord:       parent.AlignWord,
		RTL:             parent.RTL,
		VerticalAlign:   "baseline",
		WhiteSpace:      parent.WhiteSpace,
		OverflowWrap:    parent.OverflowWrap,
		WordBreak:       parent.WordBreak,
		LineBreak:       parent.LineBreak,
		LetterSpacing:   parent.LetterSpacing,
		WordSpacing:     parent.WordSpacing,
		TextIndent:      parent.TextIndent,
		IndentHangs:     parent.IndentHangs,
		IndentEach:      parent.IndentEach,
		TextWrap:        parent.TextWrap,
		SmallCaps:       parent.SmallCaps,
		FontNumeric:     parent.FontNumeric,
		FontLigatures:   parent.FontLigatures,
		FontFeatures:    parent.FontFeatures,
		FontAxes:        parent.FontAxes,
		TextTransform:   parent.TextTransform,
		Accent:          parent.Accent,
		Caret:           parent.Caret,
		HasCaret:        parent.HasCaret,
		ListType:        parent.ListType,
		Numerals:        parent.Numerals,
		tries:           parent.tries,
		ListInside:      parent.ListInside,
		ListPic:         parent.ListPic,
		TabSize:         parent.TabSize,
		Quotes:          parent.Quotes,
		TextShadows:     parent.TextShadows,
		UnderlineOffset: parent.UnderlineOffset,
		InkThrough:      parent.InkThrough,
		LineHeight:      parent.LineHeight,
		BoxSizing:       "content-box",
		Position:        "static",
		Float:           "none",
		Clear:           "none",
		ObjectFit:       "fill",
		Overflow:        "visible",
		Top:             Length{Unit: UnitAuto},
		Right:           Length{Unit: UnitAuto},
		Bottom:          Length{Unit: UnitAuto},
		Left:            Length{Unit: UnitAuto},
		Width:           Length{Unit: UnitAuto},
		Height:          Length{Unit: UnitAuto},
		MinWidth:        Length{Unit: UnitAuto},
		MaxWidth:        Length{Unit: UnitAuto},
		MinHeight:       Length{Unit: UnitAuto},
		MaxHeight:       Length{Unit: UnitAuto},
		FlexDirection:   "row",
		FlexWrap:        "nowrap",
		FlexShrink:      1,
		FlexBasis:       Length{Unit: UnitAuto},
		Visibility:      parent.Visibility,
		PointerEvents:   parent.PointerEvents,
		UserSelect:      parent.UserSelect,
		Selected:        parent.Selected,
		Lit:             parent.Lit,
		SVG:             parent.SVG,
		TextFill:        parent.TextFill,
		HasFill:         parent.HasFill,
		BorderCollapse:  parent.BorderCollapse,
		BorderSpacing:   parent.BorderSpacing,
		CaptionBottom:   parent.CaptionBottom,
		HideEmpty:       parent.HideEmpty,
		JustifyContent:  "normal",
		JustifyItems:    "stretch",
		JustifySelf:     "auto",
		AlignItems:      "stretch",
		AlignSelf:       "auto",
		Margin: [4]Length{
			{Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx},
		},
		Padding: [4]Length{
			{Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx}, {Unit: UnitPx},
		},
		Vars: parent.Vars.inherited(),
	}

	var wins [propCount]winner
	var mask propMask
	var customWins map[string]winner
	var others otherSides

	lit := pseudoElem == "highlight"
	place := uint16(unlayered) // of the layer of what is considered
	near := uint16(0)          // of the rule
	consider := func(d *Decl, origin Origin, spec [3]int, order int) {
		rank := origin.rank(d.Important)
		at := place
		if d.Important && spec[0] != 0xffff { // the first layer is the strongest then
			at = unlayered - place
		}
		key := cascadeKey(rank<<12|int(at), spec)
		dp, val := d.parsed, d.Value
		if dp == nil { // a Decl made outside Parse
			dp = preparseDecl(d.Prop, d.Value)
		}
		if lit && (dp.id != propCustom && litProps[dp.id>>6]&(1<<(dp.id&63)) == 0) {
			return
		}
		if dp.id == propCustom {
			if !strings.HasPrefix(d.Prop, "--") {
				return
			}
			if customWins == nil {
				customWins = map[string]winner{}
			}
			if old, ok := customWins[d.Prop]; !ok || old.beatenBy(key, near, order) {
				customWins[d.Prop] = winner{key: key, near: near, order: order, val: val, parsed: dp}
			}
			return
		}
		word := dp.id >> 6
		bit := uint64(1) << (dp.id & 63)
		w := &wins[dp.id]
		was := mask[word]&bit != 0
		beaten := was && !w.beatenBy(key, near, order)
		if beaten && w.parsed.inline == dp.inline {
			return
		}
		if dp.hasRem && rootFont != RootFontSize || dp.hasView {
			rd := remCache[dp]
			if rd == nil {
				v := on.toPx(remToPx(val, rootFont))
				rd = &remDecl{val: v, parsed: preparseDecl(d.Prop, v)}
				rd.parsed.inline = dp.inline
				if remCache != nil {
					remCache[dp] = rd
				}
			}
			dp, val = rd.parsed, rd.val
		}
		won := winner{key: key, near: near, order: order, val: val, parsed: dp}
		if was && w.parsed.inline != dp.inline {
			lost := *w
			if beaten {
				lost = won
			}
			others.put(dp.id, lost, beaten)
		}
		if !beaten {
			*w = won
			mask[word] |= bit
		}
	}

	for _, r := range matched {
		if place = r.place; r.Layer == "" {
			place = unlayered
		}
		if near = r.near; r.moves {
			st.seldom = append(st.seldom, r)
		}
		for i := range r.Decls {
			consider(&r.Decls[i], r.Origin, r.Spec, r.base+r.Decls[i].Order)
		}
	}
	place, near = 0, 0 // what attributes say is weaker than any layer
	// Legacy HTML presentational attributes (specificity 0,0,0, Author origin).
	if pseudoElem == "" {
		if dir := dirOf(n); dir != "" {
			consider(&Decl{Prop: "direction", Value: dir}, OriginAuthor, [3]int{0, 0, 0}, -2)
			consider(&Decl{Prop: "unicode-bidi", Value: isolation(n)}, OriginUA, [3]int{0, 0, 0}, -2)
		}
		if n.HasAttr("bgcolor") {
			switch n.Tag {
			case "body", "table", "thead", "tbody", "tfoot", "tr", "td", "th", "col", "colgroup", "marquee":
				if bg, ok := legacyColor(n.Get("bgcolor")); ok {
					consider(&Decl{Prop: "background-color", Value: bg}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
		}
		hints(n, func(prop, val string) { consider(&Decl{Prop: prop, Value: val}, OriginAuthor, [3]int{0, 0, 0}, -1) })
		if n.Tag == "hr" {
			hint := func(prop, val string) { consider(&Decl{Prop: prop, Value: val}, OriginAuthor, [3]int{0, 0, 0}, -2) }
			px := func(name string) string {
				v := strings.TrimSpace(n.Get(name))
				if _, err := strconv.ParseFloat(v, 64); err == nil {
					v += "px"
				}
				return v
			}
			if w := px("width"); w != "" {
				hint("width", w)
			}
			col := strings.TrimSpace(n.Get("color"))
			if col == "" && n.HasAttr("noshade") {
				col = "#808080"
			}
			if col != "" {
				hint("background-color", col)
			}
			for _, side := range [4]string{"top", "right", "bottom", "left"} {
				if col != "" {
					hint("border-"+side+"-style", "solid")
					hint("border-"+side+"-color", col)
				}
			}
			if v, err := strconv.Atoi(strings.TrimSpace(n.Get("size"))); err == nil && v > 1 {
				hint("height", strconv.Itoa(v-2)+"px")
			}
			switch strings.ToLower(n.Get("align")) {
			case "left":
				hint("margin-left", "0")
			case "right":
				hint("margin-right", "0")
			}
		}
		if n.Tag == "table" || n.Tag == "td" || n.Tag == "th" || n.Tag == "tr" {
			if wa := strings.TrimSpace(n.Get("width")); wa != "" && n.Tag != "tr" {
				if _, err := strconv.ParseFloat(wa, 64); err == nil {
					wa += "px"
				}
				consider(&Decl{Prop: "width", Value: wa}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if ha := strings.TrimSpace(n.Get("height")); ha != "" {
				if _, err := strconv.ParseFloat(ha, 64); err == nil {
					ha += "px"
				}
				consider(&Decl{Prop: "height", Value: ha}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if cs, err := strconv.ParseFloat(strings.TrimSpace(n.Get("cellspacing")), 64); err == nil && cs >= 0 && n.Tag == "table" {
				consider(&Decl{Prop: "border-spacing", Value: strconv.FormatFloat(cs, 'g', -1, 64) + "px"}, OriginAuthor, [3]int{0, 0, 0}, -2)
			}
			if w, style, col := tableBorder(n); w != "" {
				for _, side := range [4]string{"top", "right", "bottom", "left"} {
					consider(&Decl{Prop: "border-" + side + "-width", Value: w}, OriginAuthor, [3]int{0, 0, 0}, -2)
					consider(&Decl{Prop: "border-" + side + "-style", Value: style}, OriginAuthor, [3]int{0, 0, 0}, -2)
					consider(&Decl{Prop: "border-" + side + "-color", Value: col}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
			if n.Tag == "table" && strings.EqualFold(strings.TrimSpace(n.Get("align")), "center") {
				consider(&Decl{Prop: "margin-left", Value: "auto"}, OriginAuthor, [3]int{0, 0, 0}, -1)
				consider(&Decl{Prop: "margin-right", Value: "auto"}, OriginAuthor, [3]int{0, 0, 0}, -1)
			}
			if n.Tag == "td" || n.Tag == "th" || n.Tag == "tr" {
				switch va := strings.ToLower(strings.TrimSpace(n.Get("valign"))); va {
				case "top", "middle", "bottom", "baseline":
					consider(&Decl{Prop: "vertical-align", Value: va}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
			if n.Tag == "td" || n.Tag == "th" {
				if cp := ancestorTableCellPadding(n); cp != "" {
					for _, p := range []string{"padding-top", "padding-right", "padding-bottom", "padding-left"} {
						consider(&Decl{Prop: p, Value: cp}, OriginAuthor, [3]int{0, 0, 0}, -2)
					}
				}
			}
		}
		if sized(n) {
			for _, a := range [2]string{"width", "height"} {
				v := strings.TrimSuffix(strings.TrimSpace(n.Get(a)), "px")
				if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64); err == nil && f >= 0 {
					if !strings.HasSuffix(v, "%") {
						v += "px"
					}
					consider(&Decl{Prop: a, Value: v}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
		}
		if n.IsPicture() {
			imgHints(n, func(prop, val string) { consider(&Decl{Prop: prop, Value: val}, OriginAuthor, [3]int{0, 0, 0}, -2) })
		}
		if n.Tag == "iframe" {
			if n.HasAttr("frameborder") && leadingInt(n.Get("frameborder")) == 0 {
				for _, side := range [4]string{"top", "right", "bottom", "left"} {
					consider(&Decl{Prop: "border-" + side + "-width", Value: "0"}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
		}
		if n.Tag == "svg" { // they are also its size if CSS says auto
			for _, a := range [2]string{"width", "height"} {
				if v := strings.TrimSpace(n.Get(a)); v != "" {
					if _, err := strconv.ParseFloat(v, 64); err == nil {
						v += "px"
					}
					consider(&Decl{Prop: a, Value: v}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
		}
		if svgElement(n) {
			for _, a := range svgAttrs {
				if v := strings.TrimSpace(n.Get(a)); v != "" {
					consider(&Decl{Prop: a, Value: v}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
			for _, a := range svgText {
				if v := strings.TrimSpace(n.Get(a)); v != "" {
					if _, err := strconv.ParseFloat(v, 64); err == nil && (a == "font-size" || a == "letter-spacing") {
						v += "px"
					}
					consider(&Decl{Prop: a, Value: v}, OriginAuthor, [3]int{0, 0, 0}, -2)
				}
			}
		}
		if inline := strings.TrimSpace(on.inline(n)); inline != "" {
			place = unlayered
			ord := 0
			if n.Quirks() {
				inline = Quirky(inline, true)
			}
			decls, rest := parseRule(inline, &ord)
			if own := (&Rule{ruleText: &ruleText{Decls: decls, Rest: rest, Spec: [3]int{0xffff, 0, 0}}, Origin: OriginAuthor, place: unlayered}); own.hasSeldom() {
				st.seldom = append(st.seldom, own)
			}
			for i := range decls {
				// Inline style beats every selector, however many ids it has.
				consider(&decls[i], OriginAuthor, [3]int{0xffff, 0, 0}, decls[i].Order)
			}

		}
	}

	// inherit, initial, unset and revert.
	var inherits []propID
	// widen gives id the value that a keyword stands for, and reports whether
	// it has a declaration still.
	widen := func(id propID, wide wideKeyword) bool {
		initial, inherited := initialDecls[id]
		switch {
		case wide == wideInitial && inherited:
			wins[id].val, wins[id].parsed = initials[id], initial
			return true
		case wide == wideInherit && !inherited:
			inherits = append(inherits, id)
		}
		mask[id>>6] &^= uint64(1) << (id & 63) // it has that value already
		return false
	}
	for word := range mask {
		for left := mask[word]; left != 0; left &= left - 1 {
			id := propID(word<<6 + bits.TrailingZeros64(left))
			if wins[id].parsed.wide == wideRevert { // as if the page had no rules for it
				wins[id] = winner{}
				mask[word] &^= uint64(1) << (id & 63)
				for _, r := range matched {
					for i := range r.Decls {
						if d := &r.Decls[i]; r.Origin == OriginUA && propByName[d.Prop] == id {
							consider(d, r.Origin, r.Spec, r.base+d.Order)
						}
					}
				}
				if mask[word]&(uint64(1)<<(id&63)) == 0 {
					continue
				}
			}
			if wide := wins[id].parsed.wide; wide != notWide {
				widen(id, wide)
			}
		}
	}

	// Inherit and override CSS custom properties (--*).
	var typed bool // one of them is registered with a type
	var lost map[string]bool
	ownVars := func() (map[string]string, []string) {
		own := make(map[string]string, len(customWins))
		var inherit []string
		for prop, w := range customWins {
			switch w.parsed.wide {
			case notWide:
				if own[prop] = strings.TrimSpace(w.val); own[prop] == "" {
					own[prop] = " " // empty, which isn't the same as not there
				}
			case wideInitial:
				own[prop] = parent.Vars.registered(prop).Initial // if none, var() takes its fallback
			case wideInherit:
				inherit = append(inherit, prop)
			}
			typed = typed || parent.Vars.registered(prop).typed()
			if lost[prop] {
				own[prop] = ""
			}
		}
		return own, inherit
	}
	if len(customWins) > 0 {
		own, inherit := ownVars()
		st.Vars = parent.Vars.declare(own, inherit, nil)
	}
	isRoot := n.Parent != nil && n.Parent.Type == dom.TypeDocument
	// loops reports whether the property id needs the registered property name,
	// whose value here is in a unit that depends on id.
	var loops func(id propID, name string) bool
	depth := 0
	loops = func(id propID, name string) bool {
		w, own := customWins[name]
		if !own || !typed {
			return false
		}
		if !parent.Vars.registered(name).typed() { // it may be by way of others
			if depth > 8 || !strings.Contains(w.val, "var(") {
				return false
			}
			found := false
			depth++
			substVars(w.val, 0, func(of string, _ int) string {
				found = loops(id, of) || found
				return " "
			})
			if depth--; !found {
				return false
			}
		} else if !unitLoop(id, st.Vars.Get(name), isRoot) {
			return false
		}
		if lost == nil {
			lost = map[string]bool{}
		}
		lost[name] = true
		return true
	}

	// A declaration whose variables have no value is as good as unset (CSS
	// Variables 3.1), and one can turn out to be a keyword.
	for word := range mask {
		for left := mask[word]; left != 0; left &= left - 1 {
			id := propID(word<<6 + bits.TrailingZeros64(left))
			w := &wins[id]
			if !w.parsed.hasVar {
				continue
			}
			if w.parsed.room && w.parsed.whole == "" {
				w.val = on.roomToPx(w.val, around)
			}
			if !strings.Contains(w.val, "var(") && w.parsed.whole == "" {
				continue
			}
			looped := false
			v, ok := substVars(w.val, 0, func(name string, depth int) string {
				looped = typed && loops(id, name) || looped
				return resolveVars(st.Vars.Get(name), st.Vars, depth)
			})
			ok = ok && !looped
			v = on.roomToPx(v, around)
			if !ok || strings.TrimSpace(v) == "" {
				widen(id, wideUnset)
			} else if wide := parseWide(v); wide != notWide {
				widen(id, wide)
			} else if w.parsed.whole != "" {
				if rootFont != RootFontSize {
					v = remToPx(v, rootFont)
				}
				v = on.toPx(v)
				if d := partOf(w.parsed.whole, v, id); d != nil {
					w.val, w.parsed = d.Value, d.parsed
				} else {
					widen(id, wideUnset)
				}
			} else {
				w.val = v
			}
		}
	}

	has := func(id propID) bool { return (mask[id>>6] & (uint64(1) << (id & 63))) != 0 }
	// Whose font and line height lengths are counted in: those of the parent
	// until the ones here are known.
	font, line := parent, parent
	expand := func(v string) string {
		v = on.roomToPx(resolveVars(v, st.Vars, 0), around)
		if hasFontUnit(v) {
			v = units.toPx(v, font, line, n.Parent != nil && n.Parent.Type == dom.TypeDocument)
			st.ByFont = true
		}
		if rootFont != RootFontSize {
			v = remToPx(v, rootFont)
		}
		return on.toPx(v)
	}
	strVal := func(id propID) string {
		w := &wins[id]
		if w.parsed.hasVar {
			return bgPart(id, plainMath(propNames[id], expand(w.val)))
		}
		return w.val
	}
	lenVal := func(id propID) (l Length, ok bool) {
		w := wins[id]
		if !w.parsed.hasVar {
			l, ok = w.parsed.lenVal, w.parsed.lenOK
		} else {
			l, ok = parseLen(sideOf(id, expand(w.val)))
		}
		if l.Unit == UnitCalc {
			switch id {
			case propWidth, propHeight, propMinWidth, propMaxWidth, propMinHeight, propMaxHeight,
				propPaddingTop, propPaddingRight, propPaddingBottom, propPaddingLeft:
				l.Floor = true
			}
		}
		return l, ok
	}
	if has(propZoom) {
		st.ownZoom = parseZoom(expand(wins[propZoom].val), parent.FontSize/parent.Zoomed())
	} else if slices.Contains(inherits, propZoom) {
		st.ownZoom = parent.ownZoom
	}
	z := st.ownZoom
	if n.NS == "svg" && n.Tag != "svg" && z <= 0 { // the drawing that it is in grows as a whole
		z = 1 / parent.Zoomed()
	}
	if z > 0 && z != 1 {
		st.zoom(z)
		parent = parent.zoomedBy(z)
		font, line = parent, parent
	}
	zoomed := st.Zoomed()
	if zoomed != 1 {
		for word := range mask {
			for left := mask[word]; left != 0; left &= left - 1 {
				id := propID(word<<6 + bits.TrailingZeros64(left))
				on.zoomWinner(id, &wins[id], zoomed)
			}
		}
	}
	// Resolve CSS color-scheme before evaluating colors so light-dark() and
	// dark CanvasText defaults match Chromium/Blink.
	if has(propColorScheme) {
		st.ColorScheme = strings.ToLower(strings.TrimSpace(strVal(propColorScheme)))
	}
	st.UsedDarkScheme = resolveUsedDarkScheme(st.ColorScheme, dark)
	if st.Darkened = false; on.ForceDark {
		st.UsedDarkScheme, st.Darkened = darkened(st.ColorScheme, dark)
	}
	// Only the page's own scheme changes the colour that text starts with: below
	// the root it is inherited, as in Chromium.
	if !st.on.forces() && st.UsedDarkScheme != parent.UsedDarkScheme && (n.Tag == "html" || n.Parent == nil) {
		black := color.NRGBA{A: 255}
		white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		if st.UsedDarkScheme && st.Color == black {
			st.Color = white
		} else if !st.UsedDarkScheme && st.Color == white {
			st.Color = black
		}
	}

	st.force(n, pseudoElem, parent, func(id propID) (string, bool, bool) {
		if !has(id) {
			return "", false, false
		}
		rank := int(wins[id].key >> 60)
		return resolveVars(wins[id].val, st.Vars, 0), rank == OriginUA.rank(false) || rank == OriginUA.rank(true), true
	}, func(id propID, v string) {
		key := wins[id].key
		if !has(id) {
			key = uint64(OriginUA.rank(false)) << 60 // not the page's
		}
		wins[id] = winner{val: v, key: key, parsed: preparseDecl(propNames[id], v)}
		mask[id>>6] |= uint64(1) << (id & 63)
	})
	colVal := func(id propID) (color.NRGBA, bool, bool) {
		w := wins[id]
		if !w.parsed.hasVar {
			return w.parsed.colVal, w.parsed.colCurrent, w.parsed.colOK
		}
		return parsePlainColor(bgPart(id, plainMath("", resolveVars(w.val, st.Vars, 0))), st.UsedDarkScheme, st.Color)
	}

	if has(propDirection) {
		st.RTL = strings.EqualFold(strings.TrimSpace(strVal(propDirection)), "rtl")
	}
	if has(propUnicodeBidi) {
		st.Bidi = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(strVal(propUnicodeBidi))), "-webkit-")
	}
	if st.RTL {
		for _, side := range [...][2]propID{{propMarginLeft, propMarginRight}, {propPaddingLeft, propPaddingRight}, {propLeft, propRight},
			{propBorderLeftWidth, propBorderRightWidth}, {propBorderLeftStyle, propBorderRightStyle}, {propBorderLeftColor, propBorderRightColor},
			{propRadiusTL, propRadiusTR}, {propRadiusBL, propRadiusBR},
			{propScrollMarginLeft, propScrollMarginRight}, {propScrollPadLeft, propScrollPadRight}} {
			others.turn(&wins, &mask, side[0], side[1])
		}
	}
	if has(propFontSize) {
		st.FontSize = on.fontSize(strVal(propFontSize), parent.FontSize)
		if st.FontSize < 0 {
			st.FontSize = 0
		}
	}
	if has(propFontFamily) || has(propFontSize) {
		st.genericSize(has(propFontFamily), has(propFontSize), func() (string, string) {
			family, size := "", ""
			if has(propFontFamily) {
				family = strVal(propFontFamily)
			}
			if has(propFontSize) {
				size = strVal(propFontSize)
			}
			return family, size
		}, parent)
	}
	if on != nil && on.MinText > 0 && st.FontSize > 0 && st.FontSize < float64(on.MinText) {
		st.FontSize = float64(on.MinText)
	}
	if has(propFontWeight) {
		st.FontWeight = resolveWeight(strVal(propFontWeight), parent.FontWeight)
	}
	if has(propFontStyle) {
		w := wins[propFontStyle]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.FontStyle = w.parsed.strVal
		} else {
			st.FontStyle = slantOf(strVal(propFontStyle))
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
	font = st
	if has(propLineHeight) {
		st.LineHeight = parseLineHeight(strVal(propLineHeight), st.FontSize)
	}
	line = st
	if has(propColor) {
		if c, current, ok := colVal(propColor); ok && !current {
			st.Color = c
			sh := st.shade(strVal(propColor))
			if delete(st.Shades, propColor); sh != nil {
				st.Shades = map[propID]*shade{propColor: sh}
			}
		} else if parent.bodyColor != nil && strVal(propColor) == "-internal-quirk-inherit" {
			st.Color = *parent.bodyColor
			st.Shades = nil
		}
	}
	if typed { // now that what their values depend on is known
		own, inherit := ownVars()
		st.Vars = parent.Vars.declare(own, inherit, func(_ string, p Property, val string) string {
			return p.compute(val, st, func(v string) string {
				v = on.roomToPx(v, around)
				if hasFontUnit(v) {
					v = units.toPx(v, st, st, isRoot)
					st.ByFont = true
				}
				if rootFont != RootFontSize && !isRoot {
					v = remToPx(v, rootFont)
				} else if isRoot {
					v = remToPx(v, st.FontSize)
				}
				return on.toPx(v)
			})
		})
	}
	if n.Tag == "body" && pseudoElem == "" && n.Quirks() {
		st.bodyColor = &st.Color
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
		} else if f, ok := plainNumber(strVal(propOpacity)); ok {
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
		if pseudoElem == "" {
			st.Display = ownDisplay(n, st.Display)
		}
		st.Display, st.FlowRoot = strings.CutPrefix(st.Display, "flow-root")
		if st.Display = strings.TrimSpace(st.Display); st.Display == "" {
			st.Display = "block"
		}
		if st.OldBox = strings.HasPrefix(st.Display, "-webkit-"); st.OldBox {
			down := has(propOldOrient) && (isOldWord(strVal(propOldOrient), "vertical") || isOldWord(strVal(propOldOrient), "block-axis"))
			if down && has(propLineClamp) {
				st.LineClamp, _ = strconv.Atoi(strings.TrimSpace(strVal(propLineClamp)))
			}
			inline := ""
			if st.Display == "-webkit-inline-box" {
				inline = "inline-"
			}
			if st.Display = inline + "flex"; st.LineClamp > 0 {
				st.Display, st.OldBox = inline+"block", false
			}
		}
	}
	if has(propTextOverflow) {
		st.TextOverflow = "clip"
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(strVal(propTextOverflow))), "ellipsis") {
			st.TextOverflow = "ellipsis"
		}
	}
	if has(propLetterSpacing) {
		if l, ok := parseLen(strVal(propLetterSpacing)); ok && l.Unit != UnitAuto {
			st.LetterSpacing, _ = Resolve(l, st.FontSize, st.FontSize)
		} else {
			st.LetterSpacing = 0 // normal
		}
	}
	if has(propTextTransform) {
		st.TextTransform = ""
		for _, v := range strings.Fields(strings.ToLower(strVal(propTextTransform))) {
			if v == "uppercase" || v == "lowercase" || v == "capitalize" {
				st.TextTransform = v
			}
		}
	}
	if has(propListStyleType) {
		st.ListType = listType(strVal(propListStyleType))
	}
	if has(propTextIndent) {
		l, ok := lenVal(propTextIndent)
		hangs, each := false, false
		if !ok {
			for _, w := range tokenize(strVal(propTextIndent)) {
				switch strings.ToLower(w) {
				case "hanging":
					hangs = true
				case "each-line":
					each = true
				default:
					l, ok = parseLen(w)
				}
			}
		}
		if ok && l.Unit != UnitAuto && !l.ByContent() {
			st.IndentHangs, st.IndentEach = hangs, each
			if !l.OfRoom() { // it is inherited as it is here
				px, _ := Resolve(l, st.FontSize, 0)
				l = Length{Unit: UnitPx, Value: px}
			}
			st.TextIndent = l
		}
	}
	if has(propTextWrapStyle) {
		switch v := strings.ToLower(strings.TrimSpace(strVal(propTextWrapStyle))); v {
		case "auto", "balance", "pretty", "stable":
			st.TextWrap = v
		}
	}
	if has(propContainerType) {
		v := strings.ToLower(strings.TrimSpace(strVal(propContainerType)))
		if v == "inline-size" || v == "size" {
			st.ContainerType = v
		}
		st.ContainerKinds = v
	}
	st.computeContain(has, strVal)
	if has(propContainerName) {
		if v := strings.TrimSpace(strVal(propContainerName)); !strings.EqualFold(v, "none") {
			st.ContainerName = v
		}
	}
	if has(propObjectPosition) {
		st.ObjectPosition = strings.TrimSpace(strVal(propObjectPosition))
	}
	if has(propWordSpacing) {
		st.WordSpacing = 0
		if l, ok := parseLen(strVal(propWordSpacing)); ok && l.Unit != UnitAuto {
			st.WordSpacing, _ = Resolve(l, st.FontSize, st.FontSize)
		}
	}
	if has(propFontVariantCaps) {
		st.SmallCaps = ""
		if v := strings.ToLower(strings.TrimSpace(strVal(propFontVariantCaps))); v == "small-caps" || v == "all-small-caps" {
			st.SmallCaps = v
		}
	}
	if has(propFontNumeric) {
		if v, ok := fontWords(strVal(propFontNumeric), numericTags); ok {
			st.FontNumeric = v
		}
	}
	if has(propFontLigatures) {
		if v, ok := fontWords(strVal(propFontLigatures), ligatureTags); ok {
			st.FontLigatures = v
		}
	}
	if has(propFontFeatures) {
		if v, ok := fontFeatures(strVal(propFontFeatures)); ok {
			st.FontFeatures = v
		}
	}
	if has(propFontAxes) {
		if v, ok := axesOf(strVal(propFontAxes)); ok {
			st.FontAxes.Settings = v
		}
	}
	if has(propFontOptical) {
		st.FontAxes.Plain = strings.EqualFold(strings.TrimSpace(strVal(propFontOptical)), "none")
	}
	if has(propFontWide) {
		if v, ok := fontWide(strVal(propFontWide)); ok {
			st.FontAxes.Wide = v - 100
		}
	}
	if has(propTextBox) {
		st.TrimOver, st.TrimUnder = textBox(strVal(propTextBox))
	}
	if has(propTabSize) {
		v := strings.TrimSpace(strVal(propTabSize))
		if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 {
			st.TabSize = Length{Value: n, Unit: UnitNumber}
		} else if l, ok := parseLen(v); ok && l.Unit != UnitAuto && l.Unit != UnitPercent {
			if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
				st.TabSize = Length{Value: px, Unit: UnitPx}
			}
		}
	}
	if has(propListStyleImage) {
		st.ListPic = nil
		for _, w := range tokenize(strVal(propListStyleImage)) {
			if strings.HasSuffix(w, ")") && !strings.HasPrefix(strings.ToLower(w), "symbols(") {
				st.ListPic = imageLayers(w, st.UsedDarkScheme, on)
			}
		}
	}
	if has(propListStylePosition) {
		st.ListInside = slices.Contains(strings.Fields(strings.ToLower(strVal(propListStylePosition))), "inside")
	}
	if has(propLineBreak) {
		if st.LineBreak = strings.ToLower(strings.TrimSpace(strVal(propLineBreak))); st.LineBreak == "auto" {
			st.LineBreak = ""
		}
	}
	if has(propWordBreak) {
		switch v := strings.ToLower(strings.TrimSpace(strVal(propWordBreak))); v {
		case "break-all", "keep-all", "normal", "break-word":
			st.WordBreak = v
		}
	}
	if has(propOverflowWrap) {
		switch v := strings.ToLower(strings.TrimSpace(strVal(propOverflowWrap))); v {
		case "break-word", "anywhere", "normal":
			st.OverflowWrap = v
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
	if has(propIsolation) {
		st.Isolate = strings.EqualFold(strings.TrimSpace(strVal(propIsolation)), "isolate")
		st.Isolated = st.Isolate
	}
	if has(propViewTransition) && !strings.EqualFold(or(strings.TrimSpace(strVal(propViewTransition)), "none"), "none") {
		st.Isolated = true
	}
	st.Motion, st.Lines = computeMotion(has, strVal), computeLines(has, strVal)
	if has(propWillChange) {
		st.WillChange = strings.ToLower(strVal(propWillChange))
		st.Isolated = st.Isolated || Stacks(st.WillChange)
	}
	if has(propBlendMode) {
		if v := strings.ToLower(strings.TrimSpace(strVal(propBlendMode))); blendModes[v] {
			st.Blend, st.Isolated = v, true
		}
	}
	if has(propZIndex) {
		w := wins[propZIndex]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.ZIndex = int(max(math.MinInt32, min(w.parsed.numVal, math.MaxInt32)))
			st.HasZIndex = true
		} else if zi, ok := plainNumber(strVal(propZIndex)); ok {
			st.ZIndex = int(max(math.MinInt32, min(math.Round(zi), math.MaxInt32)))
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
	if st.RTL && (st.FlexDirection == "row" || st.FlexDirection == "row-reverse") {
		// A row that goes the other way is the same as one turned round.
		st.rowTurned = true
		if st.FlexDirection == "row" {
			st.FlexDirection = "row-reverse"
		} else {
			st.FlexDirection = "row"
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
	if has(propAlignContent) {
		if a := normalizeJustify(strVal(propAlignContent)); a != "" {
			st.AlignContent = a
			st.AlignUnsafe = strings.HasPrefix(strings.ToLower(strings.TrimSpace(strVal(propAlignContent))), "unsafe")
		}
	}
	if has(propGridAutoFlow) {
		if f := normalizeAutoFlow(strVal(propGridAutoFlow)); f != "" {
			st.GridAutoFlow = f
		}
	}
	if has(propGridAutoCols) {
		st.GridAutoCols = strings.TrimSpace(strVal(propGridAutoCols))
	}
	if has(propGridAutoRows) {
		st.GridAutoRows = strings.TrimSpace(strVal(propGridAutoRows))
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
		} else if a := normalizeAcross(strVal(propJustifyItems)); a != "" {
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
			} else if a := normalizeAcross(v); a != "" {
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
			} else if f, ok := plainNumber(low); ok && f >= 0 {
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
			} else if f, ok := plainNumber(low); ok && f >= 0 {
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
		} else if ord, ok := plainNumber(strVal(propOrder)); ok {
			st.Order = int(math.Round(ord))
		}
	}
	if st.OldBox {
		st.oldBox(func(id propID) string {
			if !has(id) {
				return ""
			}
			return strVal(id)
		})
	}
	if parent != nil && parent.OldBox {
		grow := 0.0
		if has(propOldFlex) {
			grow, _ = plainNumber(strVal(propOldFlex))
		}
		st.FlexGrow, st.FlexShrink, st.FlexBasis = max(0, grow), max(0, grow), Length{}
		if st.Order = 0; has(propOldOrder) {
			if n, ok := plainNumber(strVal(propOldOrder)); ok {
				st.Order = int(max(1, min(n, math.MaxInt32))) - 1
			}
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
	if has(propTableLayout) {
		st.TableLayout = ""
		if strings.EqualFold(strings.TrimSpace(strVal(propTableLayout)), "fixed") {
			st.TableLayout = "fixed"
		}
	}
	if has(propBorderCollapse) {
		st.BorderCollapse = strings.EqualFold(strings.TrimSpace(strVal(propBorderCollapse)), "collapse")
	}
	if has(propEmptyCells) {
		st.HideEmpty = strings.EqualFold(strings.TrimSpace(strVal(propEmptyCells)), "hide")
	}
	if has(propCaptionSide) {
		st.CaptionBottom = strings.EqualFold(strings.TrimSpace(strVal(propCaptionSide)), "bottom")
	}
	if has(propBorderSpacing) {
		if f := tokenize(strVal(propBorderSpacing)); len(f) == 1 || len(f) == 2 {
			a, aok := parseLen(f[0])
			b, bok := parseLen(f[len(f)-1])
			x, xok := Resolve(a, st.FontSize, 0)
			y, yok := Resolve(b, st.FontSize, 0)
			if aok && bok && xok && yok && x >= 0 && y >= 0 {
				st.BorderSpacing = [2]float64{x, y}
			}
		}
	}
	for id := propFill; id <= propFillRule; id++ {
		if has(id) {
			v := strVal(id)
			if l, ok := parseLen(strings.ToLower(v)); ok && l.Unit == UnitCalc && !strings.Contains(v, "%") {
				px, _ := Resolve(l, st.FontSize, 0)
				v = cssNumber(px) + "px"
			}
			st.setSVG(id, v)
		}
	}
	if has(propUserSelect) {
		switch v := strings.ToLower(strings.TrimSpace(strVal(propUserSelect))); v {
		case "auto", "text", "none", "contain", "all":
			st.UserSelect = v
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
			case "none", "auto", "visible", "fill", "all", "stroke", "painted", "visiblepainted", "visiblefill", "visiblestroke", "bounding-box":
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
	if has(propTranslate) || has(propRotate) || has(propScale) {
		own := [3]string{}
		if st.own != nil { // inherited
			own = *st.own
		}
		for i, id := range [3]propID{propTranslate, propRotate, propScale} {
			if has(id) {
				own[i] = strVal(id)
			}
		}
		st.setMoves(&own, st.Transform)
	}
	st.OwnLayer = has(propWillChange) && lifts(strVal(propWillChange)) || strings.Contains(st.Transform, "3d(") || strings.Contains(strings.ToLower(st.Transform), "translatez(")
	if has(propPerspective) || has(propTransformStyle) || has(propBackface) {
		var sp Space
		if st.Space != nil {
			sp = *st.Space
		}
		word := func(id propID) string { return strings.ToLower(strings.TrimSpace(strVal(id))) }
		if has(propPerspective) {
			sp.Eye = 0
			if l, ok := parseLen(word(propPerspective)); ok {
				if d, ok := Resolve(l, st.FontSize, 0); ok && d >= 0 && l.Unit != UnitAuto {
					sp.Eye = max(1, d)
				}
			}
		}
		if has(propPerspectiveOrigin) {
			sp.EyeAt = word(propPerspectiveOrigin)
		}
		if has(propTransformStyle) {
			sp.Deep = word(propTransformStyle) == "preserve-3d"
		}
		if has(propBackface) {
			sp.BackHidden = word(propBackface) == "hidden"
		}
		if st.Space = nil; sp != (Space{}) {
			st.Space = &sp
			st.Isolated = st.Isolated || sp.Eye > 0 || sp.Deep
		}
	}
	if has(propTransformOrigin) {
		st.TransformOrigin = strings.TrimSpace(strVal(propTransformOrigin))
	}
	if has(propGap) {
		fields := topFields(strVal(propGap))
		for i, field := range fields[:min(len(fields), 2)] {
			if g, ok := st.parseGap(field); ok {
				st.ColGap, st.HasColGap = g, true
				if i == 0 {
					st.RowGap, st.HasRowGap = g, true
				}
			} else if strings.EqualFold(field, "normal") {
				st.ColGap, st.HasColGap = Gap{}, false
			}
		}
	}
	if has(propRowGap) {
		if g, ok := st.parseGap(strVal(propRowGap)); ok {
			st.RowGap, st.HasRowGap = g, true
		}
	}
	if has(propColumnGap) {
		if g, ok := st.parseGap(strVal(propColumnGap)); ok {
			st.ColGap, st.HasColGap = g, true
		}
	}
	if has(propColumnCount) {
		for _, v := range strings.Fields(strVal(propColumnCount)) {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				st.ColumnCount = min(n, 1000)
			}
		}
	}
	if has(propColumnWidth) {
		for _, v := range tokenize(strVal(propColumnWidth)) {
			if _, err := strconv.Atoi(v); err == nil {
				continue // that is their number
			}
			if l, ok := parseLen(v); ok && l.Unit != UnitAuto && l.Unit != UnitPercent {
				if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
					st.ColumnWidth = max(px, 1)
				}
			}
		}
	}
	if has(propColumnRuleStyle) {
		rule := &st.ColumnRule
		rule.Style = strings.ToLower(ofLine("column-rule-style", strVal(propColumnRuleStyle)))
		rule.Width, rule.Color = 3*zoomed, st.Color
		if has(propColumnRuleWidth) {
			switch v := strings.ToLower(ofLine("column-rule-width", strVal(propColumnRuleWidth))); v {
			case "thin":
				rule.Width = 1
			case "thick":
				rule.Width = 5
			default:
				if l, ok := parseLen(v); ok {
					if px, ok := Resolve(l, st.FontSize, 0); ok && px >= 0 {
						rule.Width = px
					}
				}
			}
		}
		if has(propColumnRuleColor) {
			if c, current, ok := parsePlainColor(ofLine("column-rule-color", strVal(propColumnRuleColor)), st.UsedDarkScheme, st.Color); ok && !current {
				rule.Color = c
			}
		}
		if rule.Style == "none" || rule.Style == "hidden" || rule.Style == "initial" || rule.Width == 0 {
			*rule = ColumnRule{}
		}
	}
	if has(propColumnSpan) {
		st.ColumnSpan = strings.EqualFold(strings.TrimSpace(strVal(propColumnSpan)), "all")
	}
	if has(propBreakInside) {
		v := strings.ToLower(strings.TrimSpace(strVal(propBreakInside)))
		st.Unbroken = v == "avoid" || v == "avoid-column"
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
	for i := range st.CornerShape {
		if id := propCornerTL + propID(i); has(id) {
			if k, ok := cornerShape(strVal(id)); ok {
				st.CornerShape[i] = k - 1
			}
		}
	}
	var corners, tall [4]Length
	uneven := false
	for i, id := range [4]propID{propRadiusTL, propRadiusTR, propRadiusBR, propRadiusBL} {
		if !has(id) {
			continue
		}
		w := wins[id]
		if !w.parsed.hasVar {
			corners[i], tall[i] = w.parsed.lenVal, w.parsed.lenVal
			if two := tokenize(w.val); len(two) > 1 {
				tall[i], _ = parseLen(two[1])
			}
		} else if each := cornersOf(strVal(id)); each != nil {
			corners[i], _ = parseLen(each[i][0])
			tall[i], _ = parseLen(each[i][1])
		}
		uneven = uneven || corners[i] != tall[i]
	}
	st.setCorners(corners)
	if uneven {
		st.CornerTall, st.HasCornerTall = tall, true
	}
	for i, id := range [2]propID{propOverflowX, propOverflowY} {
		if !has(id) {
			continue
		}
		f := strings.Fields(strings.ToLower(strVal(id))) // both, if they are one variable
		if len(f) == 0 {
			continue
		}
		v := f[min(i, len(f)-1)]
		switch v {
		case "visible", "hidden", "clip", "scroll", "auto":
		case "overlay":
			v = "auto"
		default:
			continue
		}
		if i == 0 {
			st.OverflowX = v
		} else {
			st.OverflowY = v
		}
	}
	if has(propAspectRatio) {
		w := wins[propAspectRatio]
		if !w.parsed.hasVar && w.parsed.numOK {
			st.AspectRatio = w.parsed.numVal
		} else {
			text, auto := cutAuto(strVal(propAspectRatio))
			if r, ok := parseAspectRatio(text); ok {
				st.AspectRatio, st.AspectAuto = r, auto
			}
		}
	}
	if has(propContent) {
		raw := strings.TrimSpace(strVal(propContent))
		low := strings.ToLower(raw)
		if low != "" && low != "none" && low != "normal" {
			if parts, ok := contentParts(raw); ok {
				st.HasContent = true
				if len(parts) == 1 && parts[0].Kind == ContentText {
					st.Content = parts[0].Text
				} else {
					st.ContentParts, st.ContentPics = parts, st.contentPics(parts, on)
				}
			}
		}
	}
	if has(propCounterReset) || has(propCounterIncrement) || has(propCounterSet) {
		c := &Counters{}
		if has(propCounterReset) {
			c.Reset = counterOps(strVal(propCounterReset), 0)
		}
		if has(propCounterIncrement) {
			c.Add = counterOps(strVal(propCounterIncrement), 1)
		}
		if has(propCounterSet) {
			c.Set = counterOps(strVal(propCounterSet), 0)
		}
		if len(c.Reset)+len(c.Add)+len(c.Set) > 0 {
			st.Counters = c
		}
	}
	if has(propQuotes) {
		st.Quotes = quoteMarks(strVal(propQuotes))
	}
	if has(propResize) {
		st.Resize = strVal(propResize)
	}
	if has(propCaretColor) {
		st.Caret, st.HasCaret = color.NRGBA{}, false
		if c, current, ok := parsePlainColor(strVal(propCaretColor), st.UsedDarkScheme, st.Color); ok && !current {
			st.Caret, st.HasCaret = c, true
		}
	}
	if has(propAccentColor) {
		st.Accent = color.NRGBA{}
		if c, current, ok := parsePlainColor(strVal(propAccentColor), st.UsedDarkScheme, st.Color); current {
			st.Accent = st.Color
		} else if ok {
			st.Accent = c
		}
	}
	if has(propFieldSizing) {
		st.FieldByText = strings.EqualFold(strings.TrimSpace(strVal(propFieldSizing)), "content")
	}
	if has(propAppearance) {
		st.Appearance = strings.ToLower(strings.TrimSpace(strVal(propAppearance)))
	}
	for _, id := range styling { // as Chromium's HasAuthorBackground and HasAuthorBorder
		if rank := wins[id].key >> 60; has(id) && rank != 1 && rank != 5 {
			st.Restyled = true
			break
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
			case "cover", "contain", "fill", "none", "scale-down":
				st.ObjectFit = f
			}
		}
	}
	pictures := func(id propID) func() []BGLayer {
		return func() []BGLayer {
			if w := &wins[id]; !w.parsed.hasVar {
				return slices.Clone(w.parsed.layers) // each gets its own Img
			}
			return imageLayers(strVal(id), st.UsedDarkScheme, on)
		}
	}
	if has(propBorderImageSource) {
		st.Frame = st.borderImage(has, func(id propID) string {
			v := strVal(id)
			if w := &wins[id]; w.parsed.hasVar {
				if i := slices.Index(borderImageIDs[:], id); strings.Contains(v, " ") && i >= 0 && !strings.Contains(w.val, "gradient(") {
					return borderImageParts(v)[i]
				}
			}
			return v
		})
	}
	st.BG = layersOf(st.BG, bgIDs, has, strVal, pictures(propBackgroundImage))
	st.Masks = layersOf(st.Masks, maskIDs, has, strVal, pictures(propMaskImage))
	if has(propMaskComposite) {
		op, _, _ := strings.Cut(strings.ToLower(strVal(propMaskComposite)), ",")
		st.MaskOp = strings.TrimSpace(op)
	}
	if has(propOverflowAnchor) {
		st.NoAnchor = strings.EqualFold(strings.TrimSpace(strVal(propOverflowAnchor)), "none")
	}
	if has(propOverscroll) {
		f := strings.Fields(strings.ToLower(strVal(propOverscroll)))
		st.KeepScroll = len(f) > 0 && (f[len(f)-1] == "contain" || f[len(f)-1] == "none")
	}
	st.setSnap(has, strVal)
	if has(propTextFill) {
		if c, current, ok := parsePlainColor(strVal(propTextFill), st.UsedDarkScheme, st.Color); ok {
			st.TextFill, st.HasFill = c, !current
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
		st.BoxShadows = st.shadows(shadows)
	}
	if has(propTextShadow) {
		st.TextShadows = st.shadows(parseBoxShadows(strVal(propTextShadow), st.FontSize))
	}
	if has(propFilter) {
		st.Filters = parseFilters(strVal(propFilter), st)
	}
	if has(propBackdropFilter) {
		st.Backdrop = parseFilters(strVal(propBackdropFilter), st)
	}
	if has(propOutlineWidth) || has(propOutlineStyle) {
		width := "medium"
		if has(propOutlineWidth) {
			width, _, _ = outlineParts(strVal(propOutlineWidth))
		}
		st.Outline.Width = on.borderWidth(width, st.FontSize)
		if width == "medium" && zoomed != 1 {
			st.Outline.Width = on.wholeWidth(3 * zoomed)
		}
		st.Outline.Style = "none"
		if has(propOutlineStyle) {
			_, st.Outline.Style, _ = outlineParts(strVal(propOutlineStyle))
		}
		st.Outline.Color = st.Color
	}
	if has(propOutlineColor) {
		_, _, v := outlineParts(strVal(propOutlineColor))
		if strings.EqualFold(v, "-webkit-focus-ring-color") {
			st.Outline.Color = focusRing
		} else if c, current, ok := ParseColor(v); ok && !current {
			st.Outline.Color, st.Outline.Clear = c, c.A == 0
		}
	}
	if has(propTextDecoration) {
		st.Decoration.Lines = decorationLines(strVal(propTextDecoration))
	}
	st.Decoration.Thick = Length{Unit: UnitAuto}
	if st.Decoration.Lines != 0 {
		if has(propDecorationStyle) {
			if st.Decoration.Style = strings.ToLower(strings.TrimSpace(strVal(propDecorationStyle))); st.Decoration.Style == "solid" {
				st.Decoration.Style = ""
			}
		}
		if has(propDecorationColor) {
			if c, current, ok := parsePlainColor(strVal(propDecorationColor), st.UsedDarkScheme, st.Color); ok && !current {
				st.Decoration.Color, st.Decoration.HasColor = c, true
			}
		}
		if has(propDecorationThickness) {
			if l, ok := parseLen(strVal(propDecorationThickness)); ok {
				st.Decoration.Thick = l
			}
		}
	}
	if has(propUnderlineOffset) {
		if l, ok := parseLen(strVal(propUnderlineOffset)); ok {
			st.UnderlineOffset = l
		}
	}
	if has(propSkipInk) {
		st.InkThrough = strings.EqualFold(strings.TrimSpace(strVal(propSkipInk)), "none")
	}
	if has(propClip) && (st.Position == "absolute" || st.Position == "fixed") {
		st.Clip = parseClip(strVal(propClip))
	}
	if has(propClipPath) {
		if c := parseClipPath(strVal(propClipPath)); c != nil {
			st.Clip = c
		}
	}
	if st.Clip != nil {
		st.Isolated = true
	}
	if has(propOutlineOffset) {
		if l, ok := parseLen(strVal(propOutlineOffset)); ok {
			px, _ := Resolve(l, st.FontSize, 0)
			if st.Outline.Offset = math.Trunc(px); px != 0 && math.Abs(px) < 1 {
				st.Outline.Offset = math.Copysign(1, px)
			}
		}
	}
	if has(propShapeOutside) {
		if st.ShapeOutside = strings.TrimSpace(strVal(propShapeOutside)); strings.EqualFold(st.ShapeOutside, "none") {
			st.ShapeOutside = ""
		}
	}
	if has(propShapeMargin) {
		if l, ok := parseLen(strVal(propShapeMargin)); ok {
			st.ShapeMargin = l
		}
	}
	if has(propBaselineSource) {
		if v := strings.ToLower(strings.TrimSpace(strVal(propBaselineSource))); v == "first" || v == "last" {
			st.BaselineSource = v
		}
	}
	if has(propBoxDecorationBreak) {
		st.Cloned = strings.EqualFold(strings.TrimSpace(strVal(propBoxDecorationBreak)), "clone")
	}
	st.computeEmphasis(has, strVal)
	st.computeTextStroke(has, strVal)
	for _, id := range anchorProps {
		if has(id) {
			val := wins[id].val
			if wins[id].parsed.hasVar {
				val = expand(val)
			}
			if st.Anchor != nil || id != propJustifySelf && id != propAlignSelf || strings.HasSuffix(strings.ToLower(val), "anchor-center") {
				st.setAnchor(id, val, st.tries)
			}
		}
	}
	if has(propCursor) {
		if st.Cursor = cursorWord(strVal(propCursor)); st.Cursor == "auto" {
			st.Cursor = ""
		}
	}
	if has(propTextAlignLast) {
		if st.AlignLast = strings.ToLower(strings.TrimSpace(strVal(propTextAlignLast))); st.AlignLast == "auto" {
			st.AlignLast = ""
		}
	}
	if has(propTextAlign) {
		w := wins[propTextAlign]
		if !w.parsed.hasVar && w.parsed.strVal != "" {
			st.TextAlign = w.parsed.strVal
		} else {
			st.TextAlign = preparseDecl("text-align", strVal(propTextAlign)).strVal
		}
		if st.TextAlign == "-webkit-match-parent" {
			if st.TextAlign = parent.TextAlign; strings.HasPrefix(parent.AlignWord, "-") {
				st.TextAlign = parent.AlignWord
			}
		}
		if st.TextAlign == "-internal-center" { // of a th: only if nothing says how its row is aligned
			if st.TextAlign = "center"; parent.AlignWord != "start" {
				st.TextAlign = or(parent.AlignWord, parent.TextAlign)
			}
		}
		if st.AlignWord = ""; st.TextAlign == "start" || st.TextAlign == "end" || st.TextAlign[0] == '-' {
			st.AlignWord = st.TextAlign
		}
	}
	if n.Tag == "table" && strings.HasPrefix(st.AlignWord, "-") {
		st.AlignWord = "start"
	}
	if to, ok := strings.CutPrefix(st.AlignWord, "-webkit-"); ok {
		st.TextAlign = to
	} else if st.AlignWord != "" {
		if st.TextAlign = "left"; (st.AlignWord == "end") != st.RTL {
			st.TextAlign = "right"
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
			st.WhiteSpace = normalizeWhiteSpace(strVal(propWhiteSpace))
		}
	}
	if has(propSpaces) || has(propWraps) {
		how, wrap := spaceParts(st.WhiteSpace)
		if has(propSpaces) {
			how = strings.ToLower(strings.TrimSpace(strVal(propSpaces)))
		}
		if has(propWraps) {
			wrap = strings.ToLower(strings.TrimSpace(strVal(propWraps)))
		}
		st.WhiteSpace = spaceName(how, wrap)
	}
	if has(propWidth) {
		if l, ok := lenVal(propWidth); ok {
			st.Width = l
		}
	}
	if has(propHeight) {
		if l, ok := lenVal(propHeight); ok && !l.ByContent() {
			st.Height = l
		} else if ok {
			st.HeightFits, st.HeightFills = true, l.Unit == UnitStretch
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
	st.computeBorders(has, strVal, wins[:])
	st.BorderColor = st.Color
	st.carved = 0
	w, _, _ := tableBorder(n)
	own := w != "" // that of a table by its attribute is the text's
	if has(propBorderColor) {
		if c, current, ok := colVal(propBorderColor); ok && !current {
			st.BorderColor, own = c, true
		}
	}
	st.BorderColors = [4]color.NRGBA{st.BorderColor, st.BorderColor, st.BorderColor, st.BorderColor}
	for i, pid := range borderColorProps {
		own := own
		if has(pid) {
			if c, current, ok := colVal(pid); ok {
				if current {
					c = st.Color
				}
				st.BorderColors[i], own = c, own || !current
			}
		}
		switch st.BorderStyles[i] {
		case LineInset, LineOutset, LineRidge, LineGroove:
			if !own { // one that looks carved isn't of the text's color
				st.BorderColors[i] = color.NRGBA{238, 238, 238, 255}
				st.carved |= 1 << i
			}
		}
	}
	if has(propBorderTopColor) {
		st.BorderColor = st.BorderColors[0]
	}
	st.computeShades(func(id propID) string {
		if has(id) {
			return strVal(id)
		}
		if slices.Contains(borderColorProps[:], id) && has(propBorderColor) {
			return strVal(propBorderColor)
		}
		return ""
	})
	for _, id := range inherits {
		inheritProp(st, parent, id)
	}
	st.setOverflow()
	if strings.HasPrefix(st.Display, "table-") && (st.Float == "left" || st.Float == "right" || st.Position == "absolute" || st.Position == "fixed") {
		st.Display = "block" // it isn't in a table
	}
	if lit {
		for id, bit := range map[propID]litSet{propColor: litInk, propBackgroundColor: litBack, propTextDecoration: litLines, propTextShadow: litShadow} {
			if has(id) {
				st.lit |= bit
			}
		}
	}
	return st
}

// cutAuto is an aspect-ratio without the word auto, and whether that was there.
func cutAuto(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if rest, ok := strings.CutPrefix(s, "auto"); ok {
		return rest, true
	}
	return strings.CutSuffix(s, "auto")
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

// tableBorder is the border that a table's border and bordercolor attributes
// give n, the table or a cell in it. The width is "" if they give none.
func tableBorder(n *dom.Node) (width, style, col string) {
	if n.Tag == "tr" {
		return
	}
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.Tag != "table" {
			continue
		}
		if !cur.HasAttr("border") {
			return
		}
		w, err := strconv.Atoi(strings.TrimSpace(cur.Get("border")))
		if err != nil {
			w = 1
		}
		if w <= 0 {
			return
		}
		style, col = "outset", "currentcolor"
		if n != cur {
			w, style = 1, "inset"
		}
		if c := strings.TrimSpace(cur.Get("bordercolor")); c != "" {
			style, col = "solid", c
		}
		return strconv.Itoa(w) + "px", style, col
	}
	return
}

// LineAlign is where a line that isn't full stands: left, right or center.
func (st *Style) LineAlign() string {
	if st.TextAlign != "justify" {
		return st.TextAlign
	}
	if st.RTL {
		return "right"
	}
	return "left"
}

// ColumnRule is the line between columns of text. No width means none.
type ColumnRule struct {
	Width float64
	Style string
	Color color.NRGBA
}

// LastAlign is LineAlign for the last line, and whether that is made full.
func (st *Style) LastAlign() (at string, full bool) {
	left, right := "left", "right"
	if st.RTL {
		left, right = right, left
	}
	switch st.AlignLast {
	case "", "auto":
		return st.LineAlign(), false
	case "start":
		return left, false
	case "end":
		return right, false
	case "justify":
		return left, true
	}
	return st.AlignLast, false
}

// Anonymous is the style of a box that no element has, in one styled parent.
func Anonymous(parent *Style, display string) *Style {
	on := Screen{}
	if parent.on != nil {
		on = *parent.on
	}
	on.Dark, on.ForceDark = parent.UsedDarkScheme, false
	st := computeStyle(&dom.Node{Type: dom.TypeElement}, parent, nil, "anonymous", &on, RootFontSize, nil, nil)
	st.on, st.Darkened = parent.on, parent.Darkened
	st.Display = display
	return st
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
		p := selParser{s: rest}
		v, err := p.str()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

// Parts reports whether a word that is too long for its line is parted, and
// whether it counts as that narrow where the least width of a box is asked for.
func (st *Style) Parts() (parted, narrow bool) {
	narrow = st.OverflowWrap == "anywhere" || st.WordBreak == "break-word" || st.WordBreak == "break-all" || st.LineBreak == "anywhere"
	return narrow || st.OverflowWrap == "break-word", narrow
}

// HasIndent reports whether text-indent moves any line.
func (st *Style) HasIndent() bool {
	return st.TextIndent.Value != 0 || st.TextIndent.Unit == UnitCalc
}

// Ink is the color of the text.
func (st *Style) Ink() color.NRGBA {
	if st.HasFill {
		return st.TextFill
	}
	return st.Color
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
func resolveVars(s string, vars *Vars, depth int) string {
	out, _ := substVars(s, depth, func(name string, depth int) string {
		return resolveVars(spaced(vars.Get(name)), vars, depth)
	})
	return out
}

// substVars puts what get returns in place of each var() of s, or else its
// fallback. Without either it reports false.
func substVars(s string, depth int, get func(name string, depth int) string) (string, bool) {
	if depth > 8 || !strings.Contains(s, "var(") {
		return s, true
	}
	ok := true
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
		if val := get(name, depth+1); val != "" {
			out.WriteString(val)
		} else if strings.Contains(inner, ",") {
			v, vok := substVars(fallback, depth+1, get)
			out.WriteString(v)
			ok = ok && vok
		} else {
			ok = false
		}
		i = end + 1
	}
	return out.String(), ok
}

func (on *Screen) fontSize(s string, parent float64) float64 {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "xx-small":
		return on.keywordSize(0)
	case "x-small":
		return on.keywordSize(1)
	case "small":
		return on.keywordSize(2)
	case "medium":
		return on.keywordSize(3)
	case "large":
		return on.keywordSize(4)
	case "x-large":
		return on.keywordSize(5)
	case "xx-large":
		return on.keywordSize(6)
	case "xxx-large", "-webkit-xxx-large":
		return on.keywordSize(7)
	case "smaller":
		return parent / 1.2
	case "larger":
		return parent * 1.2
	}
	if l, ok := parseLen(s); ok {
		if v, ok := Resolve(l, parent, parent); ok && (v >= 0 || l.Unit == UnitCalc) {
			return max(v, 0)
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
		switch {
		case parent >= 600:
			return max(parent, 900)
		case parent >= 350:
			return 700
		}
		return 400
	case "lighter":
		switch {
		case parent < 550:
			return min(parent, 100)
		case parent < 750:
			return 400
		}
		return 700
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
	if v, ok := plainNumber(s); ok && v >= 0 {
		return Length{Unit: UnitNumber, Value: v}
	}
	if l, ok := parseLen(s); ok {
		switch l.Unit {
		case UnitCalc:
			if px, ok := Resolve(l, font, font); ok {
				return Length{Unit: UnitPx, Value: max(px, 0)}
			}
			return Length{Unit: UnitAuto}
		case UnitEm:
			return Length{Unit: UnitPx, Value: l.Value * font}
		case UnitRem:
			return Length{Unit: UnitPx, Value: l.Value * RootFontSize}
		}
		return l
	}
	return Length{Unit: UnitAuto}
}

// plainNumber is a number without a unit, which may be a percentage (opacity)
// or come from calc() and its like.
func plainNumber(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if p, ok := strings.CutSuffix(s, "%"); ok && !strings.HasSuffix(p, "%") {
		v, err := strconv.ParseFloat(p, 64)
		return v / 100, err == nil
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v, true
	}
	if !strings.HasSuffix(s, ")") || strings.Contains(s, "%") {
		return 0, false
	}
	for i := 1; i < len(s); i++ { // 2em is no number
		if digit := s[i-1] >= '0' && s[i-1] <= '9' || s[i-1] == '.'; digit && s[i] >= 'a' && s[i] <= 'z' {
			return 0, false
		}
	}
	l, ok := parseLen(s)
	if !ok || l.Unit != UnitCalc {
		return 0, false
	}
	return Resolve(l, 0, 0)
}

// wholeWidth is a border's width in whole pixels of the screen, at least one.
func (on *Screen) wholeWidth(v float64) float64 {
	if v <= 0 {
		return 0
	}
	r := on.ratio()
	return max(math.Floor(v*r+1e-6), 1) / r
}

func (on *Screen) borderWidth(s string, font float64) float64 {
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
			return on.wholeWidth(v)
		}
	}
	return 0
}

func firstFamily(s string) string {
	var families []string
	for _, part := range strings.Split(s, ",") {
		f := strings.TrimSpace(part)
		f = unescape(strings.Trim(f, `"' `))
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

// textBox reads the text-box property: "normal", or which sides are trimmed
// and up to where.
func textBox(s string) (over, under string) {
	trim := ""
	over, under = "text", "text"
	edges := 0
	for _, f := range strings.Fields(strings.ToLower(s)) {
		switch f {
		case "normal", "none":
			return "", ""
		case "trim-start", "trim-end", "trim-both":
			trim = f
		case "text", "cap", "ex", "alphabetic":
			if edges == 0 && f != "alphabetic" {
				over = f
			} else if f == "text" || f == "alphabetic" {
				under = f
			}
			edges++
		}
	}
	if trim == "trim-start" {
		under = ""
	} else if trim == "trim-end" {
		over = ""
	}
	return over, under
}

// sized reports whether the attributes width and height of n are its size.
func sized(n *dom.Node) bool {
	switch n.Tag {
	case "img", "video", "iframe":
		return true
	case "input":
		return forms.Type(n) == "image"
	}
	return false
}
