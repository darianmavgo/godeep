package omarchystyle

import (
	"strings"
	"testing"

	"godeep/kernel/style"
)

func TestHyprValue(t *testing.T) {
	for in, want := range map[string]string{
		"int: 2\nset: true\n":                       "int=2",
		"css gap data: 10 10 10 10\nset: true\n":    "css gap data=10 10 10 10",
		"gradient data: ff7aa2f7 0deg\nset: true\n": "gradient data=ff7aa2f7 0deg",
		"set: true\nstr: dwindle\n":                 "str=dwindle",
	} {
		k, v, ok := hyprValue(in)
		if !ok || k+"="+v != want {
			t.Errorf("hyprValue(%q) = %q %q %v, want %q", in, k, v, ok, want)
		}
	}
	if _, _, ok := hyprValue("no such option\n"); ok {
		t.Error("an error line parsed as a value")
	}
}

func TestHyprColors(t *testing.T) {
	for in, want := range map[string]string{"ff7aa2f7": "#7aa2f7", "aa595959": "#595959aa", "0xFF00BCD7": "#00bcd7"} {
		if got, err := hyprColor(in); err != nil || got != want {
			t.Errorf("hyprColor(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "7aa2f7", "zz7aa2f7"} {
		if _, err := hyprColor(in); err == nil {
			t.Errorf("hyprColor(%q) succeeded", in)
		}
	}
	g, err := hyprGradient("ff33ccff ee00ff99 45deg")
	if err != nil || strings.Join(g, " ") != "#33ccff #00ff99ee" {
		t.Errorf("gradient %v %v", g, err)
	}
	if withAlpha("#1a1b26", "0.5") != "#1a1b2680" || withAlpha("#1a1b26", "1.0") != "#1a1b26" {
		t.Error("withAlpha")
	}
}

func TestParseTOML(t *testing.T) {
	m, err := parseTOML("mode = \"dark\" # a comment\naccent = \"#7aa2f7\"\n\n[bar]\n# x\nbackground-alpha = 1.0 # opaque\nsize-horizontal  = 26\n")
	if err != nil {
		t.Fatal(err)
	}
	if m[""]["mode"] != "dark" || m[""]["accent"] != "#7aa2f7" || m["bar"]["background-alpha"] != "1.0" || m["bar"]["size-horizontal"] != "26" {
		t.Errorf("%v", m)
	}
	for _, bad := range []string{"[bar", "x", "a = \"b"} {
		if _, err := parseTOML(bad); err == nil {
			t.Errorf("parseTOML(%q) succeeded", bad)
		}
	}
}

// A hand-written desktop (pure data, not a recording of one) converts into
// a sheet that parses.
func TestSheet(t *testing.T) {
	foot := map[string]map[string]string{}
	parseINI(foot, "font=JetBrainsMono Nerd Font:size=9\npad=14x14\n[colors-dark]\nforeground=a9b1d6\nbackground=1a1b26\ncursor=1a1b26 c0caf5\nregular1=f7768e\n")
	d := desktop{
		Theme: "t", Omarchy: "4", Hyprland: "Hyprland 0.56.2", Date: "2026-12-02",
		Colors: map[string]string{"mode": "dark", "accent": "#7aa2f7", "background": "#1a1b26", "foreground": "#a9b1d6", "muted": "#414868", "red": "#f7768e", "bright_foreground": "#c0caf5"},
		Shell:  map[string]map[string]string{"bar": {"background": "#1a1b26", "background-alpha": "0.9", "text": "#a9b1d6", "size-horizontal": "26", "active": "#f7768e"}, "font": {"base-size": "12"}},
		BarPos: "top",
		Foot:   foot,
		Hypr: map[string]string{
			"general:gaps_in": "css gap data: 5 5 5 5\nset: true", "general:gaps_out": "css gap data: 10 20 10 20\nset: true",
			"general:border_size": "int: 2\nset: true", "general:col.active_border": "gradient data: ff7aa2f7 ff33ccff 45deg\nset: true",
			"general:col.inactive_border": "gradient data: aa595959 0deg\nset: true", "general:layout": "str: dwindle\nset: true",
			"decoration:rounding": "int: 0\nset: true", "decoration:shadow:enabled": "int: 0\nset: true",
		},
		Background: "0-liftoff.webp",
	}
	text, err := sheet(d)
	if err != nil {
		t.Fatal(err)
	}
	s, err := style.Parse(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	for _, want := range []string{
		"border-color: var(--accent) #33ccff;", "gaps-out: 10px;", "per side", "background: #1a1b26e6;",
		`font-family: "JetBrainsMono Nerd Font";`, "font-size: 9pt;", "padding: 14px;", "cursor-color: var(--bright-foreground);",
		"color-1: var(--red);", "--bright-foreground: #c0caf5;", "shadow: none;",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("sheet lacks %q:\n%s", want, text)
		}
	}
	if c, _ := s.Color("window", "border-color"); c.A != 0xaa {
		t.Errorf("inactive border alpha %v", c)
	}
}
