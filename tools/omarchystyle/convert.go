package omarchystyle

import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// desktop is what was read from a running Omarchy: its theme files, its
// user configuration and Hyprland's live options.
type desktop struct {
	Theme      string                       // theme.name
	Omarchy    string                       // /usr/share/omarchy/version
	Hyprland   string                       // hyprctl version, first line
	Date       string                       // when captured (UTC)
	Colors     map[string]string            // theme/colors.toml
	Shell      map[string]map[string]string // theme/shell.toml, by section
	BarPos     string                       // ~/.config/omarchy/shell.json bar.position
	Foot       map[string]map[string]string // ~/.config/foot/foot.ini with the theme's foot.ini over it
	Hypr       map[string]string            // hyprctl getoption NAME (text output)
	Background string                       // current/background's file name
}

// hyprOptions are the Hyprland options a capture asks for.
var hyprOptions = []string{
	"general:gaps_in", "general:gaps_out", "general:border_size",
	"general:col.active_border", "general:col.inactive_border", "general:layout",
	"decoration:rounding", "decoration:shadow:enabled", "decoration:shadow:range",
	"decoration:shadow:color",
}

// parseTOML reads the subset of TOML Omarchy's theme files use: [section]
// headers and key = "string" | number | bool lines, # comments. Top-level
// keys are in section "".
func parseTOML(src string) (map[string]map[string]string, error) {
	out := map[string]map[string]string{"": {}}
	sec := ""
	sc := bufio.NewScanner(strings.NewReader(src))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			if !strings.HasSuffix(line, "]") {
				return nil, fmt.Errorf("line %d: bad section %q", n, line)
			}
			sec = strings.TrimSpace(line[1 : len(line)-1])
			if out[sec] == nil {
				out[sec] = map[string]string{}
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: want key = value, have %q", n, line)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.HasPrefix(v, `"`) {
			end := strings.Index(v[1:], `"`)
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated string", n)
			}
			v = v[1 : 1+end]
		} else if i := strings.Index(v, "#"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		out[sec][k] = v
	}
	return out, sc.Err()
}

// parseINI reads foot.ini-style files: [section], key=value, # comments.
// Keys before any section are in "main", as foot does. Each call merges
// into dst, so a later file overrides an earlier one.
func parseINI(dst map[string]map[string]string, src string) {
	sec := "main"
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			sec = line[1 : len(line)-1]
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if dst[sec] == nil {
			dst[sec] = map[string]string{}
		}
		dst[sec][strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
}

// hyprValue is the value line of `hyprctl getoption NAME`'s text output:
// "int: 2", "css gap data: 5 5 5 5", "gradient data: ff7aa2f7 0deg",
// "str: dwindle"; the "set: true" line is skipped.
func hyprValue(out string) (kind, val string, ok bool) {
	for _, line := range strings.Split(out, "\n") {
		k, v, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || k == "set" {
			continue
		}
		return k, strings.TrimSpace(v), true
	}
	return "", "", false
}

// hyprColor converts Hyprland's AARRGGBB to #rrggbb, or #rrggbbaa when it
// isn't opaque.
func hyprColor(argb string) (string, error) {
	argb = strings.TrimPrefix(strings.TrimPrefix(argb, "0x"), "0X")
	if len(argb) != 8 {
		return "", fmt.Errorf("%q isn't AARRGGBB", argb)
	}
	if _, err := strconv.ParseUint(argb, 16, 32); err != nil {
		return "", fmt.Errorf("%q isn't AARRGGBB", argb)
	}
	argb = strings.ToLower(argb)
	if argb[:2] == "ff" {
		return "#" + argb[2:], nil
	}
	return "#" + argb[2:] + argb[:2], nil
}

// hyprGradient is a gradient's colors (the angle dropped).
func hyprGradient(v string) ([]string, error) {
	var out []string
	for _, f := range strings.Fields(v) {
		if strings.HasSuffix(f, "deg") {
			continue
		}
		c, err := hyprColor(f)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no colors in %q", v)
	}
	return out, nil
}

// cssColor normalises "#7AA2F7" or "7aa2f7" (foot) to "#7aa2f7"; ok is
// false for anything else.
func cssColor(s string) (string, bool) {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if len(s) != 6 && len(s) != 8 {
		return "", false
	}
	if _, err := strconv.ParseUint(s, 16, 32); err != nil {
		return "", false
	}
	return "#" + s, true
}

// withAlpha appends a 0..1 alpha to #rrggbb (nothing when it's opaque).
func withAlpha(c, alpha string) string {
	a, err := strconv.ParseFloat(alpha, 64)
	if err != nil || a >= 1 || len(c) != 7 {
		return c
	}
	a = max(0, a)
	return fmt.Sprintf("%s%02x", c, int(a*255+0.5))
}

// sheet is the godeep style sheet (.gss) that d describes.
func sheet(d desktop) (string, error) {
	var b strings.Builder
	var notes []string
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }

	w("/* The Omarchy desktop on this Mac, captured by tools/omarchystyle.\n")
	w("   theme %s; Omarchy %s; %s; %s.\n", d.Theme, d.Omarchy, d.Hyprland, d.Date)
	w("   Sources: colors.toml and shell.toml (the theme), foot.ini, Hyprland's live\n")
	w("   options (hyprctl getoption). The format: docs/os/StyleSheets.md. */\n\n")
	w("@name %q;\n", "omarchy-"+d.Theme)
	w("@source %q;\n\n", "Omarchy "+d.Omarchy+" theme "+d.Theme)

	// the palette, as custom properties
	colors := d.Colors
	var keys []string
	for k := range colors {
		if _, ok := cssColor(colors[k]); ok && strings.HasPrefix(colors[k], "#") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return "", fmt.Errorf("colors.toml has no colors")
	}
	w("/* colors.toml (mode %s) */\n:root {\n", colors["mode"])
	for _, k := range keys {
		c, _ := cssColor(colors[k])
		w("\t--%s: %s;\n", strings.ReplaceAll(k, "_", "-"), c)
	}
	w("}\n\n")
	v := func(k string) string {
		if _, ok := colors[k]; ok {
			return "var(--" + strings.ReplaceAll(k, "_", "-") + ")"
		}
		return ""
	}
	// pal is a theme color as var(--name) when it's one of the palette's,
	// else the color itself.
	pal := func(c string) string {
		c, ok := cssColor(c)
		if !ok {
			return ""
		}
		for _, k := range keys {
			if pc, _ := cssColor(colors[k]); pc == c {
				return v(k)
			}
		}
		return c
	}
	hypr := func(name string) (string, string) {
		k, val, _ := hyprValue(d.Hypr[name])
		return k, val
	}
	px := func(s string) string {
		if s == "0" {
			return "0"
		}
		return s + "px"
	}

	// desktop
	w("desktop {\n\tbackground: %s;\n", v("background"))
	if d.Background != "" {
		w("\tbackground-image: %q;\n", d.Background)
	}
	w("}\n\n")

	// windows: Hyprland
	w("/* Hyprland: general and decoration */\nwindow {\n\tbackground: %s;\n", v("background"))
	if _, bs := hypr("general:border_size"); bs != "" {
		w("\tborder-width: %s;\n", px(bs))
	}
	if _, g := hypr("general:col.inactive_border"); g != "" {
		cs, err := hyprGradient(g)
		if err != nil {
			return "", fmt.Errorf("inactive border: %w", err)
		}
		if len(cs) > 1 {
			notes = append(notes, "the inactive border is a gradient; only its first color is kept")
		}
		w("\tborder-color: %s;\n", cs[0])
	}
	if _, r := hypr("decoration:rounding"); r != "" {
		w("\tcorner-radius: %s;\n", px(r))
	}
	for _, g := range []struct{ opt, prop string }{{"general:gaps_in", "gaps-in"}, {"general:gaps_out", "gaps-out"}} {
		_, val := hypr(g.opt)
		f := strings.Fields(val)
		if len(f) == 0 {
			continue
		}
		for _, x := range f[1:] {
			if x != f[0] {
				notes = append(notes, fmt.Sprintf("%s is %s per side; godeep has one value, the first", g.opt, val))
				break
			}
		}
		w("\t%s: %s;\n", g.prop, px(f[0]))
	}
	if _, l := hypr("general:layout"); l != "" {
		w("\tlayout: tile; /* Hyprland %s */\n", l)
	}
	w("\ttitle-height: 0; /* Hyprland draws no title bars */\n")
	if fs := d.Shell["font"]["base-size"]; fs != "" {
		w("\tfont-size: %s; /* shell.toml [font] base-size */\n", px(fs))
	}
	if _, on := hypr("decoration:shadow:enabled"); on == "0" || on == "false" {
		w("\tshadow: none;\n")
	} else if on != "" {
		_, r := hypr("decoration:shadow:range")
		_, c := hypr("decoration:shadow:color")
		cs, err := hyprGradient(c)
		if r != "" && err == nil {
			w("\tshadow: %s %s;\n", px(r), cs[0])
		}
	}
	w("}\n\n")
	if _, g := hypr("general:col.active_border"); g != "" {
		cs, err := hyprGradient(g)
		if err != nil {
			return "", fmt.Errorf("active border: %w", err)
		}
		if len(cs) > 2 {
			notes = append(notes, "the active border gradient has more than two colors; the first two are kept")
			cs = cs[:2]
		}
		for i := range cs {
			cs[i] = pal(cs[i])
		}
		w("window:focus {\n\tborder-color: %s;\n}\n\n", strings.Join(cs, " "))
	}
	w("close-button {\n\tdisplay: none;\n}\n\n")

	// the bar: the Omarchy shell
	bar := d.Shell["bar"]
	w("/* the Omarchy shell's bar: shell.toml [bar], shell.json */\nbar {\n\tdisplay: show;\n")
	if d.BarPos != "" {
		w("\tposition: %s;\n", d.BarPos)
	}
	h := bar["size-horizontal"]
	if d.BarPos == "left" || d.BarPos == "right" {
		h = bar["size-vertical"]
	}
	if h != "" {
		w("\theight: %s;\n", px(h))
	}
	if c, ok := cssColor(bar["background"]); ok {
		bg := pal(c)
		if a := withAlpha(c, bar["background-alpha"]); a != c {
			bg = a
		}
		w("\tbackground: %s;\n\tborder-color: %s; /* no line under the bar */\n", bg, bg)
	}
	if c, ok := cssColor(bar["text"]); ok {
		w("\tcolor: %s;\n", pal(c))
	}
	if a := v("accent"); a != "" {
		w("\taccent: %s;\n", a)
	}
	if m := v("muted"); m != "" {
		w("\tmuted: %s;\n", m)
	}
	if c, ok := cssColor(bar["active"]); ok {
		w("\talert: %s;\n", pal(c))
	}
	w("}\n\n")

	// the terminal: foot
	mode := colors["mode"]
	fc := d.Foot["colors-"+mode]
	if fc == nil {
		fc = d.Foot["colors"]
	}
	main := d.Foot["main"]
	w("/* foot, Omarchy's terminal: ~/.config/foot/foot.ini and the theme's foot.ini */\nterminal {\n")
	if f := main["font"]; f != "" {
		fam, opts, _ := strings.Cut(f, ":")
		w("\tfont-family: %q;\n", strings.TrimSpace(fam))
		for _, o := range strings.Split(opts, ":") {
			if s, ok := strings.CutPrefix(strings.TrimSpace(o), "size="); ok {
				w("\tfont-size: %spt;\n", s)
			}
		}
	}
	if p := main["pad"]; p != "" {
		x, _, _ := strings.Cut(p, "x")
		w("\tpadding: %s;\n", px(strings.TrimSpace(x)))
	}
	put := func(prop, footKey string) {
		if c, ok := cssColor(fc[footKey]); ok {
			w("\t%s: %s;\n", prop, pal(c))
		}
	}
	put("color", "foreground")
	put("background", "background")
	if f := strings.Fields(fc["cursor"]); len(f) == 2 {
		if c, ok := cssColor(f[1]); ok {
			w("\tcursor-color: %s;\n", pal(c))
		}
	}
	put("selection-color", "selection-foreground")
	put("selection-background", "selection-background")
	for i := 0; i < 8; i++ {
		put(fmt.Sprintf("color-%d", i), fmt.Sprintf("regular%d", i))
	}
	for i := 0; i < 8; i++ {
		put(fmt.Sprintf("color-%d", i+8), fmt.Sprintf("bright%d", i))
	}
	w("}\n")

	if len(notes) > 0 {
		w("\n/* Approximated:\n")
		for _, n := range notes {
			w("   - %s\n", n)
		}
		w("*/\n")
	}
	return b.String(), nil
}
