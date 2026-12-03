package style

import (
	"image/color"
	"strings"
	"testing"
)

const sample = `/* a sample */
@name "sample";
@source "hand-written";
:root {
	--bg: #1a1b26;
	--accent: #7aa2f7;
	--focus: var(--accent) #7dcfff; /* a var of vars */
}
desktop { background: var(--bg) #13141c; hint: "Super+Return: a terminal"; }
window {
	border-width: 2px;
	border-color: #595959aa;
	gaps-in: 5px; gaps-out: 10px;
	layout: tile;
	shadow: none;
	title-color: #565f89
}
window:focus { border-color: var(--focus); }
bar, terminal { background: var(--bg); }
terminal { font-size: 9pt; font-family: "JetBrainsMono Nerd Font"; color-1: #f7768e; }
`

func TestParseSample(t *testing.T) {
	s, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if s.Meta["name"] != "sample" || s.Meta["source"] != "hand-written" {
		t.Errorf("meta %v", s.Meta)
	}
	if s.Vars["--focus"] != "#7aa2f7 #7dcfff" {
		t.Errorf("--focus = %q", s.Vars["--focus"])
	}
	bg := s.Colors("desktop", "background")
	if len(bg) != 2 || bg[0] != (color.NRGBA{0x1a, 0x1b, 0x26, 0xff}) || bg[1] != (color.NRGBA{0x13, 0x14, 0x1c, 0xff}) {
		t.Errorf("desktop background %v", bg)
	}
	if c, _ := s.Color("window", "border-color"); c != (color.NRGBA{0x59, 0x59, 0x59, 0xaa}) {
		t.Errorf("window border %v", c)
	}
	if f := s.Colors("window:focus", "border-color"); len(f) != 2 || f[1] != (color.NRGBA{0x7d, 0xcf, 0xff, 0xff}) {
		t.Errorf("focus border %v", f)
	}
	// window:focus falls back to window
	if c, ok := s.Color("window:focus", "title-color"); !ok || c != (color.NRGBA{0x56, 0x5f, 0x89, 0xff}) {
		t.Errorf("focus title-color fallback %v %v", c, ok)
	}
	if l, _ := s.Length("window", "gaps-out"); l != 10 {
		t.Errorf("gaps-out %v", l)
	}
	if l, _ := s.Length("terminal", "font-size"); l != 12 {
		t.Errorf("9pt = %vpx, want 12", l)
	}
	if w, _ := s.Word("terminal", "font-family"); w != "JetBrainsMono Nerd Font" {
		t.Errorf("font-family %q", w)
	}
	if w, _ := s.Word("window", "layout"); w != "tile" {
		t.Errorf("layout %q", w)
	}
	if _, _, ok := s.Shadow("window", "shadow"); ok {
		t.Error("shadow none reads as a shadow")
	}
	if c, _ := s.Color("bar", "background"); c != (color.NRGBA{0x1a, 0x1b, 0x26, 0xff}) {
		t.Errorf("selector list: bar background %v", c)
	}
	if s.Has("bar", "height") {
		t.Error("bar height is set")
	}
	if got := strings.Join(s.Selectors(), " "); got != "bar desktop terminal window window:focus" {
		t.Errorf("selectors %q", got)
	}
}

func TestLaterWins(t *testing.T) {
	s, err := Parse("bar { height: 10px } bar { height: 26px }")
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Length("bar", "height"); l != 26 {
		t.Errorf("height %v", l)
	}
}

func TestParseErrors(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"windw { }", "unknown selector windw"},
		{"window { border-colour: #fff }", "window has no property border-colour"},
		{"window { border-color: red }", `"red" isn't a color`},
		{"window { border-color: #12345 }", "isn't a color"},
		{"window { border-width: 2 }", "isn't a length"},
		{"window { border-width: -2px }", "isn't a length"},
		{"window { layout: spiral }", "want one of tile, float"},
		{"window { border-color: #fff #000 }", "want one color"},
		{"window:focus { border-color: #fff #000 #111 }", "one or two colors"},
		{"terminal { font-family: JetBrains }", "quoted string"},
		{"window { shadow: 4px }", "none, or a length and a color"},
		{"window { border-color: var(--nope) }", "undefined --nope"},
		{":root { --a: var(--b); --b: var(--a); }", "cycle"},
		{":root { color: #fff }", "only custom properties"},
		{"bar { --x: #fff }", "outside :root"},
		{"bar { height: 2px", "unclosed {"},
		{"bar { hint: \"x }", "unterminated string"},
		{"bar height: 2px }", "expected , or {"},
		{"bar { : 2px }", "expected a property name"},
		{"bar { height 2px }", "expected : after height"},
		{"bar { height: ; }", "height has no value"},
		{"@", "at-rule name"},
		{"bar { height: var(x) }", "bad var(x)"},
	} {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%q) = %v, want an error with %q", c.src, err, c.want)
		}
	}
}

func TestErrorLine(t *testing.T) {
	_, err := Parse("/* one\ntwo */\nbar {\n  height: 2px;\n  colr: #fff;\n}")
	e, ok := err.(*Error)
	if !ok || e.Line != 5 {
		t.Fatalf("err %v, want a line 5 error", err)
	}
}

func TestColors(t *testing.T) {
	for in, want := range map[string]color.NRGBA{
		"#fff":        {0xff, 0xff, 0xff, 0xff},
		"#f008":       {0xff, 0, 0, 0x88},
		"#7aa2f7":     {0x7a, 0xa2, 0xf7, 0xff},
		"#595959aa":   {0x59, 0x59, 0x59, 0xaa},
		"#ABCDEF":     {0xab, 0xcd, 0xef, 0xff},
		"transparent": {},
	} {
		if got, err := ParseColor(in); err != nil || got != want {
			t.Errorf("ParseColor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "#", "fff", "#ggg", "#12345", "#123456789", "#+12345"} {
		if _, err := ParseColor(in); err == nil {
			t.Errorf("ParseColor(%q) succeeded", in)
		}
	}
}

func TestBlend(t *testing.T) {
	bg := color.NRGBA{0x1a, 0x1b, 0x26, 0xff}
	if got := Blend(color.NRGBA{0x59, 0x59, 0x59, 0xaa}, bg); got != (color.RGBA{0x44, 0x44, 0x48, 0xff}) {
		t.Errorf("blend %v", got)
	}
	if got := Blend(color.NRGBA{1, 2, 3, 0xff}, bg); got != (color.RGBA{1, 2, 3, 0xff}) {
		t.Errorf("opaque blend %v", got)
	}
	if got := Blend(color.NRGBA{}, bg); got != (color.RGBA{0x1a, 0x1b, 0x26, 0xff}) {
		t.Errorf("transparent blend %v", got)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(sample)
	f.Add(":root{--a:var(--a)}")
	f.Add("/*")
	f.Add("@x")
	f.Fuzz(func(t *testing.T, src string) {
		s, err := Parse(src)
		if err != nil {
			return
		}
		for _, sel := range s.Selectors() {
			for prop := range Schema[sel] {
				s.Colors(sel, prop)
				s.Length(sel, prop)
				s.Word(sel, prop)
				s.Shadow(sel, prop)
			}
		}
	})
}
