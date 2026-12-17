package wm

import (
	"embed"
	"fmt"
	"image/color"
	"math"
	"sort"
	"strings"

	"godeep/kernel/font"
	"godeep/kernel/style"
)

// Styles are the style sheets built into the image (styles/NAME.gss):
// captured from real desktops (tools/omarchystyle) or written by hand.
//
//go:embed styles/*.gss
var styles embed.FS

// StyleNames lists the built-in style sheets.
func StyleNames() []string {
	ents, _ := styles.ReadDir("styles")
	var out []string
	for _, e := range ents {
		out = append(out, strings.TrimSuffix(e.Name(), ".gss"))
	}
	sort.Strings(out)
	return out
}

// Style parses the built-in style sheet name.
func Style(name string) (*style.Sheet, error) {
	b, err := styles.ReadFile("styles/" + name + ".gss")
	if err != nil {
		return nil, fmt.Errorf("no style %q (have: %s)", name, strings.Join(StyleNames(), ", "))
	}
	s, err := style.Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("style %s: %w", name, err)
	}
	return s, nil
}

// FromSheet is the theme a style sheet describes at a display scale,
// starting from Omarchy's for anything the sheet leaves out. notes lists
// what the sheet asks for that godeep doesn't draw yet (a bottom bar,
// an unknown wallpaper file, other fonts): the theme approximates those.
func FromSheet(s *style.Sheet, scale int) (th Theme, notes []string, err error) {
	scale = max(1, scale)
	th, err = Omarchy(scale)
	if err != nil {
		return Theme{}, nil, err
	}
	px := func(sel, prop string, dst *int) {
		if l, ok := s.Length(sel, prop); ok {
			*dst = int(math.Round(l * float64(scale)))
		}
	}
	opaque := func(c color.NRGBA) color.RGBA { return color.RGBA{c.R, c.G, c.B, 0xff} }
	col := func(sel, prop string, dst *color.RGBA) {
		if c, ok := s.Color(sel, prop); ok {
			*dst = opaque(c)
		}
	}

	// desktop
	if bg := s.Colors("desktop", "background"); len(bg) > 0 {
		th.Background, th.Background2 = opaque(bg[0]), opaque(bg[len(bg)-1])
	}
	desk := color.NRGBA{th.Background.R, th.Background.G, th.Background.B, 0xff}
	if h, ok := s.Word("desktop", "hint"); ok {
		th.Hint = h
	}
	col("desktop", "hint-color", &th.HintColor)
	if img, ok := s.Word("desktop", "background-image"); ok {
		th.Wallpaper = img // a picture from godeep.db is set by the caller (WallpaperImage)
		if !KnownWallpaper(img) {
			notes = append(notes, "desktop background-image "+img+": not built in (drawn only from a picture in godeep.db)")
		}
	}

	// windows
	col("window", "background", &th.ContentBG)
	px("window", "border-width", &th.BorderW)
	if c, ok := s.Color("window", "border-color"); ok {
		th.BorderIdle = style.Blend(c, desk) // the display has no alpha
	}
	px("window", "corner-radius", &th.CornerRadius)
	px("window", "gaps-in", &th.GapsIn)
	px("window", "gaps-out", &th.GapsOut)
	if l, ok := s.Word("window", "layout"); ok {
		th.Tiling = l == "tile"
	}
	px("window", "cascade-step", &th.Gap)
	px("window", "title-height", &th.TitleH)
	col("window", "title-background", &th.TitleIdle)
	col("window", "title-color", &th.TextIdle)
	col("window:focus", "title-background", &th.TitleFocus)
	col("window:focus", "title-color", &th.TextFocus)
	if fc := s.Colors("window:focus", "border-color"); len(fc) > 0 {
		th.BorderFocus = style.Blend(fc[0], desk)
		th.BorderFocus2 = style.Blend(fc[len(fc)-1], desk)
	}
	if s.Has("window", "shadow") {
		if off, c, ok := s.Shadow("window", "shadow"); ok {
			th.ShadowOff, th.Shadow = int(math.Round(off*float64(scale))), opaque(c)
		} else {
			th.ShadowOff = 0
		}
	}
	if fs, ok := s.Length("window", "font-size"); ok {
		f, err := font.UI(fs * float64(scale))
		if err != nil {
			return Theme{}, nil, err
		}
		th.Font = f
	}
	if th.Big, err = font.UI(th.Font.Size * BigSize); err != nil {
		return Theme{}, nil, err
	}

	// the close button
	if d, ok := s.Word("close-button", "display"); ok {
		th.CloseButton = d == "show"
	}
	col("close-button", "background", &th.Close)
	col("close-button", "color", &th.CloseX)
	col("close-button:hover", "background", &th.CloseHover)

	// the bar
	if d, ok := s.Word("bar", "display"); ok {
		th.ShowBar = d == "show"
	}
	if p, ok := s.Word("bar", "position"); ok && p != "top" {
		notes = append(notes, "bar position "+p+": drawn at the top")
	}
	px("bar", "height", &th.TopBarH)
	col("bar", "background", &th.BarBG)
	col("bar", "border-color", &th.BarBorder)
	col("bar", "color", &th.BarFG)
	col("bar", "accent", &th.BarAccent)
	col("bar", "accent-2", &th.BarAccent2)
	col("bar", "muted", &th.BarMuted)
	col("bar", "alert", &th.BarAlert)
	return th, notes, nil
}
