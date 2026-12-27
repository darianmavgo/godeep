package devtools

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

// asOrdered is v, in JSON, with the names of its objects as they are in first, and the
// others after them. In "a/b" the name b has that place in what is in a.
func asOrdered(v any, first []string) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var all any
	if d.Decode(&all) != nil {
		return b
	}
	at := map[string]int{}
	for i, k := range first {
		at[k] = i + 1
	}
	var out bytes.Buffer
	put := func(v any) {
		b, _ := json.Marshal(v)
		out.Write(b)
	}
	var write func(v any, in string)
	write = func(v any, in string) {
		switch v := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.SortFunc(keys, func(a, b string) int {
				switch i, k := cmp.Or(at[in+"/"+a], at[a]), cmp.Or(at[in+"/"+b], at[b]); {
				case i != 0 && k != 0:
					return i - k
				case i != k:
					return k - i // the one that isn't in first is 0
				}
				return strings.Compare(a, b)
			})
			out.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					out.WriteByte(',')
				}
				put(k)
				out.WriteByte(':')
				write(v[k], k)
			}
			out.WriteByte('}')
		case []any:
			out.WriteByte('[')
			for i, x := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				write(x, in)
			}
			out.WriteByte(']')
		default:
			put(v)
		}
	}
	write(all, "")
	return out.Bytes()
}

// highlightOrder is that of InspectorHighlight::AsProtocolValue and of what it calls.
// The names of the areas of a grid are in no order there.
var highlightOrder = strings.Fields(`highlights highlight gridHighlights paths path fillColor outlineColor
	showRulers showExtensionLines highlight/showAccessibilityInfo colorFormat distanceInfo boxes content elementInfo tagName idValue className nodeWidth nodeHeight
	isKeyboardFocusable accessibleName accessibleRole layoutObjectName style contrast isLockedAncestor isLocked showAccessibilityInfo
	fontSize fontWeight backgroundColor backgroundColorUnclampedRgba backgroundColorCssText contrastAlgorithm textOpacity
	color-unclamped-rgba color-css-text color font-family font-size line-height padding margin background-color-unclamped-rgba background-color-css-text background-color
	gridInfo rotationAngle writingMode columnTrackSizes rowTrackSizes rows rowGaps writingModeRoot columns columnGaps
	positiveRowLineNumberPositions positiveColumnLineNumberPositions negativeRowLineNumberPositions negativeColumnLineNumberPositions
	areaNames rowLineNameOffsets columnLineNameOffsets gridBorder gridHighlightConfig isPrimaryGrid
	x y name computedSize authoredSize gridBorderDash rowLineDash columnLineDash showGridExtensionLines showPositiveLineNumbers showNegativeLineNumbers
	showAreaNames showLineNames gridBorderColor rowLineColor columnLineColor rowGapColor columnGapColor rowHatchColor columnHatchColor areaBorderColor gridBackgroundColor
	flexInfo containerBorder lines itemBorder baseline baseSize isHorizontalFlow boxSizing baseSizePath flexItemHighlightConfig isReverse alignItemsStyle mainGap crossGap flexContainerHighlightConfig
	lineSeparator itemSeparator mainDistributedSpace crossDistributedSpace rowGapSpace columnGapSpace crossAlignment
	baseSizeBox baseSizeBorder flexibilityArrow hatchColor pattern flexItemInfo containerQueryInfo imcbInfo`)
