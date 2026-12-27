package css

import (
	"slices"
	"strconv"
	"strings"
)

// Anchor is what a style says of anchors: boxes that others, which are out of
// the flow, are placed by (CSS Anchor Positioning).
type Anchor struct {
	Names            []string // anchor-name
	Scope            []string // anchor-scope; "all" is every name
	To               string   // position-anchor: a name, "auto", or "" if it isn't said
	Area             string   // position-area, "" for none
	Try              []Try    // position-try-fallbacks
	CenterX, CenterY bool     // justify-self and align-self: anchor-center
}

// Try is one of the places to try if the first has too little room.
type Try struct {
	FlipX, FlipY, FlipStart bool
	Area                    string
	Set                     []Decl // of a @position-try rule
	Gone                    bool   // there is no such rule
}

// Equal reports whether a and b, which may be nil, place boxes alike.
func (a *Anchor) Equal(b *Anchor) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a == b || a.To == b.To && a.Area == b.Area && a.CenterX == b.CenterX && a.CenterY == b.CenterY && slices.Equal(a.Names, b.Names) && slices.Equal(a.Scope, b.Scope) &&
		slices.EqualFunc(a.Try, b.Try, func(x, y Try) bool {
			return x.FlipX == y.FlipX && x.FlipY == y.FlipY && x.FlipStart == y.FlipStart && x.Area == y.Area && x.Gone == y.Gone && slices.Equal(x.Set, y.Set)
		})
}

// anchorProps are the properties that Anchor holds.
var anchorProps = [...]propID{propAnchorName, propAnchorScope, propPositionAnchor, propPositionArea, propPositionTry, propJustifySelf, propAlignSelf}

// setAnchor sets the part of st's anchors that the property id is about.
func (st *Style) setAnchor(id propID, val string, tries map[string][]Decl) {
	val = strings.TrimSpace(val)
	low := strings.ToLower(val)
	a := Anchor{}
	if st.Anchor != nil {
		a = *st.Anchor
	}
	switch id {
	case propAnchorName, propAnchorScope:
		var names []string
		if low != "none" {
			for _, name := range splitTopCommas(val) {
				if name = strings.TrimSpace(name); strings.HasPrefix(name, "--") && len(strings.Fields(name)) == 1 {
					names = append(names, name)
				} else if id == propAnchorScope && low == "all" {
					names = append(names, low)
				} else {
					return
				}
			}
		}
		if id == propAnchorName {
			a.Names = names
		} else {
			a.Scope = names
		}
	case propPositionAnchor:
		switch {
		case low == "auto" || low == "none":
			a.To = low
		case low == "normal":
			a.To = ""
		case strings.HasPrefix(val, "--"):
			a.To = val
		default:
			return
		}
	case propPositionArea:
		if low == "none" {
			a.Area = ""
		} else if _, _, ok := AreaSpans(low); ok {
			a.Area = low
		} else {
			return
		}
	case propPositionTry:
		a.Try = nil
		if low == "none" {
			break
		}
		for _, one := range splitTopCommas(val) {
			t, words := Try{}, strings.Fields(one)
			if _, _, ok := AreaSpans(strings.ToLower(one)); ok {
				t.Area, words = strings.ToLower(strings.TrimSpace(one)), nil
			}
			for _, w := range words {
				switch lw := strings.ToLower(w); {
				case lw == "flip-block" || lw == "flip-y":
					t.FlipY = true
				case lw == "flip-inline" || lw == "flip-x":
					t.FlipX = true
				case lw == "flip-start":
					t.FlipStart = true
				case strings.HasPrefix(w, "--"):
					set, ok := tries[w]
					t.Set, t.Gone = set, !ok
				default:
					return
				}
			}
			a.Try = append(a.Try, t)
		}
	case propJustifySelf:
		a.CenterX = strings.HasSuffix(low, "anchor-center")
	case propAlignSelf:
		a.CenterY = strings.HasSuffix(low, "anchor-center")
	}
	st.Anchor = &a
	if a.Equal(&Anchor{}) {
		st.Anchor = nil
	}
}

// copyAnchor sets the part that the property id is about to what it is in from.
func (st *Style) copyAnchor(id propID, from *Style) {
	var a, f Anchor
	if st.Anchor != nil {
		a = *st.Anchor
	}
	if from.Anchor != nil {
		f = *from.Anchor
	}
	switch id {
	case propAnchorName:
		a.Names = f.Names
	case propAnchorScope:
		a.Scope = f.Scope
	case propPositionAnchor:
		a.To = f.To
	case propPositionArea:
		a.Area = f.Area
	case propPositionTry:
		a.Try = f.Try
	case propJustifySelf:
		a.CenterX = f.CenterX
	case propAlignSelf:
		a.CenterY = f.CenterY
	}
	st.Anchor = &a
	if a.Equal(&Anchor{}) {
		st.Anchor = nil
	}
}

// Trying is st with what t says instead.
func (st *Style) Trying(t Try) *Style {
	if t.Area == "" && len(t.Set) == 0 {
		return st
	}
	cp := *st
	if t.Area != "" {
		cp.setAnchor(propPositionArea, t.Area, nil)
	}
	for _, d := range t.Set {
		id := propByName[d.Prop]
		val := resolveVars(d.Value, st.Vars, 0)
		if at := slices.Index(anchorProps[:], id); at >= 0 {
			cp.setAnchor(id, val, nil)
			switch d.Prop {
			case "justify-self":
				cp.JustifySelf = selfAlign(val, cp.JustifySelf)
			case "align-self":
				cp.AlignSelf = selfAlign(val, cp.AlignSelf)
			}
			continue
		}
		var to *Length
		switch id {
		case propTop:
			to = &cp.Top
		case propRight:
			to = &cp.Right
		case propBottom:
			to = &cp.Bottom
		case propLeft:
			to = &cp.Left
		case propWidth:
			to = &cp.Width
		case propHeight:
			to = &cp.Height
		case propMinWidth:
			to = &cp.MinWidth
		case propMinHeight:
			to = &cp.MinHeight
		case propMaxWidth:
			to = &cp.MaxWidth
		case propMaxHeight:
			to = &cp.MaxHeight
		case propMarginTop:
			to = &cp.Margin[0]
		case propMarginRight:
			to = &cp.Margin[1]
		case propMarginBottom:
			to = &cp.Margin[2]
		case propMarginLeft:
			to = &cp.Margin[3]
		default:
			continue
		}
		if l, ok := parseLen(val); ok {
			*to = l
		} else if strings.EqualFold(strings.TrimSpace(val), "none") {
			*to = Length{}
		}
	}
	return &cp
}

func selfAlign(val, was string) string {
	val = strings.ToLower(strings.TrimSpace(val))
	if val == "auto" {
		return val
	}
	return or(normalizeAcross(val), was)
}

// parseTry reads the name and the block of a @position-try rule.
func parseTry(prelude, body string) (name string, set []Decl) {
	name = strings.TrimSpace(prelude)
	if !strings.HasPrefix(name, "--") || len(strings.Fields(name)) != 1 {
		return "", nil
	}
	order := 0
	return name, parseDecls(body, &order)
}

// AreaSpans are the columns and rows, of the three that an anchor makes of the
// box around it, that a position-area takes: start, center, end, span-start,
// span-end or all.
func AreaSpans(v string) (x, y string, ok bool) {
	words := strings.Fields(v)
	if len(words) == 0 || len(words) > 2 {
		return "", "", false
	}
	var spans [2]string
	var axes [2]int // 1 is x, 2 is y, 0 is either
	for i, w := range words {
		span := strings.HasPrefix(w, "span-") && w != "span-all"
		w = strings.TrimPrefix(w, "span-")
		w = strings.TrimPrefix(w, "self-")
		for _, side := range [...]struct {
			name string
			axis int
		}{{"x-", 1}, {"y-", 2}, {"inline-", 1}, {"block-", 2}} {
			if rest, ok := strings.CutPrefix(w, side.name); ok {
				axes[i], w = side.axis, strings.TrimPrefix(rest, "self-")
				if w != "start" && w != "end" {
					return "", "", false
				}
				break
			}
		}
		switch w {
		case "left", "right":
			axes[i] = 1
		case "top", "bottom":
			axes[i] = 2
		}
		switch w {
		case "left", "top", "start":
			w = "start"
		case "right", "bottom", "end":
			w = "end"
		case "center", "all":
			if span {
				return "", "", false
			}
		default:
			return "", "", false
		}
		if span {
			w = "span-" + w
		}
		spans[i] = w
	}
	if len(words) == 1 {
		switch axes[0] {
		case 1:
			return spans[0], "all", true
		case 2:
			return "all", spans[0], true
		}
		return spans[0], spans[0], true
	}
	if axes[0] != 0 && axes[0] == axes[1] {
		return "", "", false
	}
	if axes[0] == 1 || axes[1] == 2 {
		return spans[0], spans[1], true
	}
	return spans[1], spans[0], true // the block axis is said first
}

// IsArea reports whether v is a value of position-area.
func IsArea(v string) bool {
	low := strings.ToLower(strings.TrimSpace(v))
	_, _, ok := AreaSpans(low)
	return ok || low == "none"
}

// isTied reports whether a value has anchor() or anchor-size() in it.
func isTied(s string) bool {
	if len(s) < 8 || s[len(s)-1] != ')' {
		return false
	}
	low := strings.ToLower(s)
	return strings.Contains(low, "anchor(") || strings.Contains(low, "anchor-size(")
}

// Untie is l with pixels for its anchor() and anchor-size(). at says where a
// side of an anchor is, and size how large one is; name is "" for the one that
// the element goes by. It is not ok if l asks for what there isn't and doesn't
// say what to do then.
func (l Length) Untie(at, size func(name, what string) (float64, bool)) (Length, bool) {
	if l.Unit != UnitAnchor {
		return l, true
	}
	s, ok := untie(l.Expr, at, size, 0)
	if !ok {
		return Length{}, false
	}
	return parseLen(s)
}

func untie(s string, at, size func(name, what string) (float64, bool), depth int) (string, bool) {
	if depth > 8 {
		return "", false
	}
	var out strings.Builder
	for {
		low := strings.ToLower(s)
		i, open, f := strings.Index(low, "anchor("), 7, at
		if j := strings.Index(low, "anchor-size("); j >= 0 && (i < 0 || j < i) {
			i, open, f = j, 12, size
		}
		if i < 0 {
			return out.String() + s, true
		}
		out.WriteString(s[:i])
		s = s[i+open:]
		end, deep := -1, 1
		for k := 0; k < len(s) && end < 0; k++ {
			switch s[k] {
			case '(':
				deep++
			case ')':
				if deep--; deep == 0 {
					end = k
				}
			}
		}
		if end < 0 {
			return "", false
		}
		args := splitTopCommas(s[:end])
		s = s[end+1:]
		name, what := "", ""
		for _, w := range tokenize(args[0]) {
			if strings.HasPrefix(w, "--") {
				name = w
			} else {
				what = strings.ToLower(w)
			}
		}
		if v, ok := f(name, what); ok {
			out.WriteString(strconv.FormatFloat(v, 'f', -1, 64) + "px")
			continue
		}
		if len(args) < 2 {
			return "", false
		}
		other, ok := untie(strings.TrimSpace(strings.Join(args[1:], ",")), at, size, depth+1)
		if !ok {
			return "", false
		}
		out.WriteString(other)
	}
}

// Default is the name of the anchor that is meant if none is said: "" is the
// element that showed the popover, and "none" is none.
func (a *Anchor) Default() string {
	switch {
	case a == nil || a.To == "" && a.Area == "" || a.To == "none":
		return "none"
	case a.To == "auto":
		return ""
	}
	return a.To
}
