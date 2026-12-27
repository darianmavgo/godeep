package css

import (
	"godeep/pkg/web/dom"
	"image/color"
	"slices"
	"strconv"
	"strings"
)

// propID uniquely identifies a supported CSS longhand property so cascade
// resolution uses a stack-allocated fixed array and uint64 bitmask instead of
// per-element map[string]winner allocations.
type propID uint16

const (
	propCustom propID = iota // --* custom properties or unknown
	propFontSize
	propFontWeight
	propFontStyle
	propFontFamily
	propColor
	propBackgroundColor
	propBackgroundImage
	propMaskImage
	propOpacity
	propDisplay
	propBoxSizing
	propPosition
	propZIndex
	propIsolation
	propTop
	propRight
	propBottom
	propLeft
	propFlexDirection
	propFlexWrap
	propJustifyContent
	propAlignItems
	propAlignSelf
	propFlexGrow
	propFlexShrink
	propFlexBasis
	propOrder
	propVisibility
	propPointerEvents
	propUserSelect
	propTransform
	propTransformOrigin
	propTranslate
	propRotate
	propScale
	propGap
	propRowGap
	propColumnGap
	propGridTemplateCols
	propGridTemplateAreas
	propGridColumnStart
	propGridColumnEnd
	propGridTemplateRows
	propGridRowStart
	propGridRowEnd
	propGridAutoFlow
	propGridAutoCols
	propGridAutoRows
	propAlignContent
	propJustifyItems
	propJustifySelf
	propRadiusTL
	propRadiusTR
	propRadiusBR
	propRadiusBL
	propCornerTL
	propCornerTR
	propCornerBR
	propCornerBL
	propOverflowX
	propAspectRatio
	propObjectFit
	propTextAlign
	propTextDecoration
	propWhiteSpace
	propLineHeight
	propWidth
	propHeight
	propMinWidth
	propMaxWidth
	propMinHeight
	propMaxHeight
	propMarginTop
	propMarginRight
	propMarginBottom
	propMarginLeft
	propPaddingTop
	propPaddingRight
	propPaddingBottom
	propPaddingLeft
	propBorderTopWidth
	propBorderRightWidth
	propBorderBottomWidth
	propBorderLeftWidth
	propBorderTopStyle
	propBorderRightStyle
	propBorderBottomStyle
	propBorderLeftStyle
	propBorderColor
	propBorderTopColor
	propBorderRightColor
	propBorderBottomColor
	propBorderLeftColor
	propFloat
	propClear
	propBoxShadow
	propVerticalAlign
	propContent
	propColorScheme
	propTextOverflow
	propOverflowY
	propLineClamp
	propOverflowWrap
	propWordBreak
	propLetterSpacing
	propTextTransform
	propListStyleType
	propListStylePosition
	propListStyleImage
	propColumnCount
	propColumnWidth
	propColumnSpan
	propBreakInside
	propTabSize
	propZoom
	propDecorationStyle
	propDecorationColor
	propDecorationThickness
	propUnderlineOffset
	propSkipInk
	propClip
	propClipPath
	propCounterReset
	propCounterIncrement
	propCounterSet
	propQuotes
	propWordSpacing
	propFontVariantCaps
	propFontNumeric
	propFontLigatures
	propFontFeatures
	propFontAxes
	propFontOptical
	propFontWide
	propDirection
	propUnicodeBidi
	propTextBox
	propAppearance
	propAccentColor
	propForcedAdjust
	propResize
	propBGSize
	propBGRepeat
	propBGX
	propBGY
	propTableLayout
	propBorderCollapse
	propBorderSpacing
	propFieldSizing
	propAnchorName
	propAnchorScope
	propPositionAnchor
	propPositionArea
	propPositionTry
	propCaptionSide
	propEmptyCells
	propFill
	propStroke
	propStrokeWidth
	propFillOpacity
	propStrokeOpacity
	propLineCap
	propLineJoin
	propMiterLimit
	propDashArray
	propDashOffset
	propFillRule
	propMaskSize
	propMaskRepeat
	propMaskX
	propMaskY
	propMaskOrigin
	propMaskClip
	propMaskComposite
	propBGOrigin
	propBGClip
	propBGFixed
	propTextFill
	propOverscroll
	propScrollMarginTop
	propScrollMarginRight
	propScrollMarginBottom
	propScrollMarginLeft
	propScrollPadTop
	propScrollPadRight
	propScrollPadBottom
	propScrollPadLeft
	propSnapType
	propSnapAlign
	propSnapStop
	propScrollFirst
	propOverflowAnchor
	propTextShadow
	propFilter
	propBackdropFilter
	propOutlineWidth
	propOutlineStyle
	propOutlineColor
	propOutlineOffset
	propViewTransition
	propWillChange
	propBlendMode
	propTransitionProperty
	propTransitionDuration
	propTransitionDelay
	propAnimationName
	propAnimationDuration
	propAnimationDelay
	propAnimationCount
	propAnimationState
	propTransitionEase
	propTransitionBehavior
	propAnimationEase
	propAnimationDirection
	propAnimationFill
	propAnimationComposition
	propObjectPosition
	propTextIndent
	propTextWrapStyle
	propContainerType
	propContainerName
	propContain
	propContentVisibility
	propContainWidth
	propContainHeight
	propCaretColor
	propAnimationTimeline
	propAnimationRangeStart
	propAnimationRangeEnd
	propScrollLineName
	propScrollLineAxis
	propViewLineName
	propViewLineAxis
	propViewLineInset
	propTimelineScope
	propTextAlignLast
	propCursor
	propShapeOutside
	propShapeMargin
	propTextStrokeWidth
	propTextStrokeColor
	propTextEmphasisStyle
	propTextEmphasisColor
	propTextEmphasisPosition
	propBoxDecorationBreak
	propBaselineSource
	propColumnRuleWidth
	propColumnRuleStyle
	propColumnRuleColor
	propBorderImageSource
	propBorderImageSlice
	propBorderImageWidth
	propBorderImageOutset
	propBorderImageRepeat
	propPerspective
	propPerspectiveOrigin
	propTransformStyle
	propBackface
	propOldOrient
	propOldDirection
	propOldPack
	propOldAlign
	propOldFlex
	propOldOrder
	propSpaces // white-space-collapse
	propLineBreak
	propWraps // text-wrap-mode
	propCount
)

// propMask has a bit for each property. The cascade keeps in it which are set.
type propMask [5]uint64

var _ [len(propMask{})*64 - int(propCount)]struct{}

var propByName = map[string]propID{
	"font-size":                  propFontSize,
	"font-weight":                propFontWeight,
	"font-style":                 propFontStyle,
	"font-family":                propFontFamily,
	"color":                      propColor,
	"background-color":           propBackgroundColor,
	"background-image":           propBackgroundImage,
	"background-size":            propBGSize,
	"background-repeat":          propBGRepeat,
	"background-position-x":      propBGX,
	"background-position-y":      propBGY,
	"mask-image":                 propMaskImage,
	"-webkit-mask-image":         propMaskImage,
	"mask-size":                  propMaskSize,
	"mask-repeat":                propMaskRepeat,
	"mask-position-x":            propMaskX,
	"mask-position-y":            propMaskY,
	"mask-origin":                propMaskOrigin,
	"mask-clip":                  propMaskClip,
	"mask-composite":             propMaskComposite,
	"background-origin":          propBGOrigin,
	"background-clip":            propBGClip,
	"background-attachment":      propBGFixed,
	"-webkit-text-fill-color":    propTextFill,
	"overscroll-behavior":        propOverscroll,
	"overscroll-behavior-y":      propOverscroll,
	"scroll-margin-top":          propScrollMarginTop,
	"scroll-margin-right":        propScrollMarginRight,
	"scroll-margin-bottom":       propScrollMarginBottom,
	"scroll-margin-left":         propScrollMarginLeft,
	"scroll-padding-top":         propScrollPadTop,
	"scroll-padding-right":       propScrollPadRight,
	"scroll-padding-bottom":      propScrollPadBottom,
	"scroll-padding-left":        propScrollPadLeft,
	"scroll-snap-type":           propSnapType,
	"scroll-snap-align":          propSnapAlign,
	"scroll-snap-stop":           propSnapStop,
	"scroll-initial-target":      propScrollFirst,
	"overflow-anchor":            propOverflowAnchor,
	"opacity":                    propOpacity,
	"display":                    propDisplay,
	"box-sizing":                 propBoxSizing,
	"position":                   propPosition,
	"z-index":                    propZIndex,
	"text-shadow":                propTextShadow,
	"filter":                     propFilter,
	"backdrop-filter":            propBackdropFilter,
	"outline-width":              propOutlineWidth,
	"outline-style":              propOutlineStyle,
	"outline-color":              propOutlineColor,
	"outline-offset":             propOutlineOffset,
	"view-transition-name":       propViewTransition,
	"transition-property":        propTransitionProperty,
	"transition-duration":        propTransitionDuration,
	"transition-delay":           propTransitionDelay,
	"animation-name":             propAnimationName,
	"animation-duration":         propAnimationDuration,
	"animation-delay":            propAnimationDelay,
	"animation-iteration-count":  propAnimationCount,
	"animation-play-state":       propAnimationState,
	"transition-timing-function": propTransitionEase,
	"transition-behavior":        propTransitionBehavior,
	"animation-timing-function":  propAnimationEase,
	"animation-direction":        propAnimationDirection,
	"animation-fill-mode":        propAnimationFill,
	"animation-composition":      propAnimationComposition,
	"animation-timeline":         propAnimationTimeline,
	"animation-range-start":      propAnimationRangeStart,
	"animation-range-end":        propAnimationRangeEnd,
	"scroll-timeline-name":       propScrollLineName,
	"scroll-timeline-axis":       propScrollLineAxis,
	"view-timeline-name":         propViewLineName,
	"view-timeline-axis":         propViewLineAxis,
	"view-timeline-inset":        propViewLineInset,
	"timeline-scope":             propTimelineScope,
	"will-change":                propWillChange,
	"mix-blend-mode":             propBlendMode,
	"isolation":                  propIsolation,
	"top":                        propTop,
	"right":                      propRight,
	"bottom":                     propBottom,
	"left":                       propLeft,
	"flex-direction":             propFlexDirection,
	"flex-wrap":                  propFlexWrap,
	"justify-content":            propJustifyContent,
	"justify-items":              propJustifyItems,
	"align-content":              propAlignContent,
	"grid-auto-flow":             propGridAutoFlow,
	"grid-auto-columns":          propGridAutoCols,
	"grid-auto-rows":             propGridAutoRows,
	"justify-self":               propJustifySelf,
	"align-items":                propAlignItems,
	"align-self":                 propAlignSelf,
	"flex-grow":                  propFlexGrow,
	"flex-shrink":                propFlexShrink,
	"flex-basis":                 propFlexBasis,
	"order":                      propOrder,
	"visibility":                 propVisibility,
	"pointer-events":             propPointerEvents,
	"user-select":                propUserSelect,
	"transform":                  propTransform,
	"transform-origin":           propTransformOrigin,
	"perspective":                propPerspective,
	"perspective-origin":         propPerspectiveOrigin,
	"transform-style":            propTransformStyle,
	"backface-visibility":        propBackface,
	"translate":                  propTranslate,
	"rotate":                     propRotate,
	"scale":                      propScale,
	"gap":                        propGap,
	"row-gap":                    propRowGap,
	"column-gap":                 propColumnGap,
	"grid-template-columns":      propGridTemplateCols,
	"grid-template-rows":         propGridTemplateRows,
	"grid-template-areas":        propGridTemplateAreas,
	"grid-column-start":          propGridColumnStart,
	"grid-column-end":            propGridColumnEnd,
	"grid-row-start":             propGridRowStart,
	"grid-row-end":               propGridRowEnd,
	"border-top-left-radius":     propRadiusTL,
	"border-top-right-radius":    propRadiusTR,
	"border-bottom-right-radius": propRadiusBR,
	"border-bottom-left-radius":  propRadiusBL,
	"corner-top-left-shape":      propCornerTL,
	"corner-top-right-shape":     propCornerTR,
	"corner-bottom-right-shape":  propCornerBR,
	"corner-bottom-left-shape":   propCornerBL,
	"overflow-x":                 propOverflowX,
	"overflow-y":                 propOverflowY,
	"aspect-ratio":               propAspectRatio,
	"object-fit":                 propObjectFit,
	"object-position":            propObjectPosition,
	"text-indent":                propTextIndent,
	"container-type":             propContainerType,
	"container-name":             propContainerName,
	"contain":                    propContain,
	"content-visibility":         propContentVisibility,
	"contain-intrinsic-width":    propContainWidth,
	"contain-intrinsic-height":   propContainHeight,
	"text-wrap-style":            propTextWrapStyle,
	"appearance":                 propAppearance,
	"accent-color":               propAccentColor,
	"forced-color-adjust":        propForcedAdjust,
	"caret-color":                propCaretColor,
	"resize":                     propResize,
	"-webkit-appearance":         propAppearance,
	"-moz-appearance":            propAppearance,
	"content":                    propContent,
	"text-align":                 propTextAlign,
	"text-align-last":            propTextAlignLast,
	"cursor":                     propCursor,
	"shape-outside":              propShapeOutside,
	"shape-margin":               propShapeMargin,
	"-webkit-text-stroke-width":  propTextStrokeWidth,
	"-webkit-text-stroke-color":  propTextStrokeColor,
	"text-emphasis-style":        propTextEmphasisStyle,
	"text-emphasis-color":        propTextEmphasisColor,
	"text-emphasis-position":     propTextEmphasisPosition,
	"box-decoration-break":       propBoxDecorationBreak,
	"baseline-source":            propBaselineSource,
	"border-image-source":        propBorderImageSource,
	"border-image-slice":         propBorderImageSlice,
	"border-image-width":         propBorderImageWidth,
	"border-image-outset":        propBorderImageOutset,
	"border-image-repeat":        propBorderImageRepeat,
	"column-rule-width":          propColumnRuleWidth,
	"column-rule-style":          propColumnRuleStyle,
	"column-rule-color":          propColumnRuleColor,
	"text-decoration-line":       propTextDecoration,
	"text-decoration-style":      propDecorationStyle,
	"text-decoration-color":      propDecorationColor,
	"text-decoration-thickness":  propDecorationThickness,
	"text-underline-offset":      propUnderlineOffset,
	"text-decoration-skip-ink":   propSkipInk,
	"clip":                       propClip,
	"clip-path":                  propClipPath,
	"white-space":                propWhiteSpace,
	"white-space-collapse":       propSpaces,
	"text-wrap-mode":             propWraps,
	"text-overflow":              propTextOverflow,
	"-webkit-line-clamp":         propLineClamp,
	"-webkit-box-orient":         propOldOrient,
	"-webkit-box-direction":      propOldDirection,
	"-webkit-box-pack":           propOldPack,
	"-webkit-box-align":          propOldAlign,
	"-webkit-box-flex":           propOldFlex,
	"-webkit-box-ordinal-group":  propOldOrder,
	"overflow-wrap":              propOverflowWrap,
	"word-break":                 propWordBreak,
	"line-break":                 propLineBreak,
	"letter-spacing":             propLetterSpacing,
	"text-transform":             propTextTransform,
	"list-style-type":            propListStyleType,
	"list-style-position":        propListStylePosition,
	"list-style-image":           propListStyleImage,
	"column-count":               propColumnCount,
	"column-width":               propColumnWidth,
	"column-span":                propColumnSpan,
	"break-inside":               propBreakInside,
	"tab-size":                   propTabSize,
	"zoom":                       propZoom,
	"counter-reset":              propCounterReset,
	"counter-increment":          propCounterIncrement,
	"counter-set":                propCounterSet,
	"quotes":                     propQuotes,
	"word-spacing":               propWordSpacing,
	"font-variant-caps":          propFontVariantCaps,
	"font-variant-numeric":       propFontNumeric,
	"font-variant-ligatures":     propFontLigatures,
	"font-feature-settings":      propFontFeatures,
	"font-variation-settings":    propFontAxes,
	"font-optical-sizing":        propFontOptical,
	"font-stretch":               propFontWide,
	"direction":                  propDirection,
	"unicode-bidi":               propUnicodeBidi,
	"text-box":                   propTextBox,
	"line-height":                propLineHeight,
	"width":                      propWidth,
	"height":                     propHeight,
	"min-width":                  propMinWidth,
	"max-width":                  propMaxWidth,
	"min-height":                 propMinHeight,
	"max-height":                 propMaxHeight,
	"margin-top":                 propMarginTop,
	"margin-right":               propMarginRight,
	"margin-bottom":              propMarginBottom,
	"margin-left":                propMarginLeft,
	"padding-top":                propPaddingTop,
	"padding-right":              propPaddingRight,
	"padding-bottom":             propPaddingBottom,
	"padding-left":               propPaddingLeft,
	"border-top-width":           propBorderTopWidth,
	"border-right-width":         propBorderRightWidth,
	"border-bottom-width":        propBorderBottomWidth,
	"border-left-width":          propBorderLeftWidth,
	"border-top-style":           propBorderTopStyle,
	"border-right-style":         propBorderRightStyle,
	"border-bottom-style":        propBorderBottomStyle,
	"border-left-style":          propBorderLeftStyle,
	"border-color":               propBorderColor,
	"border-top-color":           propBorderTopColor,
	"border-right-color":         propBorderRightColor,
	"border-bottom-color":        propBorderBottomColor,
	"border-left-color":          propBorderLeftColor,
	"float":                      propFloat,
	"clear":                      propClear,
	"box-shadow":                 propBoxShadow,
	"vertical-align":             propVerticalAlign,
	"table-layout":               propTableLayout,
	"border-collapse":            propBorderCollapse,
	"border-spacing":             propBorderSpacing,
	"field-sizing":               propFieldSizing,
	"anchor-name":                propAnchorName,
	"anchor-scope":               propAnchorScope,
	"position-anchor":            propPositionAnchor,
	"position-area":              propPositionArea,
	"position-try-fallbacks":     propPositionTry,
	"caption-side":               propCaptionSide,
	"empty-cells":                propEmptyCells,
	"fill":                       propFill,
	"stroke":                     propStroke,
	"stroke-width":               propStrokeWidth,
	"fill-opacity":               propFillOpacity,
	"stroke-opacity":             propStrokeOpacity,
	"stroke-linecap":             propLineCap,
	"stroke-linejoin":            propLineJoin,
	"stroke-miterlimit":          propMiterLimit,
	"stroke-dasharray":           propDashArray,
	"stroke-dashoffset":          propDashOffset,
	"fill-rule":                  propFillRule,
	"color-scheme":               propColorScheme,
}

type declParsed struct {
	id         propID
	hasVar     bool
	whole      string      // the shorthand whose whole value it is
	wide       wideKeyword // the value is inherit, initial, unset or revert
	inline     bool        // it was said of the start or the end of a line, not of a side
	room       bool        // it has a length in parts of a container
	hasRem     bool        // rewritten when the root font size is not 16px
	hasView    bool        // rewritten for the window
	lenVal     Length
	lenOK      bool
	colVal     color.NRGBA
	colCurrent bool
	colOK      bool
	numVal     float64
	numOK      bool
	strVal     string
	layers     []BGLayer
	shadows    []BoxShadow
}

func preparseDecl(prop, val string) *declParsed {
	id := propByName[prop]
	dp := &declParsed{
		id:     id,
		hasVar: strings.Contains(val, "var("),
		room:   inRoom(val),
		wide:   parseWide(val),
	}
	dp.hasVar = dp.hasVar || dp.room || hasFontUnit(val)
	dp.hasRem = !dp.hasVar && hasRemUnit(val)
	dp.hasView = !dp.hasVar && hasViewUnit(val)
	if dp.hasVar || id == propCustom {
		return dp
	}
	switch id {
	case propTop, propRight, propBottom, propLeft,
		propWidth, propHeight, propMinWidth, propMaxWidth, propMinHeight, propMaxHeight,
		propMarginTop, propMarginRight, propMarginBottom, propMarginLeft,
		propPaddingTop, propPaddingRight, propPaddingBottom, propPaddingLeft:
		dp.lenVal, dp.lenOK = parseLen(val)
	case propRadiusTL, propRadiusTR, propRadiusBR, propRadiusBL:
		if fields := tokenize(val); len(fields) > 0 {
			dp.lenVal, dp.lenOK = parseLen(fields[0])
		}
	case propColor, propTextFill, propBackgroundColor, propBorderColor,
		propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor:
		if isSchemeDependentColor(val) {
			dp.hasVar = true
		} else {
			dp.colVal, dp.colCurrent, dp.colOK = ParseColor(val)
		}
	case propBackgroundImage, propMaskImage:
		if low := strings.ToLower(val); strings.Contains(low, "light-dark(") || strings.Contains(low, "image-set(") {
			dp.hasVar = true
		} else {
			dp.layers = imageLayers(val, false, nil)
		}
	case propBoxShadow:
		dp.shadows = parseBoxShadows(val, RootFontSize)
	case propOpacity:
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			if f < 0 {
				f = 0
			} else if f > 1 {
				f = 1
			}
			dp.numVal, dp.numOK = f, true
		}
	case propDisplay:
		dp.strVal = normalizeDisplay(val)
	case propBoxSizing:
		if strings.EqualFold(strings.TrimSpace(val), "border-box") {
			dp.strVal = "border-box"
		}
	case propPosition:
		switch p := strings.ToLower(strings.TrimSpace(val)); p {
		case "static", "relative", "absolute", "fixed", "sticky":
			dp.strVal = p
		}
	case propZIndex:
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			dp.numVal, dp.numOK = float64(n), true
		}
	case propFlexDirection:
		switch d := strings.ToLower(strings.TrimSpace(val)); d {
		case "row", "column", "row-reverse", "column-reverse":
			dp.strVal = d
		}
	case propFlexWrap:
		switch w := strings.ToLower(strings.TrimSpace(val)); w {
		case "nowrap", "wrap", "wrap-reverse":
			dp.strVal = w
		case "balance":
			dp.strVal = "wrap"
		}
	case propJustifyContent, propAlignContent:
		dp.strVal = normalizeJustify(val)
	case propGridAutoFlow:
		dp.strVal = normalizeAutoFlow(val)
	case propGridAutoCols, propGridAutoRows:
		dp.strVal = strings.TrimSpace(val)
	case propJustifyItems:
		dp.strVal = normalizeAcross(val)
	case propJustifySelf:
		if strings.EqualFold(strings.TrimSpace(val), "auto") {
			dp.strVal = "auto"
		} else {
			dp.strVal = normalizeAcross(val)
		}
	case propAlignItems:
		dp.strVal = normalizeAlign(val)
	case propAlignSelf:
		if strings.EqualFold(strings.TrimSpace(val), "auto") {
			dp.strVal = "auto"
		} else {
			dp.strVal = normalizeAlign(val)
		}
	case propFloat:
		switch f := strings.ToLower(strings.TrimSpace(val)); f {
		case "left", "inline-start":
			dp.strVal = "left"
		case "right", "inline-end":
			dp.strVal = "right"
		case "none":
			dp.strVal = "none"
		}
	case propClear:
		switch c := strings.ToLower(strings.TrimSpace(val)); c {
		case "left", "inline-start":
			dp.strVal = "left"
		case "right", "inline-end":
			dp.strVal = "right"
		case "both", "none":
			dp.strVal = c
		}
	case propFlexGrow, propFlexShrink:
		low := strings.ToLower(strings.TrimSpace(val))
		if low == "unset" || low == "initial" {
			if id == propFlexShrink {
				dp.numVal, dp.numOK = 1, true
			} else {
				dp.numVal, dp.numOK = 0, true
			}
		} else if f, err := strconv.ParseFloat(low, 64); err == nil && f >= 0 {
			dp.numVal, dp.numOK = f, true
		}
	case propFlexBasis:
		dp.lenVal, dp.lenOK = parseLen(val)
	case propOrder:
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			dp.numVal, dp.numOK = float64(n), true
		}
	case propVisibility:
		switch v := strings.ToLower(strings.TrimSpace(val)); v {
		case "visible", "hidden", "collapse":
			dp.strVal = v
		}
	case propUserSelect:
		switch v := strings.ToLower(strings.TrimSpace(val)); v {
		case "auto", "text", "none", "contain", "all":
			dp.strVal = v
		}
	case propPointerEvents:
		switch p := strings.ToLower(strings.TrimSpace(val)); p {
		case "none", "auto", "visible", "fill", "all", "stroke", "painted", "visiblepainted", "visiblefill", "visiblestroke", "bounding-box":
			dp.strVal = p
		}
	case propTransform, propTransformOrigin, propTranslate, propRotate, propScale:
		dp.strVal = strings.TrimSpace(val)
	case propGridTemplateCols, propGridTemplateRows, propGridTemplateAreas,
		propGridColumnStart, propGridColumnEnd,
		propGridRowStart, propGridRowEnd:
		dp.strVal = strings.TrimSpace(val)
		if id != propGridTemplateCols && id != propGridTemplateRows && id != propGridTemplateAreas {
			dp.strVal = GridLine(dp.strVal)
		}
	case propAspectRatio:
		dp.numVal, dp.numOK = parseAspectRatio(val)
	case propAppearance, propAccentColor, propCaretColor, propResize:
		dp.strVal = strings.ToLower(strings.TrimSpace(val))
	case propObjectFit:
		switch f := strings.ToLower(strings.TrimSpace(val)); f {
		case "cover", "contain", "fill", "none", "scale-down":
			dp.strVal = f
		}
	case propTextWrapStyle:
		switch f := strings.ToLower(strings.TrimSpace(val)); f {
		case "auto", "balance", "pretty", "stable":
			dp.strVal = f
		}
	case propContainerType:
		switch f := strings.ToLower(strings.TrimSpace(val)); f {
		case "normal", "inline-size", "size":
			dp.strVal = f
		}
	case propTextIndent:
		if dp.lenVal, dp.lenOK = parseLen(val); !dp.lenOK {
			dp.strVal = val
		}
	case propTextAlign:
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "right", "left", "end", "center", "justify", "-webkit-center", "-webkit-left", "-webkit-right", "match-parent", "-webkit-match-parent", "-internal-center":
			dp.strVal = strings.ToLower(strings.TrimSpace(val))
		default:
			dp.strVal = "start"
		}
	case propVerticalAlign:
		dp.strVal = normalizeVerticalAlign(val)
	case propWhiteSpace:
		dp.strVal = normalizeWhiteSpace(val)
	case propFontStyle:
		dp.strVal = slantOf(val)
	case propFontFamily:
		dp.strVal = firstFamily(val)
	case propBorderTopWidth, propBorderRightWidth, propBorderBottomWidth, propBorderLeftWidth:
		// Pre-parse font-independent border widths (px, rem, keywords, 0).
		low := strings.ToLower(strings.TrimSpace(val))
		switch low {
		case "thin":
			dp.numVal, dp.numOK = 1, true
		case "medium":
			dp.numVal, dp.numOK = 3, true
		case "thick":
			dp.numVal, dp.numOK = 5, true
		case "0":
			dp.numVal, dp.numOK = 0, true
		default:
			if l, ok := parseLen(low); ok && l.Unit != UnitEm && l.Unit != UnitPercent {
				if v, ok := Resolve(l, RootFontSize, -1); ok {
					if v < 0 {
						v = 0
					}
					dp.numVal, dp.numOK = v, true
				}
			}
		}
	}
	return dp
}

func normalizeDisplay(v string) string {
	switch d := strings.ToLower(strings.TrimSpace(v)); d {
	case "block", "inline", "inline-block", "none", "flex", "inline-flex", "grid", "inline-grid",
		"table", "inline-table", "table-row", "table-cell", "table-row-group", "table-header-group", "table-footer-group", "table-caption", "table-column", "table-column-group",
		"list-item", "contents":
		return d
	case "flow-root", "-webkit-box", "-webkit-inline-box":
		return d // see FlowRoot, OldBox
	case "-webkit-flex":
		return "flex"
	case "-webkit-inline-flex":
		return "inline-flex"
	}
	outer, inner, item := "", "", false
	for _, w := range strings.Fields(strings.ToLower(v)) {
		switch w {
		case "block", "inline":
			outer = w
		case "list-item":
			item = true
		case "flow", "flow-root", "flex", "grid", "table", "ruby":
			inner = w
		}
	}
	switch {
	case item && outer != "inline" && inner == "flow-root":
		return "flow-root list-item"
	case item && outer != "inline":
		return "list-item"
	case inner == "flow" && outer == "", inner == "ruby" && outer == "block", inner == "flow" && outer == "block":
		return "block"
	case inner == "flow" || inner == "ruby" || inner == "":
		return "inline"
	case outer != "inline":
		return inner
	case inner == "flow-root":
		return "inline-block"
	}
	return "inline-" + inner
}

// slantOf is font-style as "italic" or "normal": no font here is oblique by
// some degrees.
func slantOf(v string) string {
	f := strings.Fields(strings.ToLower(v))
	if len(f) > 0 && (f[0] == "italic" || f[0] == "oblique" && (len(f) == 1 || numberLen(f[1]) == 0 || strings.Trim(f[1][:numberLen(f[1])], "0.+-") != "")) {
		return "italic"
	}
	return "normal"
}

// ownDisplay is what display d comes to on n: buttons and fields are boxes of
// their own, and what has nothing in it that could stand without it is gone
// with display: contents.
func ownDisplay(n *dom.Node, d string) string {
	switch n.Tag {
	case "input", "select", "textarea", "meter", "progress":
		if d == "contents" {
			return "none"
		}
	case "button":
	case "svg":
		if d == "contents" && (n.Parent == nil || n.Parent.Tag != "svg" && n.Parent.Tag != "g") {
			return "none"
		}
		return d
	case "img", "br", "video", "audio", "iframe", "canvas", "object", "embed", "wbr":
		if d == "contents" {
			return "none"
		}
		return d
	default:
		return d
	}
	switch d {
	case "inline", "table-row", "table-cell", "table-row-group", "table-header-group", "table-footer-group", "table-caption", "table-column", "table-column-group", "inline-table":
		return "inline-block"
	case "table", "list-item":
		return "block"
	}
	return d
}

// spaceNames are the values of white-space by what becomes of spaces, and of
// lines: wrap or nowrap.
var spaceNames = map[string][2]string{
	"normal": {"collapse", "wrap"}, "nowrap": {"collapse", "nowrap"}, "pre": {"preserve", "nowrap"}, "pre-wrap": {"preserve", "wrap"},
	"pre-line": {"preserve-breaks", "wrap"}, "break-spaces": {"break-spaces", "wrap"},
}

// spaceParts takes white-space apart.
func spaceParts(v string) (how, wrap string) {
	low := strings.ToLower(strings.TrimSpace(v))
	if p, ok := spaceNames[low]; ok {
		return p[0], p[1]
	}
	how, wrap = "collapse", "wrap"
	for _, w := range strings.Fields(low) {
		switch w {
		case "wrap", "nowrap":
			wrap = w
		case "collapse", "preserve", "preserve-breaks", "preserve-spaces", "break-spaces":
			how = w
		}
	}
	return how, wrap
}

// spaceName is what a Style says for both parts.
func spaceName(how, wrap string) string {
	if how != "collapse" && how != "preserve-breaks" {
		how = "preserve"
	}
	for name, p := range spaceNames {
		if p == [2]string{how, wrap} {
			return name
		}
	}
	return "nowrap"
}

// GridLine writes a line of a grid in the usual order: span, the number, the name.
func GridLine(v string) string {
	words := strings.Fields(v)
	if len(words) < 2 || strings.ContainsAny(v, "(\\") {
		if strings.EqualFold(v, "auto") {
			return "auto"
		}
		return v
	}
	var span, number, name string
	for _, w := range words {
		if n, err := strconv.Atoi(w); err == nil {
			number = strconv.Itoa(n)
		} else if strings.EqualFold(w, "span") {
			span = "span"
		} else {
			name = w
		}
	}
	if span != "" && number == "1" && name != "" {
		number = ""
	}
	return said(span, number, name)
}

func normalizeWhiteSpace(v string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "pre", "nowrap", "pre-wrap", "pre-line":
		return v
	case "break-spaces", "preserve":
		return "pre-wrap"
	case "preserve nowrap":
		return "pre"
	case "preserve-breaks":
		return "pre-line"
	}
	return "normal"
}

func normalizeVerticalAlign(v string) string {
	switch va := strings.ToLower(strings.TrimSpace(v)); va {
	case "baseline", "top", "middle", "bottom", "sub", "super", "text-top", "text-bottom", "inherit":
		return va
	default:
		if _, ok := parseLen(va); ok {
			return va
		}
	}
	return ""
}

// overflowSafe takes the safe or unsafe in front of an alignment away. Only
// what it returns as safe stays with the value: the layout then doesn't move
// anything out at the start (layout.aligned).
func overflowSafe(v string) (rest, safe string) {
	v = strings.Join(strings.Fields(strings.ToLower(v)), " ")
	if rest, ok := strings.CutPrefix(v, "safe "); ok {
		return rest, "safe "
	}
	return strings.TrimPrefix(v, "unsafe "), ""
}

// normalizeAutoFlow is grid-auto-flow as "row", "column", "row dense" or
// "column dense".
func normalizeAutoFlow(v string) string {
	flow, dense := "", ""
	for _, w := range strings.Fields(strings.ToLower(v)) {
		switch {
		case (w == "row" || w == "column") && flow == "":
			flow = w
		case w == "dense" && dense == "":
			dense = " dense"
		default:
			return ""
		}
	}
	if flow == "" && dense == "" {
		return ""
	}
	return or(flow, "row") + dense
}

func normalizeJustify(v string) string {
	d, safe := overflowSafe(v)
	switch how := positionOf(d); how {
	case "flex-start", "center", "flex-end":
		return safe + how
	}
	switch d {
	case "baseline", "first baseline":
		return "flex-start"
	case "last baseline":
		return "flex-end"
	case "normal", "stretch":
		return "normal"
	case "space-between", "space-around", "space-evenly":
		return d
	}
	return ""
}

// positionOf is where a word puts something: flex-start, center, flex-end, or
// "" if it says something else.
func positionOf(d string) string {
	switch d {
	case "flex-start", "flow-start", "start", "self-start", "left":
		return "flex-start"
	case "center", "anchor-center":
		return "center"
	case "flex-end", "flow-end", "end", "self-end", "right":
		return "flex-end"
	}
	return ""
}

// normalizeAcross is normalizeAlign for justify-items and justify-self, whose
// words may be about the direction of the item, or none.
func normalizeAcross(v string) string {
	if f := strings.Fields(strings.ToLower(v)); len(f) < 3 && slices.Contains(f, "legacy") {
		f = slices.DeleteFunc(f, func(w string) bool { return w == "legacy" })
		if v = "normal"; len(f) == 1 {
			v = f[0]
		}
	}
	switch d, safe := overflowSafe(v); d {
	case "left", "right", "self-start", "self-end":
		return safe + d
	}
	return normalizeAlign(v)
}

// Across is how, a value of justify-items or justify-self, counted from the
// left: rtl is the direction of the box around the item, own that of the item.
func Across(how string, rtl, own bool) string {
	d, safe := overflowSafe(how)
	switch d {
	case "left":
		d, rtl = "flex-start", false
	case "right":
		d, rtl = "flex-end", false
	case "self-start":
		d, rtl = "flex-start", own
	case "self-end":
		d, rtl = "flex-end", own
	case "baseline":
		d = "flex-start"
	}
	if rtl && d == "flex-start" {
		d = "flex-end"
	} else if rtl && d == "flex-end" {
		d = "flex-start"
	}
	return safe + d
}

func normalizeAlign(v string) string {
	d, safe := overflowSafe(v)
	if how := positionOf(d); how != "" {
		return safe + how
	}
	switch d {
	case "stretch", "normal":
		return "stretch"
	case "baseline", "first baseline":
		return "baseline"
	case "last baseline":
		return "flex-end"
	}
	return ""
}
