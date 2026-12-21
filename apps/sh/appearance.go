package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// Appearance preferences: overrides layered over the active style sheet
// (.gss) and persisted in godeep.db under desktop.prefs key "appearance".
// Every empty field means "follow the active style sheet".

type appearancePref struct {
	Accent       string `json:"accent,omitempty"`        // "", preset name, or "#rrggbb"
	Wallpaper    string `json:"wallpaper,omitempty"`     // "", "none", built-in name, or "ns/name"
	WallpaperFit string `json:"wallpaper_fit,omitempty"` // "", "cover", "contain", "center"
	Corners      string `json:"corners,omitempty"`       // "", "square", "subtle", "rounded", "large"
	Border       string `json:"border,omitempty"`        // "", "none", "thin", "medium", "bold"
	Gaps         string `json:"gaps,omitempty"`          // "", "none", "tight", "normal", "spacious"
	Shadow       string `json:"shadow,omitempty"`        // "", "on", "off"
	Bar          string `json:"bar,omitempty"`           // "", "show", "hide"
	Density      string `json:"density,omitempty"`       // "", "compact", "regular", "spacious"
	TitleFont    string `json:"title_font,omitempty"`    // "", "compact", "regular", "large"
}

var defAppearance = appearancePref{}

func (a appearancePref) isDefault() bool { return a == (appearancePref{}) }

// accentPreset is one named accent color in Settings -> Appearance and the
// appearance command.
type accentPreset struct {
	Name   string
	Label  string
	Color  color.NRGBA
	Bright color.NRGBA // focus border gradient companion
}

var accentPresets = []accentPreset{
	{"gopher", "Gopher", color.NRGBA{0x00, 0xbc, 0xd7, 0xff}, color.NRGBA{0x5e, 0xe0, 0xef, 0xff}},
	{"blue", "Blue", color.NRGBA{0x3b, 0x82, 0xf6, 0xff}, color.NRGBA{0x7d, 0xcf, 0xff, 0xff}},
	{"purple", "Purple", color.NRGBA{0xa8, 0x55, 0xf7, 0xff}, color.NRGBA{0xd8, 0xb4, 0xfe, 0xff}},
	{"pink", "Pink", color.NRGBA{0xec, 0x48, 0x99, 0xff}, color.NRGBA{0xf9, 0xa8, 0xd4, 0xff}},
	{"red", "Red", color.NRGBA{0xf4, 0x3f, 0x5e, 0xff}, color.NRGBA{0xfd, 0xa4, 0xaf, 0xff}},
	{"orange", "Orange", color.NRGBA{0xf9, 0x73, 0x16, 0xff}, color.NRGBA{0xfd, 0xba, 0x74, 0xff}},
	{"amber", "Amber", color.NRGBA{0xd9, 0x9b, 0x16, 0xff}, color.NRGBA{0xf7, 0xd1, 0x54, 0xff}},
	{"green", "Green", color.NRGBA{0x22, 0xc5, 0x5e, 0xff}, color.NRGBA{0x86, 0xef, 0xac, 0xff}},
	{"graphite", "Graphite", color.NRGBA{0x8e, 0x95, 0xa5, 0xff}, color.NRGBA{0xc2, 0xc7, 0xd1, 0xff}},
}

var (
	wallFitKeys = []string{"", "cover", "contain", "center"}
	cornerKeys  = []string{"", "square", "subtle", "rounded", "large"}
	borderKeys  = []string{"", "none", "thin", "medium", "bold"}
	gapKeys     = []string{"", "none", "tight", "normal", "spacious"}
	shadowKeys  = []string{"", "on", "off"}
	barKeys       = []string{"", "show", "hide"}
	densityKeys   = []string{"", "compact", "regular", "spacious"}
	titleFontKeys = []string{"", "compact", "regular", "large"}
)

func titleFontScale(pref string) float64 {
	switch pref {
	case "compact":
		return 0.85
	case "large":
		return 1.15
	default:
		return 1.0
	}
}

// parseHexRGB parses "#rrggbb" or "rrggbb" (or 3-digit "#rgb") into an opaque
// color and its canonical "#rrggbb" form.
func parseHexRGB(s string) (color.NRGBA, string, bool) {
	raw := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(raw) == 3 {
		raw = string([]byte{raw[0], raw[0], raw[1], raw[1], raw[2], raw[2]})
	}
	if len(raw) != 6 {
		return color.NRGBA{}, "", false
	}
	v, err := strconv.ParseUint(raw, 16, 32)
	if err != nil {
		return color.NRGBA{}, "", false
	}
	c := color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
	return c, fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B), true
}

// resolveAccent turns an accent name or hex string into primary + gradient
// companion colors.
func resolveAccent(name string) (primary, bright color.RGBA, ok bool) {
	if name == "" {
		return color.RGBA{}, color.RGBA{}, false
	}
	low := strings.ToLower(strings.TrimSpace(name))
	for _, p := range accentPresets {
		if p.Name == low {
			return color.RGBA(p.Color), color.RGBA(p.Bright), true
		}
	}
	if c, _, good := parseHexRGB(low); good {
		b := style.Mix(c, color.NRGBA{0xff, 0xff, 0xff, 0xff}, 0.65)
		return color.RGBA(c), color.RGBA(b), true
	}
	return color.RGBA{}, color.RGBA{}, false
}

// normalizeAccent canonicalizes a preset name or hex string; "" clears it.
func normalizeAccent(s string) (string, error) {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" || low == "default" || low == "theme" {
		return "", nil
	}
	for _, p := range accentPresets {
		if p.Name == low {
			return p.Name, nil
		}
	}
	if _, canon, ok := parseHexRGB(low); ok {
		return canon, nil
	}
	return "", fmt.Errorf("unknown accent %q (use default, #rrggbb, or gopher/blue/purple/pink/red/orange/amber/green/graphite)", s)
}

func (a appearancePref) check() error {
	if a.Accent != "" {
		if _, _, ok := resolveAccent(a.Accent); !ok {
			return fmt.Errorf("unknown accent %q", a.Accent)
		}
	}
	if !slices.Contains(wallFitKeys, a.WallpaperFit) {
		return fmt.Errorf("wallpaper fit %q must be auto, cover, contain or center", a.WallpaperFit)
	}
	if !slices.Contains(cornerKeys, a.Corners) {
		return fmt.Errorf("corners %q must be default, square, subtle, rounded or large", a.Corners)
	}
	if !slices.Contains(borderKeys, a.Border) {
		return fmt.Errorf("border %q must be default, none, thin, medium or bold", a.Border)
	}
	if !slices.Contains(gapKeys, a.Gaps) {
		return fmt.Errorf("gaps %q must be default, none, tight, normal or spacious", a.Gaps)
	}
	if !slices.Contains(shadowKeys, a.Shadow) {
		return fmt.Errorf("shadow %q must be default, on or off", a.Shadow)
	}
	if !slices.Contains(barKeys, a.Bar) {
		return fmt.Errorf("bar %q must be default, show or hide", a.Bar)
	}
	if !slices.Contains(densityKeys, a.Density) {
		return fmt.Errorf("density %q must be default, compact, regular or spacious", a.Density)
	}
	return nil
}

func isLightColor(c color.NRGBA) bool { return int(c.R)+int(c.G)+int(c.B) > 3*0x80 }

// applyAppearance layers appearancePref overrides over a parsed wm.Theme and
// terminal padding. Empty fields leave the style sheet's values untouched.
func applyAppearance(th *wm.Theme, pad *float64, ap appearancePref, wallPic image.Image, scale int) {
	scale = max(1, scale)
	if c1, c2, ok := resolveAccent(ap.Accent); ok {
		th.BarAccent = c1
		th.BorderFocus = c1
		th.BorderFocus2 = c2
	}
	switch ap.Wallpaper {
	case "":
		// keep style sheet wallpaper
	case "none":
		th.Wallpaper = ""
		th.WallpaperImage = nil
	default:
		th.Wallpaper = ap.Wallpaper
		if wm.KnownWallpaper(ap.Wallpaper) {
			th.WallpaperImage = nil
		} else {
			th.WallpaperImage = wallPic
		}
	}
	th.WallpaperFit = ap.WallpaperFit
	switch ap.Corners {
	case "square":
		th.CornerRadius = 0
	case "subtle":
		th.CornerRadius = 6 * scale
	case "rounded":
		th.CornerRadius = 10 * scale
	case "large":
		th.CornerRadius = 16 * scale
	}
	switch ap.Border {
	case "none":
		th.BorderW = 0
	case "thin":
		th.BorderW = 1 * scale
	case "medium":
		th.BorderW = 2 * scale
	case "bold":
		th.BorderW = 3 * scale
	}
	switch ap.Gaps {
	case "none":
		th.GapsIn, th.GapsOut = 0, 0
	case "tight":
		th.GapsIn, th.GapsOut = 4*scale, 6*scale
	case "normal":
		th.GapsIn, th.GapsOut = 6*scale, 8*scale
	case "spacious":
		th.GapsIn, th.GapsOut = 12*scale, 16*scale
	}
	switch ap.Shadow {
	case "off":
		th.ShadowOff = 0
	case "on":
		if th.ShadowOff == 0 {
			th.ShadowOff = 6 * scale
		}
		if th.Shadow.A == 0 {
			if isLightColor(color.NRGBA(th.Background)) {
				th.Shadow = color.RGBA{0xb8, 0xbe, 0xcb, 0xff}
			} else {
				th.Shadow = color.RGBA{0x08, 0x09, 0x0e, 0xff}
			}
		}
	}
	switch ap.Bar {
	case "show":
		th.ShowBar = true
	case "hide":
		th.ShowBar = false
	}
	switch ap.Density {
	case "compact":
		th.TopBarH = 24 * scale
		if pad != nil {
			*pad = 8
		}
	case "regular":
		th.TopBarH = 28 * scale
		if pad != nil {
			*pad = 14
		}
	case "spacious":
		th.TopBarH = 34 * scale
		if pad != nil {
			*pad = 20
		}
	}
}

// loadOverrideWallpaper decodes an appearancePref.Wallpaper override from
// godeep.db when it names a stored image ("ns/name" or "name" under the active
// style). Built-in names and ""/"none" return nil.
func loadOverrideWallpaper(ctx context.Context, st *settings.Store, styleName, wall string) image.Image {
	if st == nil || wall == "" || wall == "none" || wm.KnownWallpaper(wall) {
		return nil
	}
	ns, name, hasNS := strings.Cut(wall, "/")
	if !hasNS {
		ns, name = styleName, wall
	}
	img, ok, err := st.Images(ns).Get(ctx, wm.RenditionName(name))
	if err != nil || !ok {
		img, ok, err = st.Images(ns).Get(ctx, name)
	}
	if err != nil || !ok {
		return nil
	}
	pic, err := wm.DecodePicture(img.Data)
	if err != nil {
		return nil
	}
	return pic
}

// styleSwatch is a compact summary of a style sheet's visual identity for the
// Appearance pane and CLI.
type styleSwatch struct {
	Name       string
	Light      bool
	Page       color.NRGBA
	Page2      color.NRGBA
	Text       color.NRGBA
	Accent     color.NRGBA
	BarBG      color.NRGBA
	BarFG      color.NRGBA
	BorderIdle color.NRGBA
	Wall       string
	Radius     int
	BorderW    int
	GapsIn     int
	GapsOut    int
	ShadowOff  int
	ShowBar    bool
}

// readStyleSwatches parses every available style sheet (built-in and stored in
// godeep.db) into swatches for the Appearance UI.
func readStyleSwatches(ctx context.Context, st *settings.Store) []styleSwatch {
	names := styleNamesIn(ctx, st)
	out := make([]styleSwatch, 0, len(names))
	for _, n := range names {
		var sheet *style.Sheet
		if st != nil {
			var ss settings.StyleSheet
			if ok, err := st.Get(ctx, settings.DesktopStyles, n, &ss); err == nil && ok {
				sheet, _ = style.Parse(ss.GSS)
			}
		}
		if sheet == nil {
			sheet, _ = wm.Style(n)
		}
		if sheet == nil {
			continue
		}
		th, _, err := wm.FromSheet(sheet, 1)
		if err != nil {
			continue
		}
		page := color.NRGBA(th.Background)
		out = append(out, styleSwatch{
			Name:       n,
			Light:      isLightColor(page),
			Page:       page,
			Page2:      color.NRGBA(th.Background2),
			Text:       color.NRGBA(th.TextFocus),
			Accent:     color.NRGBA(th.BarAccent),
			BarBG:      color.NRGBA(th.BarBG),
			BarFG:      color.NRGBA(th.BarFG),
			BorderIdle: color.NRGBA(th.BorderIdle),
			Wall:       th.Wallpaper,
			Radius:     th.CornerRadius,
			BorderW:    th.BorderW,
			GapsIn:     th.GapsIn,
			GapsOut:    th.GapsOut,
			ShadowOff:  th.ShadowOff,
			ShowBar:    th.ShowBar,
		})
	}
	return out
}

// wallOption is one wallpaper choice offered by Appearance.
type wallOption struct {
	ID    string // "", "none", built-in name, or "ns/name"
	Label string
	Sub   string
}

// readWallOptions lists the built-in wallpapers and every non-rendition image
// stored in godeep.db's images table in one metadata query.
func readWallOptions(ctx context.Context, st *settings.Store) []wallOption {
	out := []wallOption{
		{ID: "", Label: "Theme default", Sub: "Uses whatever the active style sheet sets"},
		{ID: "none", Label: "Solid color", Sub: "Desktop background color or gradient only"},
		{ID: wm.WallpaperIsometric, Label: "Isometric Gopher", Sub: "Built in, transparent over the theme background"},
		{ID: wm.WallpaperMars, Label: "Mars Sunrise", Sub: "Built in, generated sky and dunes"},
	}
	if st == nil {
		return out
	}
	imgs, err := st.AllImages(ctx)
	if err != nil {
		return out
	}
	for _, im := range imgs {
		if strings.HasSuffix(im.Name, ".screen.webp") {
			continue
		}
		sub := "From " + im.Namespace
		if im.Width > 0 && im.Height > 0 {
			sub = fmt.Sprintf("From %s (%d × %d)", im.Namespace, im.Width, im.Height)
		}
		out = append(out, wallOption{
			ID:    im.Namespace + "/" + im.Name,
			Label: im.Name,
			Sub:   sub,
		})
	}
	return out
}

func init() {
	builtins["appearance"] = builtin{
		"appearance [dark | light | theme [NAME] | accent COLOR | wallpaper NAME | fit MODE | corners STYLE | border STYLE | gaps STYLE | shadow on|off | bar show|hide | density STYLE | reset]: customize the desktop's look live",
		appearanceCmd,
	}
}

func appearanceCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		curStyle := styleInUse(ctx, st)
		ap := deskPref(ctx, st, "appearance", defAppearance)
		showOr := func(v string) string {
			if v == "" {
				return "theme"
			}
			return v
		}
		fmt.Fprintf(env.out(), "theme     %s\n", curStyle)
		fmt.Fprintf(env.out(), "accent    %s\n", showOr(ap.Accent))
		fmt.Fprintf(env.out(), "wallpaper %s (fit: %s)\n", showOr(ap.Wallpaper), showOr(ap.WallpaperFit))
		fmt.Fprintf(env.out(), "corners   %s\n", showOr(ap.Corners))
		fmt.Fprintf(env.out(), "border    %s\n", showOr(ap.Border))
		fmt.Fprintf(env.out(), "gaps      %s\n", showOr(ap.Gaps))
		fmt.Fprintf(env.out(), "shadow    %s\n", showOr(ap.Shadow))
		fmt.Fprintf(env.out(), "bar       %s\n", showOr(ap.Bar))
		fmt.Fprintf(env.out(), "density   %s\n", showOr(ap.Density))
		return nil
	}
	cmd := strings.ToLower(args[0])
	switch cmd {
	case "dark":
		if err := st.Put(ctx, settings.DesktopStyle, "current", defaultStyle); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "theme %s (dark)\n", defaultStyle)
		return nil
	case "light":
		if err := st.Put(ctx, settings.DesktopStyle, "current", "godeep-light"); err != nil {
			return err
		}
		fmt.Fprintln(env.out(), "theme godeep-light (light)")
		return nil
	case "theme":
		names := styleNamesIn(ctx, st)
		cur := styleInUse(ctx, st)
		if len(args) == 1 {
			for _, n := range names {
				mark := " "
				if n == cur {
					mark = "*"
				}
				fmt.Fprintf(env.out(), "%s %s\n", mark, n)
			}
			return nil
		}
		want := args[1]
		if !slices.Contains(names, want) {
			return fmt.Errorf("no style %q (have: %s)", want, strings.Join(names, ", "))
		}
		if err := st.Put(ctx, settings.DesktopStyle, "current", want); err != nil {
			return err
		}
		fmt.Fprintf(env.out(), "theme %s\n", want)
		return nil
	case "reset":
		if err := st.Put(ctx, settings.DesktopPrefs, "appearance", defAppearance); err != nil {
			return err
		}
		fmt.Fprintln(env.out(), "appearance reset to theme defaults")
		return nil
	}
	ap, err := changePref(ctx, env, "appearance", defAppearance, func(a *appearancePref) error {
		return a.set(args)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "appearance updated (%s = %s)\n", cmd, ap.fieldString(cmd))
	return nil
}

func (a appearancePref) fieldString(field string) string {
	val := ""
	switch field {
	case "accent":
		val = a.Accent
	case "wallpaper":
		val = a.Wallpaper
	case "fit":
		val = a.WallpaperFit
	case "corners":
		val = a.Corners
	case "border":
		val = a.Border
	case "gaps":
		val = a.Gaps
	case "shadow":
		val = a.Shadow
	case "bar":
		val = a.Bar
	case "density":
		val = a.Density
	}
	if val == "" {
		return "theme"
	}
	return val
}

func clearWord(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "default" || low == "theme" || low == "auto" {
		return ""
	}
	return low
}

func (a *appearancePref) set(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: appearance [dark | light | theme [NAME] | accent COLOR | wallpaper NAME | fit MODE | corners STYLE | border STYLE | gaps STYLE | shadow on|off | bar show|hide | density STYLE | reset]")
	}
	key := strings.ToLower(args[0])
	val := strings.TrimSpace(args[1])
	switch key {
	case "accent":
		norm, err := normalizeAccent(val)
		if err != nil {
			return err
		}
		a.Accent = norm
	case "wallpaper":
		low := strings.ToLower(val)
		switch low {
		case "default", "theme", "auto":
			a.Wallpaper = ""
		case "none", "solid", "off":
			a.Wallpaper = "none"
		case "isometric", "gopher":
			a.Wallpaper = wm.WallpaperIsometric
		case "mars":
			a.Wallpaper = wm.WallpaperMars
		default:
			a.Wallpaper = val
		}
	case "fit":
		v := clearWord(val)
		if v == "fill" {
			v = "cover"
		}
		if v == "fit" {
			v = "contain"
		}
		a.WallpaperFit = v
	case "corners":
		a.Corners = clearWord(val)
	case "border":
		a.Border = clearWord(val)
	case "gaps":
		a.Gaps = clearWord(val)
	case "shadow":
		a.Shadow = clearWord(val)
	case "bar":
		a.Bar = clearWord(val)
	case "density":
		a.Density = clearWord(val)
	default:
		return fmt.Errorf("unknown appearance setting %q", args[0])
	}
	return a.check()
}
