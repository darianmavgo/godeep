package css

import (
	"image/color"
	"strings"
)

// The lines of a Decoration.
const (
	Underline uint8 = 1 << iota
	Overline
	LineThrough
)

// Decoration are the lines that an element draws along the text in it.
type Decoration struct {
	Lines    uint8
	Style    string // empty for solid
	Color    color.NRGBA
	HasColor bool   // else they have the color of the text of the element
	Thick    Length // auto if it goes by the font
}

// decorationParts takes text-decoration apart, or a part of it.
func decorationParts(val string) (line, style, col, thick string) {
	line, style, col, thick = "", "solid", "currentcolor", "auto"
	for _, tok := range tokenize(val) {
		switch low := strings.ToLower(tok); low {
		case "none", "underline", "overline", "line-through", "blink":
			line = strings.TrimSpace(line + " " + low)
		case "solid", "double", "dotted", "dashed", "wavy":
			style = low
		case "auto", "from-font":
			thick = low
		default:
			if _, ok := parseLen(tok); ok {
				thick = tok
			} else {
				col = tok
			}
		}
	}
	return or(line, "none"), style, col, thick
}

var decorationProps = []string{"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"}

func expandDecoration(val string, imp bool, order *int, out *[]Decl) {
	if strings.Contains(val, "var(") {
		emitWhole("text-decoration", decorationProps, val, imp, order, out)
		return
	}
	line, style, col, thick := decorationParts(val)
	for i, v := range []string{line, style, col, thick} {
		emit(decorationProps[i], v, imp, order, out)
	}
}

// decorationLines reads text-decoration-line.
func decorationLines(val string) (lines uint8) {
	for _, tok := range strings.Fields(strings.ToLower(val)) {
		switch tok {
		case "underline":
			lines |= Underline
		case "overline":
			lines |= Overline
		case "line-through":
			lines |= LineThrough
		}
	}
	return lines
}

// decorationText is what a script reads of the lines.
func decorationText(lines uint8) string {
	var out []string
	for i, name := range []string{"underline", "overline", "line-through"} {
		if lines&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return or(strings.Join(out, " "), "none")
}
