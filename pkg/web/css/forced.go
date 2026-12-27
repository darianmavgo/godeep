package css

import (
	"image/color"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Forced colors: a page shows only the few colors that its reader has chosen for all of
// them. Here it is the developer tools that ask for it (Emulation.setEmulatedMedia), and
// the colors are Chromium's for that.

// forcing is what a Style keeps of it.
type forcing struct {
	off    bool   // adjust isn't auto
	adjust string // forced-color-adjust
	scheme bool   // color-scheme is light dark for that
	plain  bool   // accent-color is none of the system's
	ink    string // the color that text is forced to
	name   string // the system color that color is, or ""
}

func (s *Screen) forces() bool {
	return s != nil && s.As != nil && s.As.Is["forced-colors"] == "active"
}

// forcedColors are the system colors then, for light and for dark ones.
var forcedColors = func() [2]map[string]uint32 {
	var l [2]map[string]uint32
	for i, of := range [2][7]uint32{ // canvas, text, disabled, highlight, text on that, links
		{0xffffff, 0x000000, 0x600000, 0x37006e, 0xffffff, 0x00009f},
		{0x000000, 0xffffff, 0x3ff23f, 0x1aebff, 0x000000, 0xffff00},
	} {
		l[i] = map[string]uint32{}
		for at, names := range [6]string{
			"canvas field buttonface buttonhighlight buttonshadow threedface activecaption appworkspace background inactivecaption infobackground menu scrollbar window",
			"canvastext fieldtext buttontext buttonborder activeborder inactiveborder threeddarkshadow threedhighlight threedlightshadow threedshadow windowframe captiontext infotext menutext windowtext",
			"graytext", "highlight", "highlighttext", "linktext visitedtext activetext",
		} {
			for name := range strings.FieldsSeq(names) {
				l[i][name] = of[at]
			}
		}
		for _, name := range []string{"accentcolor", "accentcolortext", "selecteditem", "selecteditemtext", "mark", "marktext", "inactivecaptiontext"} {
			l[i][name] = systemColors[name]
		}
	}
	return l
}()

// behindSystem are the backgrounds that go with a system color as the text's.
var behindSystem = map[string]string{
	"accentcolor": "accentcolortext", "accentcolortext": "accentcolor", "activetext": "canvas", "linktext": "canvas", "visitedtext": "canvas",
	"buttonborder": "buttonface", "buttonface": "buttontext", "buttontext": "buttonface", "canvas": "canvastext", "canvastext": "canvas",
	"field": "fieldtext", "fieldtext": "field", "highlight": "highlighttext", "highlighttext": "highlight", "mark": "marktext", "marktext": "mark",
	"selecteditem": "selecteditemtext", "selecteditemtext": "selecteditem",
}

func (s *Screen) forcedColor(name string) (color.NRGBA, bool) {
	i := 0
	if s.Dark {
		i = 1
	}
	rgb, ok := forcedColors[i][strings.ToLower(strings.TrimSpace(name))]
	return fromRGB(rgb), ok
}

// Canvas is the color of a page that says none.
func (st *Style) Canvas() color.NRGBA {
	switch {
	case st == nil:
	case st.forced != nil:
		c, _ := st.on.forcedColor("canvas")
		return c
	case st.UsedDarkScheme:
		return color.NRGBA{18, 18, 18, 255}
	}
	return color.NRGBA{255, 255, 255, 255}
}

// System is the color name of the system where st has those only, and false elsewhere.
func (st *Style) System(name string) (color.NRGBA, bool) {
	if st == nil || st.forced == nil || st.forced.off {
		return color.NRGBA{}, false
	}
	return st.on.forcedColor(name)
}

// Forced reports whether st has the few colors only.
func (st *Style) Forced() bool { return st != nil && st.forced != nil }

// forcedLook is what the browser itself has forced for an element.
type forcedLook struct {
	ink, back, border, outline string
	solid                      bool // its own background is not see-through
}

func forcedLookOf(n *dom.Node, part string) (l forcedLook) {
	if part != "" {
		if part == "placeholder" {
			l.ink = "graytext"
		}
		return l
	}
	if n.NS != "" {
		return l
	}
	off, focus := n.HasAttr("disabled"), matchPseudo(&Pseudo{Name: "focus"}, n, nil)
	if matchPseudo(&Pseudo{Name: "focus-visible"}, n, nil) {
		l.outline = "highlight"
	}
	field := func() {
		if l.border == "" {
			l.border = "buttontext"
		}
		l.back, l.ink, l.solid = "canvas", "canvastext", true
		if focus {
			l.border = "highlight"
		}
	}
	button := func() {
		l.back, l.border, l.ink, l.solid = "buttonface", "buttonborder", "buttontext", true
		if off {
			l.border, l.ink = "graytext", "graytext"
		} else if focus {
			l.border = "highlight"
		}
	}
	switch n.Tag {
	case "a", "area":
		if n.HasAttr("href") {
			l.ink = "linktext"
		}
	case "fieldset":
		l.border = "canvastext"
	case "mark":
		l.back, l.ink = "yellow", "black"
	case "summary":
		if n.Parent != nil && n.Parent.Tag == "details" {
			l.ink = "linktext"
		}
	case "button":
		button()
	case "select":
		l.border = "canvastext"
		if field(); off {
			l.border, l.ink = "graytext", "graytext"
		}
	case "textarea", "input":
		kind := strings.ToLower(n.Get("type"))
		if n.Tag == "input" && slices.Contains([]string{"button", "submit", "reset"}, kind) {
			button()
			break
		}
		field()
		if off && (n.Tag == "textarea" || slices.Contains(textKinds, kind)) {
			l.back, l.border, l.ink = "buttonface", "graytext", "graytext"
		} else if off || slices.Contains([]string{"checkbox", "radio", "range", "file", "image", "hidden"}, kind) {
			l.solid = false
		}
	}
	return l
}

// textKinds are the types of an input that are gray when it is off, if they are written.
var textKinds = strings.Fields("text password email number tel url search date month week time datetime-local")

// forcedText are computed values that are forced and aren't colors.
func (st *Style) forcedText(prop string) (string, bool) {
	if st == nil || st.forced == nil {
		return "", false
	}
	switch f := st.forced; {
	case prop == "forced-color-adjust":
		return f.adjust, true
	case prop == "color-scheme" && f.scheme:
		return "light dark", true
	case prop == "accent-color" && f.plain && !f.off:
		return "auto", true
	}
	return "", false
}

// forceable are the properties whose colors become the text's.
var forceable = []propID{propTextFill, propTextStrokeColor, propTextEmphasisColor, propDecorationColor, propColumnRuleColor, propCaretColor, propFill, propStroke}

// force gives st, the style of n or a part of it, the colors that are forced. text gives
// what is declared for a property and whether the browser did, and put declares something else.
func (st *Style) force(n *dom.Node, part string, parent *Style, text func(propID) (v string, ours, ok bool), put func(id propID, v string)) {
	if !st.on.forces() {
		return
	}
	f := &forcing{ink: "canvastext", adjust: "auto"}
	if parent.forced != nil {
		*f = *parent.forced
		f.plain = false
	}
	st.forced = f
	if v, _, ok := text(propForcedAdjust); ok {
		f.adjust = strings.ToLower(strings.TrimSpace(v))
	} else if part == "" && n.Tag == "svg" {
		f.adjust = "preserve-parent-color"
	} else if part == "" && n.Tag == "input" && strings.EqualFold(n.Get("type"), "color") {
		f.adjust = "none"
	} else if part == "" && n.NS == "svg" && strings.EqualFold(n.Tag, "foreignObject") {
		f.adjust = "auto"
	}
	f.off = f.adjust != "auto"
	if _, _, ok := text(propColorScheme); ok || !f.off {
		f.scheme = !f.off
	}
	look := forcedLookOf(n, part)
	if look.ink != "" {
		f.ink = look.ink
	}
	is := func(name string) string { // the color of that name as text
		c, ok := st.on.forcedColor(name)
		if !ok {
			c, _, _ = ParseColor(name)
		}
		return "#" + hex6(c)
	}
	// What says a system color has the forced one, whatever else.
	system := func(id propID) (name string) {
		v, _, ok := text(id)
		if !ok {
			return ""
		}
		v = strings.ToLower(strings.TrimSpace(v))
		if _, ok = st.on.forcedColor(v); !ok {
			return ""
		}
		put(id, is(v))
		return v
	}
	if v, _, ok := text(propColor); ok && !strings.EqualFold(strings.TrimSpace(v), "currentcolor") {
		f.name = system(propColor)
	}
	if !f.off && f.name == "" {
		put(propColor, is(f.ink))
	}
	ink := is(f.ink)
	if f.name != "" {
		ink = is(f.name)
	}
	sides := [4]propID{propBorderTopColor, propBorderRightColor, propBorderBottomColor, propBorderLeftColor}
	if f.off {
		for _, id := range append(append([]propID{propBackgroundColor, propBorderColor, propOutlineColor, propAccentColor}, sides[:]...), forceable...) {
			system(id)
		}
		return
	}
	if system(propBackgroundColor) == "" {
		v, ours, ok := text(propBackgroundColor)
		back := "canvas"
		if look.back != "" {
			back = look.back
		}
		if name := behindSystem[f.name]; name != "" {
			back = name
		}
		alpha := uint8(0)
		if c, current, known := parsePlainColor(v, st.UsedDarkScheme, st.Color); ok && current {
			alpha = 255
		} else if ok && known {
			alpha = c.A
		}
		if look.solid && (!ok || ours) {
			alpha = 255
		}
		c, known := st.on.forcedColor(back)
		if !known {
			c, _, _ = ParseColor(back)
		}
		put(propBackgroundColor, "rgba("+strconv.Itoa(int(c.R))+", "+strconv.Itoa(int(c.G))+", "+strconv.Itoa(int(c.B))+", "+strconv.FormatFloat(float64(alpha)/255, 'g', 4, 64)+")")
	}
	border := ink
	if look.border != "" {
		border = is(look.border)
	}
	all := system(propBorderColor) != ""
	for _, id := range sides {
		if _, _, own := text(id); system(id) == "" && (own || !all) {
			put(id, border)
		}
	}
	if system(propOutlineColor) == "" {
		if look.outline != "" {
			put(propOutlineColor, is(look.outline))
		} else {
			put(propOutlineColor, ink)
		}
	}
	for _, id := range forceable {
		v, _, ok := text(id)
		if v = strings.ToLower(strings.TrimSpace(v)); !ok || v == "none" || v == "auto" || v == "transparent" && id == propTextFill || strings.HasPrefix(v, "url(") || strings.HasPrefix(v, "context-") || system(id) != "" {
			continue
		}
		put(id, ink)
	}
	if system(propAccentColor) == "" {
		f.plain = true
		put(propAccentColor, "auto")
	}
	put(propBoxShadow, "none")
	put(propTextShadow, "none")
	if v, _, ok := text(propBackgroundImage); ok && !strings.Contains(strings.ToLower(v), "url(") {
		put(propBackgroundImage, "none")
	}
	put(propColorScheme, "light dark")
	st.UsedDarkScheme = st.on.Dark
}

func hex6(c color.NRGBA) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 0, 6)
	for _, v := range [3]uint8{c.R, c.G, c.B} {
		b = append(b, digits[v>>4], digits[v&15])
	}
	return string(b)
}
