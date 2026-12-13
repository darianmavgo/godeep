// Package style parses godeep style sheets (.gss): the look of the OS, the
// window manager's colors, borders, gaps and bar, and the terminals' font
// and palette, as data instead of Go code (docs/os/StyleSheets.md).
//
// The syntax is a small subset of CSS:
//
//	/* comment */
//	@name "omarchy-tokyo-night";
//	:root { --accent: #7aa2f7; }
//	window { border-width: 2px; border-color: #595959aa; }
//	window:focus { border-color: var(--accent); }
//
// Unlike CSS, the selectors and properties are a fixed list (Schema) and
// every value is checked against its type when the sheet is parsed, so a
// typo is an error, not a rule that silently does nothing. A later
// declaration overrides an earlier one, and "sel:state" falls back to "sel"
// for anything it doesn't set. Pure logic: no I/O, safe for any input
// (FuzzParse).
package style

import (
	"fmt"
	"image/color"
	"sort"
	"strconv"
	"strings"
)

// Kind is the type of a property's value.
type Kind int

const (
	Color   Kind = iota // one color: #rgb, #rgba, #rrggbb, #rrggbbaa, or transparent
	Colors              // one or two colors (a gradient, first to second)
	Length              // a length: 12px, 9pt, or 0
	String              // a quoted string
	Keyword             // one of the words in Prop.Words
	Shadow              // none, or a length (the offset) and a color
)

// Prop describes one property.
type Prop struct {
	Kind  Kind
	Words []string // the allowed words, for Keyword
	Doc   string
}

var (
	colorP  = func(doc string) Prop { return Prop{Kind: Color, Doc: doc} }
	lengthP = func(doc string) Prop { return Prop{Kind: Length, Doc: doc} }
	showP   = Prop{Kind: Keyword, Words: []string{"show", "none"}, Doc: "show or none"}
)

// Schema is every selector and the properties it takes. A selector with a
// state (window:focus) falls back to its base (window) for what it doesn't
// set, so it only lists the properties a state can change.
var Schema = map[string]map[string]Prop{
	"desktop": {
		"background":       {Kind: Colors, Doc: "the desktop; two colors are a top-to-bottom gradient"},
		"background-image": {Kind: String, Doc: "wallpaper; godeep_isometric.webp (or .jpeg) and mars-sunrise are drawn, any other name stays the solid background unless a picture of that name is in godeep.db"},
		"hint":             {Kind: String, Doc: "text at the bottom of the desktop"},
		"hint-color":       colorP("its color"),
	},
	"window": {
		"background":       colorP("behind a window's content when its tile is larger than its surface"),
		"border-width":     lengthP("border width"),
		"border-color":     colorP("idle border; a translucent one is blended over the desktop background"),
		"corner-radius":    lengthP("rounded window corners; 0 is square"),
		"gaps-in":          lengthP("gap between tiled windows (each side)"),
		"gaps-out":         lengthP("gap between tiled windows and the screen edge"),
		"layout":           {Kind: Keyword, Words: []string{"tile", "float"}, Doc: "tile (Hyprland-style) or float (cascade)"},
		"cascade-step":     lengthP("offset between new floating windows"),
		"title-height":     lengthP("title bar height; 0: none"),
		"title-background": colorP("title bar"),
		"title-color":      colorP("title text"),
		"font-size":        lengthP("title and bar text (godeep's UI font, Go Regular)"),
		"shadow":           {Kind: Shadow, Doc: "none, or offset and color: 4px #08090e"},
	},
	"window:focus": {
		"border-color":     {Kind: Colors, Doc: "focused border; two colors are a gradient"},
		"title-background": colorP("title bar"),
		"title-color":      colorP("title text"),
	},
	"close-button": {
		"display":    showP,
		"background": colorP("the [x] button"),
		"color":      colorP("its x"),
	},
	"close-button:hover": {
		"background": colorP("the [x] button under the pointer"),
	},
	"bar": {
		"display":      showP,
		"position":     {Kind: Keyword, Words: []string{"top", "bottom", "left", "right"}, Doc: "where the bar is (godeep draws it at the top)"},
		"height":       lengthP("height (or width, for a side bar)"),
		"background":   colorP("bar background"),
		"border-color": colorP("the line under the bar"),
		"color":        colorP("text"),
		"accent":       colorP("the active workspace and highlights"),
		"accent-2":     colorP("a second highlight (the bar's secondary accent)"),
		"muted":        colorP("inactive workspaces, secondary text"),
		"alert":        colorP("tray text that needs attention, such as Wi-Fi down or a low battery"),
	},
	"terminal": {
		"font-family":          {Kind: String, Doc: "terminal font (recorded; godeep has Go Mono only)"},
		"font-size":            lengthP("terminal font size"),
		"padding":              lengthP("space around the text"),
		"color":                colorP("default text"),
		"background":           colorP("default background"),
		"cursor-color":         colorP("the block cursor"),
		"selection-color":      colorP("selected text (recorded; the desktop's terminals draw selection inverted)"),
		"selection-background": colorP("selection background (recorded, as selection-color)"),
	},
}

func init() {
	for i := 0; i < 16; i++ {
		Schema["terminal"]["color-"+strconv.Itoa(i)] = colorP("ANSI color " + strconv.Itoa(i))
	}
}

// Sheet is a parsed style sheet.
type Sheet struct {
	Meta  map[string]string // @name "x"; and the other at-rules
	Vars  map[string]string // :root custom properties, resolved
	decls map[string]map[string][]string
}

// Error is a parse error at a line.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

const maxVarDepth = 16

// Parse parses and checks a style sheet.
func Parse(src string) (*Sheet, error) {
	p := &parser{src: src, line: 1}
	s := &Sheet{Meta: map[string]string{}, Vars: map[string]string{}, decls: map[string]map[string][]string{}}
	type pending struct {
		sel, prop string
		toks      []string
		line      int
	}
	var decls []pending
	raw := map[string][]string{} // custom properties, unresolved
	for {
		p.space()
		if p.eof() {
			break
		}
		if p.peek() == '@' {
			p.next()
			name := p.ident()
			if name == "" {
				return nil, p.errf("expected an at-rule name after @")
			}
			toks, err := p.value(';')
			if err != nil {
				return nil, err
			}
			s.Meta[name] = strings.Join(unquoteAll(toks), " ")
			continue
		}
		line := p.line
		sels, err := p.selectors()
		if err != nil {
			return nil, err
		}
		for {
			p.space()
			if p.eof() {
				return nil, p.errf("unclosed { (opened on line %d)", line)
			}
			if p.peek() == '}' {
				p.next()
				break
			}
			dline := p.line
			prop := p.ident()
			if prop == "" {
				return nil, p.errf("expected a property name, found %q", p.peek())
			}
			p.space()
			if p.eof() || p.peek() != ':' {
				return nil, p.errf("expected : after %s", prop)
			}
			p.next()
			toks, err := p.value(';', '}')
			if err != nil {
				return nil, err
			}
			if len(toks) == 0 {
				return nil, &Error{dline, prop + " has no value"}
			}
			for _, sel := range sels {
				if sel == ":root" {
					if !strings.HasPrefix(prop, "--") {
						return nil, &Error{dline, ":root takes only custom properties (--name), not " + prop}
					}
					raw[prop] = toks
					continue
				}
				if strings.HasPrefix(prop, "--") {
					return nil, &Error{dline, "custom property " + prop + " outside :root"}
				}
				decls = append(decls, pending{sel, prop, toks, dline})
			}
		}
	}
	for name := range raw {
		toks, err := resolve(raw, raw[name], 0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		s.Vars[name] = strings.Join(toks, " ")
	}
	for _, d := range decls {
		toks, err := resolve(raw, d.toks, 0)
		if err != nil {
			return nil, &Error{d.line, d.prop + ": " + err.Error()}
		}
		prop, ok := Schema[d.sel][d.prop]
		if !ok {
			return nil, &Error{d.line, fmt.Sprintf("%s has no property %s (it has: %s)", d.sel, d.prop, strings.Join(propNames(d.sel), ", "))}
		}
		if err := check(prop, toks); err != nil {
			return nil, &Error{d.line, d.sel + " " + d.prop + ": " + err.Error()}
		}
		if s.decls[d.sel] == nil {
			s.decls[d.sel] = map[string][]string{}
		}
		s.decls[d.sel][d.prop] = toks
	}
	return s, nil
}

// resolve replaces var(--x) with x's tokens.
func resolve(vars map[string][]string, toks []string, depth int) ([]string, error) {
	if depth > maxVarDepth {
		return nil, fmt.Errorf("var() nested more than %d deep (a cycle?)", maxVarDepth)
	}
	var out []string
	for _, t := range toks {
		if !strings.HasPrefix(t, "var(") {
			out = append(out, t)
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(t, "var("), ")")
		v, ok := vars[name]
		if !ok {
			return nil, fmt.Errorf("undefined %s", name)
		}
		r, err := resolve(vars, v, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, r...)
	}
	return out, nil
}

// check reports whether toks is a valid value of kind p.
func check(p Prop, toks []string) error {
	switch p.Kind {
	case Color:
		if len(toks) != 1 {
			return fmt.Errorf("want one color, have %d values", len(toks))
		}
		_, err := ParseColor(toks[0])
		return err
	case Colors:
		if len(toks) > 2 {
			return fmt.Errorf("want one or two colors, have %d values", len(toks))
		}
		for _, t := range toks {
			if _, err := ParseColor(t); err != nil {
				return err
			}
		}
	case Length:
		if len(toks) != 1 {
			return fmt.Errorf("want one length, have %d values", len(toks))
		}
		_, err := ParseLength(toks[0])
		return err
	case String:
		if len(toks) != 1 || !quoted(toks[0]) {
			return fmt.Errorf("want one quoted string")
		}
	case Keyword:
		if len(toks) != 1 {
			return fmt.Errorf("want one of %s", strings.Join(p.Words, ", "))
		}
		for _, w := range p.Words {
			if toks[0] == w {
				return nil
			}
		}
		return fmt.Errorf("%q: want one of %s", toks[0], strings.Join(p.Words, ", "))
	case Shadow:
		if len(toks) == 1 && toks[0] == "none" {
			return nil
		}
		if len(toks) != 2 {
			return fmt.Errorf("want none, or a length and a color")
		}
		if _, err := ParseLength(toks[0]); err != nil {
			return err
		}
		_, err := ParseColor(toks[1])
		return err
	}
	return nil
}

// ParseColor parses #rgb, #rgba, #rrggbb, #rrggbbaa or transparent.
func ParseColor(s string) (color.NRGBA, error) {
	if s == "transparent" {
		return color.NRGBA{}, nil
	}
	h, ok := strings.CutPrefix(s, "#")
	if !ok {
		return color.NRGBA{}, fmt.Errorf("%q isn't a color (#rrggbb)", s)
	}
	if len(h) == 3 || len(h) == 4 {
		var b strings.Builder
		for _, c := range h {
			b.WriteRune(c)
			b.WriteRune(c)
		}
		h = b.String()
	}
	if len(h) == 6 {
		h += "ff"
	}
	if len(h) != 8 {
		return color.NRGBA{}, fmt.Errorf("%q isn't a color (#rrggbb)", s)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("%q isn't a color (#rrggbb)", s)
	}
	return color.NRGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// ParseLength parses 12px, 1.5px, 9pt (= 12px) or 0, in logical pixels:
// the display's scale multiplies them.
func ParseLength(s string) (float64, error) {
	num, mul := s, 1.0
	switch {
	case strings.HasSuffix(s, "px"):
		num = s[:len(s)-2]
	case strings.HasSuffix(s, "pt"):
		num, mul = s[:len(s)-2], 4.0/3
	case s != "0":
		return 0, fmt.Errorf("%q isn't a length (12px, 9pt or 0)", s)
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 || v > 1e5 || num != strings.TrimSpace(num) {
		return 0, fmt.Errorf("%q isn't a length (12px, 9pt or 0)", s)
	}
	return v * mul, nil
}

func quoted(t string) bool { return len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' }

func unquoteAll(toks []string) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		if quoted(t) {
			t = t[1 : len(t)-1]
		}
		out[i] = t
	}
	return out
}

// get is sel's value of prop, or its base selector's (window for
// window:focus).
func (s *Sheet) get(sel, prop string) ([]string, bool) {
	if v, ok := s.decls[sel][prop]; ok {
		return v, true
	}
	if base, _, ok := strings.Cut(sel, ":"); ok && base != "" {
		v, ok := s.decls[base][prop]
		return v, ok
	}
	return nil, false
}

// Has reports whether the sheet sets sel's prop (or its base's).
func (s *Sheet) Has(sel, prop string) bool { _, ok := s.get(sel, prop); return ok }

// Color is sel's prop as a color (the first, for a gradient).
func (s *Sheet) Color(sel, prop string) (color.NRGBA, bool) {
	v, ok := s.get(sel, prop)
	if !ok || len(v) == 0 {
		return color.NRGBA{}, false
	}
	c, err := ParseColor(v[0])
	return c, err == nil
}

// Colors is sel's prop as one or two colors.
func (s *Sheet) Colors(sel, prop string) []color.NRGBA {
	v, _ := s.get(sel, prop)
	var out []color.NRGBA
	for _, t := range v {
		if c, err := ParseColor(t); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// Length is sel's prop in logical pixels.
func (s *Sheet) Length(sel, prop string) (float64, bool) {
	v, ok := s.get(sel, prop)
	if !ok || len(v) != 1 {
		return 0, false
	}
	l, err := ParseLength(v[0])
	return l, err == nil
}

// Shadow is sel's shadow: ok is false for none or unset.
func (s *Sheet) Shadow(sel, prop string) (off float64, c color.NRGBA, ok bool) {
	v, set := s.get(sel, prop)
	if !set || len(v) != 2 {
		return 0, color.NRGBA{}, false
	}
	off, err1 := ParseLength(v[0])
	c, err2 := ParseColor(v[1])
	return off, c, err1 == nil && err2 == nil
}

// Word is sel's prop as a keyword or an unquoted string.
func (s *Sheet) Word(sel, prop string) (string, bool) {
	v, ok := s.get(sel, prop)
	if !ok || len(v) != 1 {
		return "", false
	}
	return unquoteAll(v)[0], true
}

// Selectors lists the selectors the sheet sets something in, sorted.
func (s *Sheet) Selectors() []string {
	var out []string
	for sel := range s.decls {
		out = append(out, sel)
	}
	sort.Strings(out)
	return out
}

// ---- the tokenizer ----

type parser struct {
	src  string
	pos  int
	line int
}

func (p *parser) eof() bool  { return p.pos >= len(p.src) }
func (p *parser) peek() byte { return p.src[p.pos] }
func (p *parser) next() byte {
	c := p.src[p.pos]
	p.pos++
	if c == '\n' {
		p.line++
	}
	return c
}

func (p *parser) errf(f string, a ...any) error { return &Error{p.line, fmt.Sprintf(f, a...)} }

// space skips white space and comments.
func (p *parser) space() {
	for !p.eof() {
		switch {
		case p.peek() == ' ' || p.peek() == '\t' || p.peek() == '\n' || p.peek() == '\r':
			p.next()
		case strings.HasPrefix(p.src[p.pos:], "/*"):
			end := strings.Index(p.src[p.pos+2:], "*/")
			stop := len(p.src)
			if end >= 0 {
				stop = p.pos + 2 + end + 2
			}
			for p.pos < stop {
				p.next()
			}
		default:
			return
		}
	}
}

func identByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func (p *parser) ident() string {
	start := p.pos
	for !p.eof() && identByte(p.peek()) {
		p.next()
	}
	return p.src[start:p.pos]
}

// selectors reads "a, b:c {" and checks each against the Schema.
func (p *parser) selectors() ([]string, error) {
	var sels []string
	for {
		p.space()
		start := p.pos
		if !p.eof() && p.peek() == ':' {
			p.next()
		}
		p.ident()
		if !p.eof() && p.peek() == ':' && p.pos > start {
			p.next()
			p.ident()
		}
		sel := p.src[start:p.pos]
		if sel == "" {
			if p.eof() {
				return nil, p.errf("expected a selector")
			}
			return nil, p.errf("expected a selector, found %q", p.peek())
		}
		if _, ok := Schema[sel]; !ok && sel != ":root" {
			return nil, p.errf("unknown selector %s (want :root or one of %s)", sel, strings.Join(selectorNames(), ", "))
		}
		sels = append(sels, sel)
		p.space()
		if p.eof() {
			return nil, p.errf("expected { after %s", sel)
		}
		switch p.next() {
		case ',':
			continue
		case '{':
			return sels, nil
		default:
			return nil, p.errf("expected , or { after %s", sel)
		}
	}
}

// value reads tokens up to one of the stop bytes; it consumes a ';' but
// leaves a '}' for the caller.
func (p *parser) value(stops ...byte) ([]string, error) {
	var toks []string
	for {
		p.space()
		if p.eof() {
			if len(stops) == 1 { // at-rule at the end of the file
				return toks, nil
			}
			return nil, p.errf("unexpected end of the sheet in a value (unclosed {?)")
		}
		c := p.peek()
		for _, s := range stops {
			if c == s {
				if c == ';' {
					p.next()
				}
				return toks, nil
			}
		}
		switch {
		case c == '"':
			start, line := p.pos, p.line
			p.next()
			for !p.eof() && p.peek() != '"' && p.peek() != '\n' {
				p.next()
			}
			if p.eof() || p.peek() != '"' {
				return nil, &Error{line, "unterminated string"}
			}
			p.next()
			toks = append(toks, p.src[start:p.pos])
		case c == '{' || c == '}' || c == ';':
			return nil, p.errf("unexpected %q in a value", c)
		default:
			start := p.pos
			for !p.eof() && !strings.ContainsRune(" \t\r\n;{}\"", rune(p.peek())) && !strings.HasPrefix(p.src[p.pos:], "/*") {
				p.next()
			}
			t := p.src[start:p.pos]
			if strings.HasPrefix(t, "var(") && (!strings.HasSuffix(t, ")") || !strings.HasPrefix(t, "var(--") || len(t) <= len("var(--)")) {
				return nil, p.errf("bad %s (want var(--name))", t)
			}
			toks = append(toks, t)
		}
	}
}

func propNames(sel string) []string {
	var out []string
	for p := range Schema[sel] {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func selectorNames() []string {
	var out []string
	for s := range Schema {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Blend composites c over an opaque background, for a display that has no
// alpha (a translucent border over the desktop).
func Blend(c, over color.NRGBA) color.RGBA {
	a := uint32(c.A)
	mix := func(f, b uint8) uint8 { return uint8((uint32(f)*a + uint32(b)*(255-a) + 127) / 255) }
	return color.RGBA{mix(c.R, over.R), mix(c.G, over.G), mix(c.B, over.B), 0xff}
}
