package css

import (
	"slices"
	"strings"
)

// The keywords that every property takes (CSS Cascade 5, 7.3).
type wideKeyword uint8

const (
	notWide wideKeyword = iota
	wideInherit
	wideInitial
	wideUnset
	wideRevert
)

func parseWide(v string) wideKeyword {
	if len(v) > 16 {
		return notWide
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "inherit":
		return wideInherit
	case "initial":
		return wideInitial
	case "unset":
		return wideUnset
	case "revert", "revert-layer":
		return wideRevert
	}
	return notWide
}

// initials are the initial values of the properties that inherit.
var initials = map[propID]string{
	propFontSize: "medium", propFontWeight: "normal", propFontStyle: "normal", propFontFamily: Initial().FontFamily,
	propLineHeight: "normal", propColor: "canvastext", propColorScheme: "normal", propTextAlign: "start", propTextAlignLast: "auto", propCursor: "auto", propTextStrokeWidth: "0px", propTextStrokeColor: "currentcolor", propTextEmphasisStyle: "none", propTextEmphasisColor: "currentcolor", propTextEmphasisPosition: "over", propDirection: "ltr",
	propWhiteSpace: "normal", propSpaces: "collapse", propWraps: "wrap", propOverflowWrap: "normal", propWordBreak: "normal", propLineBreak: "auto", propLetterSpacing: "0px", propTextTransform: "none", propAccentColor: "auto", propForcedAdjust: "auto", propCaretColor: "auto", propTextShadow: "none", propListStyleType: "disc", propListStylePosition: "outside", propListStyleImage: "none", propTabSize: "8", propUnderlineOffset: "auto", propSkipInk: "auto", propQuotes: "auto", propWordSpacing: "0px", propTextIndent: "0px", propTextWrapStyle: "auto", propFontVariantCaps: "normal", propFontNumeric: "normal", propFontLigatures: "normal", propFontFeatures: "normal", propFontAxes: "normal", propFontOptical: "auto", propFontWide: "normal",
	propVisibility: "visible", propPointerEvents: "auto", propUserSelect: "auto",
	propBorderCollapse: "separate", propBorderSpacing: "0px", propCaptionSide: "top", propEmptyCells: "show",
	propFill: "#000000", propStroke: "none", propStrokeWidth: "1px", propFillOpacity: "1", propStrokeOpacity: "1",
	propLineCap: "butt", propLineJoin: "miter", propMiterLimit: "4", propDashArray: "none", propDashOffset: "0px", propFillRule: "nonzero", propTextFill: "currentcolor", propOverscroll: "auto",
}

var initialDecls = func() map[propID]*declParsed {
	m := map[propID]*declParsed{}
	for name, id := range propByName {
		if v, ok := initials[id]; ok {
			m[id] = preparseDecl(name, v)
		}
	}
	return m
}()

// wideShorthands are the longhands of the shorthands whose own syntax a
// keyword doesn't fit.
var wideShorthands = func() map[string][]string {
	m := map[string][]string{
		"font":       {"font-size", "font-weight", "font-style", "font-family", "line-height", "font-variant-caps", "font-variant-numeric", "font-variant-ligatures", "font-feature-settings", "font-variation-settings", "font-optical-sizing", "font-stretch"},
		"background": append([]string{"background-color"}, bgProps...),
		"mask":       maskProps, "-webkit-mask": maskProps,
	}
	for name, all := range motionLonghands {
		m[name], m["-webkit-"+name] = all, all
	}
	for name, all := range gridSides {
		m[name] = all
	}
	m["overflow"] = []string{"overflow-x", "overflow-y"}
	m["columns"] = []string{"column-count", "column-width"}
	m["list-style"] = []string{"list-style-type", "list-style-position", "list-style-image"}
	m["outline"] = []string{"outline-width", "outline-style", "outline-color"}
	m["text-decoration"] = decorationProps
	border := []string{}
	for _, side := range []string{"top", "right", "bottom", "left"} {
		both := []string{"border-" + side + "-width", "border-" + side + "-color", "border-" + side + "-style"}
		m["border-"+side] = both
		border = append(border, both...)
	}
	m["border"] = border
	for name := range propByName {
		m["all"] = append(m["all"], name)
	}
	return m
}()

// inheritProp copies the value of a property that doesn't inherit by itself.
func inheritProp(st, from *Style, id propID) {
	if sh := from.Shades[id]; sh != nil {
		st.setShade(id, sh)
	}
	switch id {
	case propBackgroundColor:
		st.Background, st.HasBG = from.Background, from.HasBG
	case propBackgroundImage, propBGSize, propBGRepeat, propBGX, propBGY, propBGOrigin, propBGClip, propBGFixed:
		st.BG = inheritLayer(st.BG, from.BG, slices.Index(bgIDs, id))
	case propMaskImage, propMaskSize, propMaskRepeat, propMaskX, propMaskY, propMaskOrigin, propMaskClip:
		st.Masks = inheritLayer(st.Masks, from.Masks, slices.Index(maskIDs, id))
	case propOverscroll:
		st.KeepScroll = from.KeepScroll
	case propMaskComposite:
		st.MaskOp = from.MaskOp
	case propScrollMarginTop, propScrollMarginRight, propScrollMarginBottom, propScrollMarginLeft:
		st.ScrollMargin[id-propScrollMarginTop] = from.ScrollMargin[id-propScrollMarginTop]
	case propScrollPadTop, propScrollPadRight, propScrollPadBottom, propScrollPadLeft:
		st.ScrollPad[id-propScrollPadTop] = from.ScrollPad[id-propScrollPadTop]
	case propSnapType:
		st.SnapType = from.SnapType
	case propSnapAlign:
		st.SnapAlign = from.SnapAlign
	case propScrollFirst:
		st.ScrollFirst = from.ScrollFirst
	case propSnapStop:
		st.SnapStop = from.SnapStop
	case propOpacity:
		st.Opacity = from.Opacity
	case propDisplay:
		st.Display, st.FlowRoot, st.OldBox = from.Display, from.FlowRoot, from.OldBox
	case propBoxSizing:
		st.BoxSizing = from.BoxSizing
	case propPosition:
		st.Position = from.Position
	case propBlendMode:
		st.Blend, st.Isolated = from.Blend, st.Isolated || from.Blend != ""
	case propIsolation:
		st.Isolated = from.Isolated
	case propZIndex:
		st.ZIndex, st.HasZIndex = from.ZIndex, from.HasZIndex
	case propTop:
		st.Top = from.Top
	case propRight:
		st.Right = from.Right
	case propBottom:
		st.Bottom = from.Bottom
	case propLeft:
		st.Left = from.Left
	case propFlexDirection:
		st.FlexDirection = from.FlexDirection
	case propFlexWrap:
		st.FlexWrap = from.FlexWrap
	case propJustifyContent:
		st.JustifyContent = from.JustifyContent
	case propAlignContent:
		st.AlignContent, st.AlignUnsafe = from.AlignContent, from.AlignUnsafe
	case propGridAutoFlow:
		st.GridAutoFlow = from.GridAutoFlow
	case propGridAutoCols:
		st.GridAutoCols = from.GridAutoCols
	case propGridAutoRows:
		st.GridAutoRows = from.GridAutoRows
	case propJustifyItems:
		st.JustifyItems = from.JustifyItems
	case propJustifySelf:
		st.JustifySelf = from.JustifySelf
		st.copyAnchor(id, from)
	case propAlignItems:
		st.AlignItems = from.AlignItems
	case propAlignSelf:
		st.AlignSelf = from.AlignSelf
		st.copyAnchor(id, from)
	case propAnchorName, propAnchorScope, propPositionAnchor, propPositionArea, propPositionTry:
		st.copyAnchor(id, from)
	case propFlexGrow:
		st.FlexGrow = from.FlexGrow
	case propFlexShrink:
		st.FlexShrink = from.FlexShrink
	case propFlexBasis:
		st.FlexBasis = from.FlexBasis
	case propTransform:
		st.setTransform(from.onlyTransform())
	case propTranslate, propRotate, propScale:
		st.setMove(int(id-propTranslate), from.ownMove(int(id-propTranslate)))
	case propPerspective, propPerspectiveOrigin, propTransformStyle, propBackface:
		st.Space = from.Space
	case propTransformOrigin:
		st.TransformOrigin = from.TransformOrigin
	case propGap:
		st.RowGap, st.HasRowGap, st.ColGap, st.HasColGap = from.RowGap, from.HasRowGap, from.ColGap, from.HasColGap
	case propRowGap:
		st.RowGap, st.HasRowGap = from.RowGap, from.HasRowGap
	case propColumnGap:
		st.ColGap, st.HasColGap = from.ColGap, from.HasColGap
	case propCounterReset, propCounterIncrement, propCounterSet:
		st.Counters = from.Counters
	case propTextBox:
		st.TrimOver, st.TrimUnder = from.TrimOver, from.TrimUnder
	case propColumnCount:
		st.ColumnCount = from.ColumnCount
	case propColumnWidth:
		st.ColumnWidth = from.ColumnWidth
	case propTextAlignLast:
		st.AlignLast = from.AlignLast
	case propCursor:
		st.Cursor = from.Cursor
	case propShapeOutside:
		st.ShapeOutside = from.ShapeOutside
	case propShapeMargin:
		st.ShapeMargin = from.ShapeMargin
	case propTextStrokeWidth:
		st.TextStroke.Width = from.TextStroke.Width
	case propTextStrokeColor:
		st.TextStroke.Color, st.TextStroke.HasColor = from.TextStroke.Color, from.TextStroke.HasColor
	case propTextEmphasisStyle:
		st.Emphasis.Mark = from.Emphasis.Mark
	case propTextEmphasisColor:
		st.Emphasis.Color, st.Emphasis.HasColor = from.Emphasis.Color, from.Emphasis.HasColor
	case propTextEmphasisPosition:
		st.Emphasis.Under = from.Emphasis.Under
	case propBaselineSource:
		st.BaselineSource = from.BaselineSource
	case propBoxDecorationBreak:
		st.Cloned = from.Cloned
	case propColumnRuleWidth, propColumnRuleStyle, propColumnRuleColor:
		st.ColumnRule = from.ColumnRule
	case propBorderImageSource, propBorderImageSlice, propBorderImageWidth, propBorderImageOutset, propBorderImageRepeat:
		st.Frame = from.Frame

	case propColumnSpan:
		st.ColumnSpan = from.ColumnSpan
	case propBreakInside:
		st.Unbroken = from.Unbroken
	case propOverflowX:
		st.OverflowX = from.OverflowX
	case propOverflowY:
		st.OverflowY = from.OverflowY
	case propFilter:
		st.Filters = from.Filters
	case propBackdropFilter:
		st.Backdrop = from.Backdrop
	case propOutlineWidth:
		st.Outline.Width = from.Outline.Width
	case propOutlineStyle:
		st.Outline.Style = from.Outline.Style
	case propOutlineColor:
		st.Outline.Color = from.Outline.Color
	case propOutlineOffset:
		st.Outline.Offset = from.Outline.Offset
	case propTextDecoration:
		st.Decoration.Lines = from.Decoration.Lines
	case propDecorationStyle:
		st.Decoration.Style = from.Decoration.Style
	case propDecorationColor:
		st.Decoration.Color, st.Decoration.HasColor = from.Decoration.Color, from.Decoration.HasColor
	case propDecorationThickness:
		st.Decoration.Thick = from.Decoration.Thick
	case propClipPath:
		st.Clip = from.Clip
	case propAspectRatio:
		st.AspectRatio = from.AspectRatio
	case propFieldSizing:
		st.FieldByText = from.FieldByText
	case propAppearance:
		st.Appearance = from.Appearance
	case propForcedAdjust: // inherited as a part of what is forced
	case propAccentColor:
		st.Accent = from.Accent
	case propCaretColor:
		st.Caret, st.HasCaret = from.Caret, from.HasCaret
	case propResize:
		st.Resize = from.Resize
	case propObjectFit:
		st.ObjectFit = from.ObjectFit
	case propContain:
		st.Contain = st.Contain&containSeen | from.Contain&^containSeen
	case propContentVisibility:
		st.Contain = st.Contain&^containSeen | from.Contain&containSeen
	case propContainWidth:
		st.ContainSize[0], st.ContainAuto[0] = from.ContainSize[0], from.ContainAuto[0]
	case propContainHeight:
		st.ContainSize[1], st.ContainAuto[1] = from.ContainSize[1], from.ContainAuto[1]
	case propContainerType:
		st.ContainerType, st.ContainerKinds = from.ContainerType, from.ContainerKinds
	case propContainerName:
		st.ContainerName = from.ContainerName
	case propObjectPosition:
		st.ObjectPosition = from.ObjectPosition
	case propWidth:
		st.Width = from.Width
	case propHeight:
		st.Height = from.Height
	case propMinWidth:
		st.MinWidth = from.MinWidth
	case propMaxWidth:
		st.MaxWidth = from.MaxWidth
	case propMinHeight:
		st.MinHeight = from.MinHeight
	case propMaxHeight:
		st.MaxHeight = from.MaxHeight
	case propMarginTop, propMarginRight, propMarginBottom, propMarginLeft:
		st.Margin[id-propMarginTop] = from.Margin[id-propMarginTop]
	case propPaddingTop, propPaddingRight, propPaddingBottom, propPaddingLeft:
		st.Padding[id-propPaddingTop] = from.Padding[id-propPaddingTop]
	case propBorderTopWidth, propBorderRightWidth, propBorderBottomWidth, propBorderLeftWidth:
		st.BorderWidth[id-propBorderTopWidth] = from.BorderWidth[id-propBorderTopWidth]
	case propBorderTopStyle, propBorderRightStyle, propBorderBottomStyle, propBorderLeftStyle:
		st.BorderStyles[id-propBorderTopStyle] = from.BorderStyles[id-propBorderTopStyle]
	case propBorderColor:
		st.BorderColor, st.BorderColors = from.BorderColor, from.BorderColors
	case propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor:
		st.BorderColors[id-propBorderTopColor] = from.BorderColors[id-propBorderTopColor]
		if id == propBorderTopColor {
			st.BorderColor = from.BorderColors[0]
		}
	case propCornerTL, propCornerTR, propCornerBR, propCornerBL:
		st.CornerShape[id-propCornerTL] = from.CornerShape[id-propCornerTL]
	case propRadiusTL, propRadiusTR, propRadiusBR, propRadiusBL:
		mine, theirs := st.corners(), from.corners()
		mine[id-propRadiusTL] = theirs[id-propRadiusTL]
		tall := from.CornerTall
		uneven := from.HasCornerTall
		st.setCorners(mine)
		if uneven {
			st.CornerTall, st.HasCornerTall = tall, true
		}
	case propFloat:
		st.Float = from.Float
	case propClear:
		st.Clear = from.Clear
	case propBoxShadow:
		st.BoxShadows = from.BoxShadows
	case propVerticalAlign:
		st.VerticalAlign = from.VerticalAlign
	case propTextOverflow:
		st.TextOverflow = from.TextOverflow
	case propTransitionProperty, propTransitionDuration, propTransitionDelay,
		propAnimationName, propAnimationDuration, propAnimationDelay, propAnimationCount, propAnimationState,
		propTransitionEase, propTransitionBehavior, propAnimationEase, propAnimationDirection, propAnimationFill, propAnimationComposition,
		propAnimationTimeline, propAnimationRangeStart, propAnimationRangeEnd:
		st.Motion = from.Motion
	case propScrollLineName, propScrollLineAxis, propViewLineName, propViewLineAxis, propViewLineInset, propTimelineScope:
		st.Lines = from.Lines
	}
}

// corners are the radii from the top left on, clockwise.
func (st *Style) corners() [4]Length {
	if st.CornersDiffer {
		return st.CornerRadius
	}
	return [4]Length{st.BorderRadius, st.BorderRadius, st.BorderRadius, st.BorderRadius}
}

func (st *Style) setCorners(c [4]Length) {
	st.BorderRadius, st.CornerRadius, st.CornersDiffer = c[0], [4]Length{}, false
	st.CornerTall, st.HasCornerTall = [4]Length{}, false
	if c[1] != c[0] || c[2] != c[0] || c[3] != c[0] {
		st.CornerRadius, st.CornersDiffer = c, true
	}
}

// cornersOf are the radii in a value of border-radius, each across and down,
// from the top left on. It is nil for what is none.
func cornersOf(val string) *[4][2]string {
	parts := splitTop(val, '/')
	if len(parts) == 0 || len(parts) > 2 {
		return nil
	}
	across := boxSides(strings.TrimSpace(parts[0]))
	down := across
	if len(parts) == 2 {
		down = boxSides(strings.TrimSpace(parts[1]))
	}
	if across == nil || down == nil {
		return nil
	}
	var out [4][2]string
	for i := range out {
		out[i] = [2]string{across[i], down[i]}
	}
	return &out
}
