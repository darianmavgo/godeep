package css

import (
	"cmp"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Used are the sizes layout gave an element's box, in pixels. The sides are
// top, right, bottom and left.
type Used struct {
	W, H   float64 // of the border box
	Pad    [4]float64
	Border [4]float64
	Margin [4]float64
}

var sideNames = [4]string{"top", "right", "bottom", "left"}

// zoomedText is Computed with the lengths as they are used.
func (st *Style) zoomedText(prop string, used *Used) string {
	if strings.HasPrefix(prop, "--") {
		return strings.TrimSpace(resolveVars(st.Vars.Get(prop), st.Vars, 0))
	}
	prop = strings.TrimPrefix(strings.ToLower(prop), "-webkit-")
	switch prop {
	case "display":
		if st.OldBox {
			if strings.HasPrefix(st.Display, "inline") {
				return "-webkit-inline-box"
			}
			return "-webkit-box"
		}
		if (st.FlowRoot || st.LineClamp > 0) && st.Display == "block" {
			return "flow-root"
		}
		return st.Display
	case "color":
		return st.ink()
	case "background-color":
		return st.colorText(propBackgroundColor, st.Background)
	case "background-image":
		return picturesText(st.BG, st)
	case "text-decoration-line":
		return decorationText(st.Decoration.Lines)
	case "text-decoration-style":
		return or(st.Decoration.Style, "solid")
	case "text-decoration-color":
		if st.Decoration.HasColor {
			return st.colorText(propDecorationColor, st.Decoration.Color)
		}
		return st.ink()
	case "text-decoration-thickness":
		return st.length(st.Decoration.Thick, -1, "auto")
	case "text-decoration":
		out := decorationText(st.Decoration.Lines)
		if v := st.zoomedText("text-decoration-thickness", nil); v != "auto" {
			out += " " + v
		}
		if st.Decoration.Style != "" && st.Decoration.Style != "solid" {
			out += " " + st.Decoration.Style
		}
		if st.Decoration.HasColor {
			out += " " + st.colorText(propDecorationColor, st.Decoration.Color)
		}
		return out
	case "text-underline-offset":
		return st.length(st.UnderlineOffset, -1, "auto")
	case "box-shadow":
		return boxShadowText(st.BoxShadows, st.ink())
	case "background-position":
		return layerTexts(st.BG, "0% 0%", func(l *BGLayer) string { return l.positionText(st, true) + " " + l.positionText(st, false) })
	case "background-position-x":
		return layerTexts(st.BG, "0%", func(l *BGLayer) string { return l.positionText(st, true) })
	case "background-position-y":
		return layerTexts(st.BG, "0%", func(l *BGLayer) string { return l.positionText(st, false) })
	case "background-size":
		return layerTexts(st.BG, "auto", func(l *BGLayer) string { return l.sizeText(st) })
	case "background-repeat":
		return layerTexts(st.BG, "repeat", func(l *BGLayer) string { return l.repeatText() })
	case "background-origin":
		return layerTexts(st.BG, "padding-box", func(l *BGLayer) string { return or(l.Origin, "padding-box") })
	case "mask-position":
		return layerTexts(st.Masks, "0% 0%", func(l *BGLayer) string { return l.positionText(st, true) + " " + l.positionText(st, false) })
	case "mask-position-x":
		return layerTexts(st.Masks, "0%", func(l *BGLayer) string { return l.positionText(st, true) })
	case "mask-position-y":
		return layerTexts(st.Masks, "0%", func(l *BGLayer) string { return l.positionText(st, false) })
	case "mask-size":
		return layerTexts(st.Masks, "auto", func(l *BGLayer) string { return l.sizeText(st) })
	case "mask-repeat":
		return layerTexts(st.Masks, "repeat", func(l *BGLayer) string { return l.repeatText() })
	case "mask-origin":
		return layerTexts(st.Masks, "border-box", func(l *BGLayer) string { return or(l.Origin, "border-box") })
	case "mask-clip":
		return layerTexts(st.Masks, "border-box", func(l *BGLayer) string { return or(l.Clip, "border-box") })
	case "mask-composite":
		return or(st.MaskOp, "add")
	case "mask-image":
		return picturesText(st.Masks, st)
	case "background-clip":
		return layerTexts(st.BG, "border-box", func(l *BGLayer) string { return or(l.Clip, "border-box") })
	case "background-attachment":
		if len(st.BG) == 0 {
			return "scroll"
		}
		out := make([]string, len(st.BG))
		for i := range st.BG {
			if out[i] = "scroll"; st.BG[i].Fixed {
				out[i] = "fixed"
			}
		}
		return strings.Join(out, ", ")
	case "text-fill-color":
		if !st.HasFill {
			return st.ink()
		}
		return st.colorText(propTextFill, st.TextFill)
	case "text-stroke-width":
		return cssNumber(st.TextStroke.Width) + "px"
	case "text-stroke-color":
		if st.TextStroke.HasColor {
			return st.colorText(propTextStrokeColor, st.TextStroke.Color)
		}
		return st.ink()
	case "empty-cells":
		if st.HideEmpty {
			return "hide"
		}
		return "show"
	case "field-sizing":
		if st.FieldByText {
			return "content"
		}
		return "fixed"
	case "table-layout":
		return or(st.TableLayout, "auto")
	case "border-collapse":
		if st.BorderCollapse {
			return "collapse"
		}
		return "separate"
	case "border-spacing":
		return onceEqual(cssNumber(st.BorderSpacing[0])+"px", cssNumber(st.BorderSpacing[1])+"px")
	case "caption-side":
		if st.CaptionBottom {
			return "bottom"
		}
		return "top"
	case "fill", "stroke":
		v := st.SVG.Get(prop)
		if v == "currentcolor" {
			return st.ink()
		}
		if c, ok := st.colorOf(v); ok {
			return c
		}
		if prop == "fill" {
			return or(v, "rgb(0, 0, 0)")
		}
		return or(v, "none")
	case "stroke-width":
		return st.svgText(prop, "1px")
	case "fill-opacity", "stroke-opacity":
		return st.svgText(prop, "1")
	case "stroke-linecap":
		return or(st.SVG.Get(prop), "butt")
	case "stroke-linejoin":
		return or(st.SVG.Get(prop), "miter")
	case "stroke-miterlimit":
		return or(st.SVG.Get(prop), "4")
	case "stroke-dasharray":
		return st.svgText(prop, "none")
	case "stroke-dashoffset":
		return st.svgText(prop, "0px")
	case "fill-rule":
		return or(st.SVG.Get(prop), "nonzero")
	case "color-scheme":
		if rest, ok := strings.CutPrefix(st.ColorScheme, "only "); ok {
			return rest + " only"
		}
		return or(st.ColorScheme, "normal")
	case "opacity":
		return cssNumber(st.Opacity)
	case "visibility":
		return or(st.Visibility, "visible")
	case "mix-blend-mode":
		return or(st.Blend, "normal")
	case "isolation":
		if st.Isolated {
			return "isolate"
		}
		return "auto"
	case "user-select":
		return or(st.UserSelect, "auto")
	case "contain":
		return st.Contain.String()
	case "content-visibility":
		switch {
		case st.Contain&SeenAuto != 0:
			return "auto"
		case st.Contain&SeenNever != 0:
			return "hidden"
		}
		return "visible"
	case "contain-intrinsic-width", "contain-intrinsic-inline-size":
		return st.intrinsicText(0)
	case "contain-intrinsic-height", "contain-intrinsic-block-size":
		return st.intrinsicText(1)
	case "contain-intrinsic-size":
		if w, h := st.intrinsicText(0), st.intrinsicText(1); w != h {
			return w + " " + h
		}
		return st.intrinsicText(0)
	case "caret-color":
		if !st.HasCaret {
			return st.ink()
		}
		return st.colorText(propCaretColor, st.Caret)
	case "pointer-events":
		return or(st.PointerEvents, "auto")

	case "font-size":
		return cssPx(st.FontSize)
	case "font-weight":
		return strconv.Itoa(st.FontWeight)
	case "font-style":
		return st.FontStyle
	case "font-family":
		return st.FontFamily
	case "text-align":
		return or(st.AlignWord, st.TextAlign)
	case "direction":
		if st.RTL {
			return "rtl"
		}
		return "ltr"
	case "unicode-bidi":
		return or(st.Bidi, "normal")
	case "vertical-align":
		if l, ok := parseLen(st.VerticalAlign); ok && l.Unit != UnitAuto {
			return st.length(l, -1, "baseline")
		}
		return or(st.VerticalAlign, "baseline")
	case "white-space":
		return st.WhiteSpace
	case "baseline-source":
		return or(st.BaselineSource, "auto")
	case "overflow-wrap", "word-wrap":
		return or(st.OverflowWrap, "normal")
	case "line-break":
		return or(st.LineBreak, "auto")
	case "word-break":
		return or(st.WordBreak, "normal")
	case "letter-spacing":
		if st.LetterSpacing == 0 {
			return "normal"
		}
		return cssPx(st.LetterSpacing)
	case "column-count":
		if st.ColumnCount > 0 {
			return strconv.Itoa(st.ColumnCount)
		}
		return "auto"
	case "column-width":
		if st.ColumnWidth > 0 {
			return cssPx(st.ColumnWidth)
		}
		return "auto"
	case "word-spacing":
		return cssPx(st.WordSpacing)
	case "font-variant":
		return cmp.Or(strings.Join(strings.Fields(st.FontLigatures+" "+st.SmallCaps+" "+st.FontNumeric), " "), "normal")
	case "font-variant-caps":
		return cmp.Or(st.SmallCaps, "normal")
	case "font-variant-numeric":
		return cmp.Or(st.FontNumeric, "normal")
	case "font-variant-ligatures":
		return cmp.Or(st.FontLigatures, "normal")
	case "font-feature-settings":
		return cmp.Or(st.FontFeatures, "normal")
	case "font-variation-settings":
		return cmp.Or(st.FontAxes.Settings, "normal")
	case "font-optical-sizing":
		if st.FontAxes.Plain {
			return "none"
		}
		return "auto"
	case "font-stretch":
		return cssNumber(st.FontAxes.Wide+100) + "%"
	case "tab-size":
		switch st.TabSize.Unit {
		case UnitNumber:
			return cssNumber(st.TabSize.Value)
		case UnitPx:
			return cssPx(st.TabSize.Value)
		}
		return "8"
	case "list-style-type":
		return or(st.ListType, "disc")
	case "list-style-image":
		return picturesText(st.ListPic, st)
	case "list-style-position":
		if st.ListInside {
			return "inside"
		}
		return "outside"
	case "text-transform":
		return or(st.TextTransform, "none")
	case "text-overflow":
		return or(st.TextOverflow, "clip")
	case "line-clamp":
		if st.LineClamp > 0 {
			return strconv.Itoa(st.LineClamp)
		}
		return "none"
	case "line-height":
		switch st.LineHeight.Unit {
		case UnitAuto:
			return "normal"
		case UnitNumber:
			return cssPx(st.LineHeight.Value * st.FontSize)
		}
		return st.length(st.LineHeight, st.FontSize, "normal")

	case "box-sizing":
		return or(st.BoxSizing, "content-box")
	case "position":
		return or(st.Position, "static")
	case "float", "css-float":
		return or(st.Float, "none")
	case "clear":
		return or(st.Clear, "none")
	case "translate", "rotate", "scale":
		if v, ok := st.valueOf(prop, st.ownMove(slices.Index(moveNames[:], prop))); ok {
			return v
		}
		return "none"
	case "z-index":
		if st.HasZIndex {
			return strconv.Itoa(st.ZIndex)
		}
		return "auto"
	case "overflow-x":
		return or(st.OverflowX, "visible")
	case "overflow-y":
		return or(st.OverflowY, "visible")
	case "overflow":
		if x, y := or(st.OverflowX, "visible"), or(st.OverflowY, "visible"); x != y {
			return x + " " + y
		}
		return or(st.OverflowX, "visible")
	case "filter":
		return FilterText(st.Filters)
	case "backdrop-filter":
		return FilterText(st.Backdrop)
	case "text-shadow":
		return shadowText(st.TextShadows)
	case "outline-style":
		return or(st.Outline.Style, "none")
	case "outline-width":
		if st.Outline.Style == "" && st.Outline.Width == 0 {
			return cssPx(3 * st.Zoomed())
		}
		return cssPx(st.Outline.Width)
	case "outline-color":
		if st.Outline.Color.A == 0 && !st.Outline.Clear {
			return st.ink()
		}
		return st.colorText(propOutlineColor, st.Outline.Color)
	case "outline-offset":
		return cssPx(st.Outline.Offset)
	case "appearance":
		return or(st.Appearance, "none")
	case "object-fit":
		return or(st.ObjectFit, "fill")
	case "grid-row-start":
		return or(st.GridRowStart, "auto")
	case "grid-row-end":
		return or(st.GridRowEnd, "auto")
	case "grid-column-start":
		return or(st.GridColumnStart, "auto")
	case "grid-column-end":
		return or(st.GridColumnEnd, "auto")
	case "container-type":
		return or(st.ContainerType, "normal")
	case "container-name":
		return or(st.ContainerName, "none")
	case "object-position":
		x, y := bgPosition(or(st.ObjectPosition, "50% 50%"))
		at := BGPlace{X: x.at, Right: x.end, Y: y.at, Bottom: y.end}
		return at.positionText(st, true) + " " + at.positionText(st, false)
	case "border-horizontal-spacing":
		return cssPx(st.BorderSpacing[0])
	case "border-vertical-spacing":
		return cssPx(st.BorderSpacing[1])
	case "white-space-collapse":
		switch st.WhiteSpace {
		case "pre", "pre-wrap":
			return "preserve"
		case "pre-line":
			return "preserve-breaks"
		case "break-spaces":
			return "break-spaces"
		}
		return "collapse"
	case "text-indent":
		how := ""
		if st.IndentHangs {
			how = " hanging"
		}
		if st.IndentEach {
			how += " each-line"
		}
		return st.length(st.TextIndent, -1, "0px") + how
	case "text-wrap", "text-wrap-style":
		if prop == "text-wrap" && (st.WhiteSpace == "nowrap" || st.WhiteSpace == "pre") {
			return said("nowrap", notUsual(or(st.TextWrap, "auto"), "auto"))
		}
		if prop == "text-wrap" && or(st.TextWrap, "auto") == "auto" {
			return "wrap"
		}
		return or(st.TextWrap, "auto")
	case "text-wrap-mode":
		if st.WhiteSpace == "nowrap" || st.WhiteSpace == "pre" {
			return "nowrap"
		}
		return "wrap"
	case "transform":
		w, h := 0.0, 0.0
		if used != nil {
			w, h = used.W, used.H
		}
		only := st.unmoved()
		if m, ok := only.Transform4(w, h); ok && !m.Flat() {
			return m.String()
		}
		if m, ok := only.TransformMatrix(w, h); ok {
			return m.String()
		}
		if _, ok := only.Transform4(w, h); ok { // of nothing but steps to and fro
			return Matrix{A: 1, D: 1}.String()
		}
		return "none"
	case "transform-origin":
		if used == nil {
			return or(st.TransformOrigin, "50% 50%")
		}
		x, y := st.Origin(used.W, used.H)
		if at := topFields(st.TransformOrigin); len(at) == 3 {
			if l, ok := parseLen(at[2]); ok {
				if z, _ := st.px(l, 0); z != 0 {
					return cssPx(x) + " " + cssPx(y) + " " + cssPx(z)
				}
			}
		}
		return cssPx(x) + " " + cssPx(y)
	case "aspect-ratio":
		if st.AspectRatio > 0 {
			return cssNumber(st.AspectRatio) + " / 1"
		}
		return "auto"

	case "width":
		if used == nil {
			return st.length(st.Width, -1, "auto")
		}
		return cssPx(laidOut(st.contentSize(used.W, used.Pad[1]+used.Pad[3]+used.Border[1]+used.Border[3])))
	case "height":
		if used == nil {
			return st.length(st.Height, -1, "auto")
		}
		return cssPx(laidOut(st.contentSize(used.H, used.Pad[0]+used.Pad[2]+used.Border[0]+used.Border[2])))
	case "min-width":
		return st.length(st.MinWidth, -1, "auto")
	case "min-height":
		return st.length(st.MinHeight, -1, "auto")
	case "max-width":
		return st.length(st.MaxWidth, -1, "none")
	case "max-height":
		return st.length(st.MaxHeight, -1, "none")
	case "top":
		return st.length(st.Top, -1, "auto")
	case "right":
		return st.length(st.Right, -1, "auto")
	case "bottom":
		return st.length(st.Bottom, -1, "auto")
	case "left":
		return st.length(st.Left, -1, "auto")

	case "margin", "padding", "border-width", "border-color", "border-style", "border-radius":
		format := strings.Replace(prop, "border-", "border-%s-", 1)
		names := sideNames
		if prop == "margin" || prop == "padding" {
			format = prop + "-%s"
		} else if prop == "border-radius" {
			names = [4]string{"top-left", "top-right", "bottom-right", "bottom-left"}
		}
		var v [4]string
		for i, name := range names {
			v[i] = st.zoomedText(fmt.Sprintf(format, name), used)
		}
		return fourSides(v)
	case "corner-top-left-shape":
		return cornerShapeText(st.CornerShape[0] + 1)
	case "corner-top-right-shape":
		return cornerShapeText(st.CornerShape[1] + 1)
	case "corner-bottom-right-shape":
		return cornerShapeText(st.CornerShape[2] + 1)
	case "corner-bottom-left-shape":
		return cornerShapeText(st.CornerShape[3] + 1)
	case "border-top-left-radius":
		return st.corner(0)
	case "border-top-right-radius":
		return st.corner(1)
	case "border-bottom-right-radius":
		return st.corner(2)
	case "border-bottom-left-radius":
		return st.corner(3)

	case "flex-direction":
		if st.rowTurned {
			if st.FlexDirection == "row" {
				return "row-reverse"
			}
			return "row"
		}
		return or(st.FlexDirection, "row")
	case "flex-wrap":
		return or(st.FlexWrap, "nowrap")
	case "flex-grow":
		return cssNumber(st.FlexGrow)
	case "flex-shrink":
		return cssNumber(st.FlexShrink)
	case "flex-basis":
		return st.length(st.FlexBasis, -1, "auto")
	case "order":
		return strconv.Itoa(st.Order)
	case "justify-content":
		return st.JustifyContent
	case "align-content":
		return or(st.AlignContent, "normal")
	case "grid-auto-flow":
		if st.GridAutoFlow == "row dense" {
			return "dense"
		}
		return or(st.GridAutoFlow, "row")
	case "grid-auto-columns":
		return st.tracks(prop, st.GridAutoCols, "auto")
	case "grid-auto-rows":
		return st.tracks(prop, st.GridAutoRows, "auto")
	case "justify-items":
		return st.JustifyItems
	case "justify-self":
		return st.JustifySelf
	case "align-items":
		return st.AlignItems
	case "align-self":
		return st.AlignSelf
	case "row-gap":
		if !st.HasRowGap {
			return "normal"
		}
		return st.RowGap.text()
	case "column-gap":
		if !st.HasColGap {
			return "normal"
		}
		return st.ColGap.text()
	case "gap":
		row, col := st.zoomedText("row-gap", nil), st.zoomedText("column-gap", nil)
		if row == col {
			return row
		}
		return row + " " + col
	case "grid-template-columns":
		return st.tracks(prop, st.GridTemplateCols, "none")
	case "grid-template-rows":
		return st.tracks(prop, st.GridTemplateRows, "none")
	case "grid-template-areas":
		return or(st.GridTemplateAreas, "none")
	case "content":
		if st.ContentParts != nil {
			return contentValue(st.ContentParts, nil)
		}
		if st.HasContent {
			return inQuotes(st.Content)
		}
		return "normal"

	case "transition-property", "transition-duration", "transition-delay", "animation-name", "animation-duration", "animation-delay",
		"animation-timeline", "animation-range", "animation-range-start", "animation-range-end":
		return st.Motion.computed(prop)
	case "scroll-timeline", "scroll-timeline-name", "scroll-timeline-axis", "view-timeline", "view-timeline-name", "view-timeline-axis", "view-timeline-inset", "timeline-scope":
		return st.Lines.computed(prop)
	}
	for i, name := range sideNames {
		switch prop {
		case "margin-" + name:
			if used != nil {
				return cssPx(snapped(st.Margin[i], used.Margin[i]))
			}
			return st.length(st.Margin[i], -1, "auto")
		case "padding-" + name:
			if used != nil {
				return cssPx(snapped(st.Padding[i], used.Pad[i]))
			}
			return st.length(st.Padding[i], -1, "0px")
		case "border-" + name + "-width":
			return cssPx(st.BorderWidth[i])
		case "border-" + name + "-style":
			return st.BorderStyles[i].String()
		case "border-" + name + "-color":
			if st.carved>>i&1 != 0 {
				return st.ink()
			}
			return st.colorText(borderColorProps[i], st.BorderColors[i])
		}
	}
	return ""
}

// contentSize is a border box's size without edges, its padding and borders,
// unless box-sizing counts them in.
func (st *Style) contentSize(size, edges float64) float64 {
	if st.BoxSizing == "border-box" {
		return size
	}
	return max(0, size-edges)
}

// corner is the radius of corner i.
func (st *Style) corner(i int) string {
	across := st.length(st.corners()[i], -1, "0px")
	if st.HasCornerTall {
		if down := st.length(st.CornerTall[i], -1, "0px"); down != across {
			return across + " " + down
		}
	}
	return across
}

// length gives l in pixels, or as it is written if it is a percentage and
// base is -1.
// svgText is the property prop of a drawing, whose usual value is usual.
func (st *Style) svgText(prop, usual string) string {
	if v, ok := st.valueOf(prop, or(st.SVG.Get(prop), usual)); ok {
		return v
	}
	return usual
}

func (st *Style) length(l Length, base float64, auto string) string {
	switch {
	case l.Unit == UnitAuto:
		return auto
	case l.Unit == UnitMinContent:
		return "min-content"
	case l.Unit == UnitMaxContent:
		return "max-content"
	case l.Unit == UnitFitContent:
		return "fit-content"
	case l.Unit == UnitStretch:
		return "stretch"
	case l.Unit == UnitPercent && base < 0:
		return cssNumber(l.Value) + "%"
	case l.Unit == UnitCalc && base < 0 && l.OfRoom():
		return st.sumText(l.Expr)
	}
	v, ok := st.px(l, base)
	if !ok {
		return auto
	}
	return cssPx(v)
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func cssNumber(v float64) string {
	if math.Abs(v) < 5e-7 {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', 6, 64) // as Chromium, with six digits
}

func cssPx(v float64) string { return cssNumber(v) + "px" }

func cssColor(c color.NRGBA) string {
	if c.A == 0 {
		return fmt.Sprintf("rgba(%d, %d, %d, 0)", c.R, c.G, c.B)
	}
	if c.A == 255 {
		return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
	}
	f := float64(c.A) / 255
	a := math.Round(f*100) / 100 // if that is the same byte
	if uint8(math.Round(a*255)) != c.A {
		a = math.Round(f*1000) / 1000
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %s)", c.R, c.G, c.B, strconv.FormatFloat(a, 'f', -1, 64))
}

// fourSides writes a shorthand's four values in as few as they need.
func fourSides(v [4]string) string {
	switch {
	case v[3] != v[1]:
		return strings.Join(v[:], " ")
	case v[2] != v[0]:
		return strings.Join(v[:3], " ")
	case v[1] != v[0]:
		return v[0] + " " + v[1]
	}
	return v[0]
}
