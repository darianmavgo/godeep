package sh

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"path"
	"slices"
	"strings"

	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
)

// wallBrowser holds the inline VFS asset/image picker state in Settings -> Appearance.
type wallBrowser struct {
	open    bool
	loading bool
	dir     string
	places  []wallPlace
	entries []wallFileEntry
}

type wallPlace struct {
	label string
	path  string
}

type wallFileEntry struct {
	name string
	path string
	dir  bool
	size int64
}

// The Settings window's Appearance pane: live desktop preview, Light/Dark and
// style sheets with palette swatches, accent color circles + custom hex,
// wallpaper and fit mode, window geometry (corners, borders, shadows, gaps),
// bar visibility and interface density.

func (a *settingsApp) appearanceRows() []layout.Widget {
	ap := &a.s.appear
	sw := a.activeSwatch()

	set := func(f func(*appearancePref)) {
		f(ap)
		n := *ap
		a.applyLocalPalette()
		setPref(a, "appearance", defAppearance, func(v *appearancePref) { *v = n })
	}

	chooseTheme := func(name string) {
		a.s.style = name
		a.applyLocalPalette()
		a.work(func(ctx context.Context) error {
			st, err := godeepDB(ctx, a.env)
			if err != nil {
				return err
			}
			return st.Put(ctx, settings.DesktopStyle, "current", name)
		}, nil)
	}

	rows := []layout.Widget{
		a.appearancePreview(sw),
		a.head("Appearance"),
	}

	// Quick Dark / Light toggle.
	tone := 0
	if sw.Light {
		tone = 1
	}
	rows = append(rows, a.row("Mode", "Switch between godeep's dark and light looks.", a.choose("app-tone", []string{"Dark", "Light"}, tone, func(i int) {
		if i == 1 {
			chooseTheme("godeep-light")
		} else {
			chooseTheme(defaultStyle)
		}
	})))

	// Installed / built-in style sheets with live 3-color swatches.
	swatches := a.s.swatches
	if len(swatches) == 0 {
		swatches = readStyleSwatches(a.ctx, nil)
	}
	for _, s := range swatches {
		s := s
		sub := "Dark"
		if s.Light {
			sub = "Light"
		}
		if s.Wall != "" {
			sub += " · " + wallShortName(s.Wall)
		}
		rows = append(rows, a.themeCard(s, sub, s.Name == a.s.style, func() { chooseTheme(s.Name) }))
	}

	// Accent color swatches + custom hex field.
	rows = append(rows,
		a.head("Accent color"),
		a.accentCard(sw, ap, set),
		a.row("Custom color", "Any hex color like #ff6b6b (Return to apply).", several(
			a.field("app-hex", "#rrggbb", customHexValue(ap.Accent), 120, 0, func(s string) {
				norm, err := normalizeAccent(s)
				if err != nil {
					a.note, a.bad = err.Error(), true
					return
				}
				a.note, a.bad = "", false
				set(func(p *appearancePref) { p.Accent = norm })
			}),
			a.button("app-hex-apply", "Apply", func() {
				norm, err := normalizeAccent(a.typed("app-hex"))
				if err != nil {
					a.note, a.bad = err.Error(), true
					return
				}
				a.note, a.bad = "", false
				set(func(p *appearancePref) { p.Accent = norm })
			}),
		)),
	)

	// Wallpaper + fit mode + asset importer.
	curAccent := sw.Accent
	if c, _, ok := resolveAccent(ap.Accent); ok {
		curAccent = color.NRGBA(c)
	}
	rows = append(rows,
		a.head("Wallpaper"),
		a.row("Picture fit", "How the wallpaper fills the desktop.", a.choose("app-fit", []string{"Auto", "Fill", "Fit", "Center"}, slices.Index(wallFitKeys, ap.WallpaperFit), func(i int) {
			set(func(p *appearancePref) { p.WallpaperFit = wallFitKeys[i] })
		})),
		a.wallpaperImportRow(),
	)
	if a.wall.open {
		rows = append(rows, a.wallBrowserCard())
	}
	walls := a.s.walls
	if len(walls) == 0 {
		walls = readWallOptions(a.ctx, nil)
	}
	for _, w := range walls {
		w := w
		var rm func()
		if w.Custom {
			rm = func() { a.deleteWallpaper(w.ID) }
		}
		rows = append(rows, a.wallCard(w, sw, curAccent, ap.Wallpaper == w.ID, func() {
			set(func(p *appearancePref) { p.Wallpaper = w.ID })
		}, rm))
	}

	// Window geometry & chrome.
	rows = append(rows,
		a.head("Windows"),
		a.row("Corner radius", "Window outline rounding (none in full screen).", a.choose("app-corners", []string{"Theme", "Square", "Subtle", "Rounded", "Large"}, slices.Index(cornerKeys, ap.Corners), func(i int) {
			set(func(p *appearancePref) { p.Corners = cornerKeys[i] })
		})),
		a.row("Window border", "Width of the focus and idle frame.", a.choose("app-border", []string{"Theme", "None", "Thin", "Medium", "Bold"}, slices.Index(borderKeys, ap.Border), func(i int) {
			set(func(p *appearancePref) { p.Border = borderKeys[i] })
		})),
		a.row("Window shadow", "Drop shadow behind floating windows.", a.choose("app-shadow", []string{"Theme", "On", "Off"}, slices.Index(shadowKeys, ap.Shadow), func(i int) {
			set(func(p *appearancePref) { p.Shadow = shadowKeys[i] })
		})),
		a.row("Tiling gaps", "Space between tiled windows and the screen edge.", a.choose("app-gaps", []string{"Theme", "None", "Tight", "Normal", "Spacious"}, slices.Index(gapKeys, ap.Gaps), func(i int) {
			set(func(p *appearancePref) { p.Gaps = gapKeys[i] })
		})),
	)

	// Typography & font size.
	textOpts := []int{85, 100, 115, 130, 150}
	textLabels := []string{"85%", "100%", "115%", "130%", "150%"}
	curText := a.s.disp.Text
	if curText <= 0 {
		curText = 100
	}
	textIdx := slices.Index(textOpts, curText)
	rows = append(rows,
		a.head("Typography & font size"),
		a.row("Text size", "Scales text across apps, terminals, and menus (same as displays text).", a.choose("app-text-size", textLabels, textIdx, func(i int) {
			a.s.disp.Text = textOpts[i]
			n := a.s.disp
			setPref(a, "displays", defDisplays, func(v *displaysPref) { *v = n })
		})),
		a.row("Title bar & menu bar font", "Size of window title bars and the top menu bar.", a.choose("app-title-font", []string{"Auto", "Compact", "Regular", "Large"}, slices.Index(titleFontKeys, ap.TitleFont), func(i int) {
			set(func(p *appearancePref) { p.TitleFont = titleFontKeys[i] })
		})),
	)

	// Top bar & density.
	rows = append(rows,
		a.head("Bar & interface"),
		a.row("Top bar", "Menu bar or Omarchy bar at the top of the screen.", a.choose("app-bar", []string{"Theme", "Show", "Hide"}, slices.Index(barKeys, ap.Bar), func(i int) {
			set(func(p *appearancePref) { p.Bar = barKeys[i] })
		})),
		a.row("Density", "Top bar height and terminal padding.", a.choose("app-density", []string{"Theme", "Compact", "Regular", "Spacious"}, slices.Index(densityKeys, ap.Density), func(i int) {
			set(func(p *appearancePref) { p.Density = densityKeys[i] })
		})),
	)

	if !ap.isDefault() {
		rows = append(rows, a.head("Defaults"), a.resetAppearanceCard(func() {
			delete(a.edits, "app-hex")
			set(func(p *appearancePref) { *p = defAppearance })
		}))
	}
	return rows
}

func (a *settingsApp) activeSwatch() styleSwatch {
	cur := a.s.style
	if cur == "" {
		cur = defaultStyle
	}
	for _, s := range a.s.swatches {
		if s.Name == cur {
			return s
		}
	}
	for _, s := range readStyleSwatches(a.ctx, nil) {
		if s.Name == cur {
			return s
		}
	}
	return styleSwatch{
		Name: cur, Page: a.th.Bg, Page2: a.th.Bg, Text: a.th.Fg, Accent: a.th.ContrastBg,
		BarBG: panel.Look(a.th).Side, BarFG: a.th.Fg, BorderIdle: panel.Look(a.th).Edge,
		Radius: 10, BorderW: 2, GapsIn: 6, GapsOut: 8, ShowBar: true,
	}
}

// applyLocalPalette updates this Settings window's palette immediately on a
// click so feedback is instant before the desktop's refresh tick fires.
func (a *settingsApp) applyLocalPalette() {
	sw := a.activeSwatch()
	accent := sw.Accent
	if c, _, ok := resolveAccent(a.s.appear.Accent); ok {
		accent = color.NRGBA(c)
	}
	panel.ApplyPalette(a.th, sw.Page, sw.Text, accent)
}

func customHexValue(accent string) string {
	if strings.HasPrefix(accent, "#") {
		return accent
	}
	return ""
}

func wallShortName(name string) string {
	switch name {
	case wm.WallpaperOcean, "godeep_wallpaper_ocean.jpeg":
		return "GoDeep Ocean"
	case wm.WallpaperIsometric, "godeep_isometric.jpeg":
		return "Isometric Gopher"
	case wm.WallpaperMars:
		return "Mars Sunrise"
	default:
		if _, after, ok := strings.Cut(name, "/"); ok {
			return after
		}
		return name
	}
}

// appearancePreview draws a live miniature desktop reflecting the active
// theme, mode and every Appearance override.
func (a *settingsApp) appearancePreview(sw styleSwatch) layout.Widget {
	ap := a.s.appear
	accent := sw.Accent
	if c, _, ok := resolveAccent(ap.Accent); ok {
		accent = color.NRGBA(c)
	}
	look := style.LookOf(sw.Page, sw.Text, accent)
	showBar := sw.ShowBar
	switch ap.Bar {
	case "show":
		showBar = true
	case "hide":
		showBar = false
	}
	rad := sw.Radius
	switch ap.Corners {
	case "square":
		rad = 0
	case "subtle":
		rad = 6
	case "rounded":
		rad = 10
	case "large":
		rad = 16
	}
	bw := sw.BorderW
	switch ap.Border {
	case "none":
		bw = 0
	case "thin":
		bw = 1
	case "medium":
		bw = 2
	case "bold":
		bw = 3
	}
	gapIn, gapOut := sw.GapsIn, sw.GapsOut
	switch ap.Gaps {
	case "none":
		gapIn, gapOut = 0, 0
	case "tight":
		gapIn, gapOut = 4, 6
	case "normal":
		gapIn, gapOut = 6, 8
	case "spacious":
		gapIn, gapOut = 12, 16
	}
	shadow := sw.ShadowOff > 0
	switch ap.Shadow {
	case "on":
		shadow = true
	case "off":
		shadow = false
	}
	barH := 16
	switch ap.Density {
	case "compact":
		barH = 13
	case "regular":
		barH = 16
	case "spacious":
		barH = 20
	}
	wall := sw.Wall
	if ap.Wallpaper == "none" {
		wall = ""
	} else if ap.Wallpaper != "" {
		wall = ap.Wallpaper
	}
	macosChrome := a.s.mode == "" || a.s.mode == "macos"

	tone := "Dark"
	if sw.Light {
		tone = "Light"
	}
	accentLabel := "Theme"
	if ap.Accent != "" {
		accentLabel = ap.Accent
		for _, p := range accentPresets {
			if p.Name == ap.Accent {
				accentLabel = p.Label
				break
			}
		}
	}
	caption := fmt.Sprintf("%s · %s · Accent: %s · Wallpaper: %s", sw.Name, tone, accentLabel, func() string {
		if wall == "" {
			return "Solid"
		}
		return wallShortName(wall)
	}())

	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						w := gtx.Constraints.Max.X
						h := gtx.Dp(148)
						box := image.Rect(0, 0, w, h)
						radPx := gtx.Dp(style.ButtonRadius)
						defer gioclip.UniformRRect(box, radPx).Push(gtx.Ops).Pop()

						// Backdrop (solid or vertical gradient bands).
						if sw.Page == sw.Page2 {
							paint.FillShape(gtx.Ops, sw.Page, gioclip.Rect(box).Op())
						} else {
							const bands = 12
							for i := range bands {
								y0 := i * h / bands
								y1 := (i + 1) * h / bands
								c := style.Mix(sw.Page2, sw.Page, float64(i)/float64(bands-1))
								paint.FillShape(gtx.Ops, c, gioclip.Rect(image.Rect(0, y0, w, y1)).Op())
							}
						}

						// Symbolic wallpaper cue behind the windows.
						drawMiniWallpaper(gtx, box, wall, sw, accent)

						// Miniature top bar.
						topY := 0
						if showBar {
							bh := gtx.Dp(unit.Dp(barH))
							barRect := image.Rect(0, 0, w, bh)
							paint.FillShape(gtx.Ops, sw.BarBG, gioclip.Rect(barRect).Op())
							paint.FillShape(gtx.Ops, sw.BorderIdle, gioclip.Rect(image.Rect(0, bh-1, w, bh)).Op())
							dot := gtx.Dp(6)
							dotY := (bh - dot) / 2
							panel.Rounded(gtx, image.Rect(gtx.Dp(8), dotY, gtx.Dp(8)+dot, dotY+dot), 3, accent)
							panel.Rounded(gtx, image.Rect(gtx.Dp(20), dotY+1, gtx.Dp(48), dotY+dot-1), 2, style.Mix(sw.BarFG, sw.BarBG, 0.55))
							panel.Rounded(gtx, image.Rect(w-gtx.Dp(38), dotY+1, w-gtx.Dp(8), dotY+dot-1), 2, style.Mix(sw.BarFG, sw.BarBG, 0.45))
							topY = bh
						}

						// Two miniature windows inside the remaining desktop area.
						goPx := gtx.Dp(unit.Dp(max(4, gapOut)))
						giPx := gtx.Dp(unit.Dp(max(0, gapIn)))
						winR := unit.Dp(min(12, rad*3/4))
						bwPx := gtx.Dp(unit.Dp(bw))
						var leftWin, rightWin image.Rectangle
						if macosChrome {
							// Floating windows with breathing room so the wallpaper shows through.
							padX := max(goPx, gtx.Dp(18))
							padY := max(goPx, gtx.Dp(12))
							area := image.Rect(padX, topY+padY, w-padX, h-padY)
							lw := area.Dx() * 54 / 100
							rw := area.Dx() * 42 / 100
							leftWin = image.Rect(area.Min.X, area.Min.Y, area.Min.X+lw, area.Max.Y-gtx.Dp(4))
							rightWin = image.Rect(area.Max.X-rw, area.Min.Y+gtx.Dp(10), area.Max.X, area.Max.Y)
						} else {
							// Tiled windows reflecting the exact tiling gaps.
							area := image.Rect(goPx, topY+goPx, w-goPx, h-goPx)
							mid := area.Min.X + (area.Dx()*58)/100
							leftWin = image.Rect(area.Min.X, area.Min.Y, max(area.Min.X+20, mid-giPx/2), area.Max.Y)
							rightWin = image.Rect(min(area.Max.X-20, mid+(giPx+1)/2), area.Min.Y, area.Max.X, area.Max.Y)
						}

						drawMiniWindow(gtx, rightWin, winR, bwPx, sw.BorderIdle, look, shadow, sw.Light, macosChrome, false)
						drawMiniWindow(gtx, leftWin, winR, bwPx, accent, look, shadow, sw.Light, macosChrome, true)

						// Thin outer outline for the preview viewport.
						return layout.Dimensions{Size: image.Pt(w, h)}
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(panel.Line(a.th, 12, caption, a.muted())),
				)
			})
		})
	}
}

func drawMiniWallpaper(gtx layout.Context, box image.Rectangle, wall string, sw styleSwatch, accent color.NRGBA) {
	if wall == "" {
		return
	}
	w, h := box.Dx(), box.Dy()
	switch {
	case wall == wm.WallpaperOcean || wall == "godeep_wallpaper_ocean.jpeg":
		// Underwater ocean scene: sunlit cyan surface fading to abyssal teal,
		// diagonal sunbeams, glowing M1 silicon traces, and scuba flashlight glow.
		const bands = 8
		top := color.NRGBA{0x15, 0x6d, 0x86, 0xff}
		bot := color.NRGBA{0x07, 0x1e, 0x2a, 0xff}
		for i := range bands {
			y0 := box.Min.Y + i*h/bands
			y1 := box.Min.Y + (i+1)*h/bands
			c := style.Mix(bot, top, float64(i)/float64(bands-1))
			paint.FillShape(gtx.Ops, c, gioclip.Rect(image.Rect(box.Min.X, y0, box.Max.X, y1)).Op())
		}
		// Sunbeams streaming from top center.
		rayCol := color.NRGBA{0x4b, 0xc9, 0xe0, 0x44}
		for _, frac := range []int{28, 46, 62} {
			rx := box.Min.X + w*frac/100
			rw := max(2, w*8/100)
			paint.FillShape(gtx.Ops, rayCol, gioclip.Rect(image.Rect(rx, box.Min.Y, rx+rw, box.Min.Y+h*55/100)).Op())
		}
		// Underwater M1 chip die + glowing cyan circuit traces on the seabed.
		chipW, chipH := max(6, w*22/100), max(4, h*22/100)
		cx, cy := box.Min.X+w*46/100, box.Min.Y+h*60/100
		trace := color.NRGBA{0x00, 0xbc, 0xd7, 0x99}
		paint.FillShape(gtx.Ops, trace, gioclip.Rect(image.Rect(box.Min.X+w*16/100, cy, box.Min.X+w*82/100, cy+max(1, h/36))).Op())
		panel.Rounded(gtx, image.Rect(cx-chipW/2, cy-chipH/2, cx+chipW/2, cy+chipH/2), 3, color.NRGBA{0x1c, 0x3b, 0x47, 0xff})
		// Scuba gopher & warm flashlight beam at upper-right of the die.
		beamR := max(3, min(w, h)/10)
		bx, by := box.Min.X+w*68/100, box.Min.Y+h*44/100
		panel.Rounded(gtx, image.Rect(bx-beamR, by-beamR, bx+beamR, by+beamR), unit.Dp(beamR), color.NRGBA{0xf5, 0xd4, 0x6b, 0xcc})
	case wall == wm.WallpaperMars:
		// Warm sky horizon glow, pale sun halo, and dark dune foreground.
		paint.FillShape(gtx.Ops, color.NRGBA{0x5a, 0x36, 0x26, 0xff}, gioclip.Rect(box).Op())
		paint.FillShape(gtx.Ops, color.NRGBA{0xc8, 0x82, 0x4b, 0xff}, gioclip.Rect(image.Rect(box.Min.X, box.Min.Y+h*32/100, box.Max.X, box.Min.Y+h*68/100)).Op())
		sun := max(4, min(gtx.Dp(18), min(w, h)*28/100))
		sx, sy := box.Min.X+w*30/100, box.Min.Y+h*56/100
		panel.Rounded(gtx, image.Rect(sx-sun, sy-sun, sx+sun, sy+sun), unit.Dp(sun), color.NRGBA{0x95, 0xbe, 0xdc, 0xff})
		panel.Rounded(gtx, image.Rect(sx-sun/3, sy-sun/3, sx+sun/3, sy+sun/3), unit.Dp(max(2, sun/3)), color.NRGBA{0xf5, 0xf6, 0xf0, 0xff})
		paint.FillShape(gtx.Ops, color.NRGBA{0x38, 0x21, 0x19, 0xff}, gioclip.Rect(image.Rect(box.Min.X, box.Min.Y+h*66/100, box.Max.X, box.Max.Y)).Op())
	case wall == wm.WallpaperIsometric || wall == "godeep_isometric.jpeg":
		// Subtle centered geometric emblem in the accent tint.
		sz := min(w, h) * 48 / 100
		cx, cy := box.Min.X+w/2, box.Min.Y+h*52/100
		tint := style.Mix(accent, sw.Page, 0.28)
		panel.Rounded(gtx, image.Rect(cx-sz/2, cy-sz/2, cx+sz/2, cy+sz/2), 6, tint)
		inner := sz * 55 / 100
		panel.Rounded(gtx, image.Rect(cx-inner/2, cy-inner/2, cx+inner/2, cy+inner/2), 4, style.Mix(accent, sw.Page, 0.50))
	default:
		// Stored photo / imported asset wallpaper cue: rich layered landscape bands.
		c1 := style.Mix(accent, sw.Page, 0.26)
		c2 := style.Mix(sw.Text, sw.Page, 0.16)
		paint.FillShape(gtx.Ops, c1, gioclip.Rect(image.Rect(box.Min.X, box.Min.Y+h*36/100, box.Max.X, box.Max.Y)).Op())
		paint.FillShape(gtx.Ops, c2, gioclip.Rect(image.Rect(box.Min.X, box.Min.Y+h*68/100, box.Max.X, box.Max.Y)).Op())
	}
}

func drawMiniWindow(gtx layout.Context, r image.Rectangle, rad unit.Dp, bw int, border color.NRGBA, look style.Look, shadow, light, macos, focused bool) {
	if r.Dx() < 16 || r.Dy() < 16 {
		return
	}
	if shadow {
		sh := gtx.Dp(4)
		sc := color.NRGBA{0x08, 0x09, 0x0e, 0x99}
		if light {
			sc = color.NRGBA{0x64, 0x6b, 0x78, 0x55}
		}
		panel.Rounded(gtx, r.Add(image.Pt(sh, sh)), rad, sc)
	}
	if bw > 0 {
		panel.Rounded(gtx, r, rad, border)
	}
	inner := r.Inset(bw)
	inRad := max(0, rad-1)
	panel.Rounded(gtx, inner, inRad, look.Page)
	defer gioclip.UniformRRect(inner, gtx.Dp(inRad)).Push(gtx.Ops).Pop()

	contentTop := inner.Min.Y
	if macos {
		th := gtx.Dp(12)
		paint.FillShape(gtx.Ops, look.Side, gioclip.Rect(image.Rect(inner.Min.X, inner.Min.Y, inner.Max.X, inner.Min.Y+th)).Op())
		d := gtx.Dp(4)
		y := inner.Min.Y + (th-d)/2
		dots := []color.NRGBA{style.Bad, style.Warn, style.Good}
		if !focused {
			dots = []color.NRGBA{look.Control, look.Control, look.Control}
		}
		for i, c := range dots {
			x := inner.Min.X + gtx.Dp(5) + i*(d+gtx.Dp(3))
			panel.Rounded(gtx, image.Rect(x, y, x+d, y+d), 2, c)
		}
		contentTop += th
	}
	body := image.Rect(inner.Min.X, contentTop, inner.Max.X, inner.Max.Y)
	if focused {
		// Mini sidebar + 2 mini cards + primary accent button pill.
		sw := min(gtx.Dp(42), body.Dx()/3)
		paint.FillShape(gtx.Ops, look.Side, gioclip.Rect(image.Rect(body.Min.X, body.Min.Y, body.Min.X+sw, body.Max.Y)).Op())
		panel.Rounded(gtx, image.Rect(body.Min.X+gtx.Dp(5), body.Min.Y+gtx.Dp(6), body.Min.X+sw-gtx.Dp(5), body.Min.Y+gtx.Dp(14)), 3, look.Tint)
		px := body.Min.X + sw + gtx.Dp(8)
		pw := body.Max.X - px - gtx.Dp(8)
		if pw > gtx.Dp(20) {
			c1 := image.Rect(px, body.Min.Y+gtx.Dp(8), px+pw, body.Min.Y+gtx.Dp(26))
			panel.Rounded(gtx, c1, 4, look.Card)
			panel.Rounded(gtx, image.Rect(c1.Min.X+gtx.Dp(6), c1.Min.Y+gtx.Dp(6), c1.Min.X+pw/2, c1.Min.Y+gtx.Dp(11)), 2, look.Text)
			panel.Rounded(gtx, image.Rect(c1.Max.X-gtx.Dp(28), c1.Min.Y+gtx.Dp(4), c1.Max.X-gtx.Dp(5), c1.Max.Y-gtx.Dp(4)), 3, look.Accent)

			c2 := image.Rect(px, c1.Max.Y+gtx.Dp(5), px+pw, min(body.Max.Y-gtx.Dp(6), c1.Max.Y+gtx.Dp(23)))
			if c2.Dy() > gtx.Dp(8) {
				panel.Rounded(gtx, c2, 4, look.Card)
				panel.Rounded(gtx, image.Rect(c2.Min.X+gtx.Dp(6), c2.Min.Y+gtx.Dp(6), c2.Min.X+pw*2/5, c2.Min.Y+gtx.Dp(11)), 2, look.Muted)
			}
		}
	} else {
		// Idle window: terminal-like text lines.
		px := body.Min.X + gtx.Dp(8)
		for i, frac := range []int{60, 45, 72} {
			y := body.Min.Y + gtx.Dp(10) + i*gtx.Dp(11)
			if y+gtx.Dp(5) > body.Max.Y-gtx.Dp(6) {
				break
			}
			lw := max(gtx.Dp(12), (body.Dx()-gtx.Dp(16))*frac/100)
			c := look.Muted
			if i == 0 {
				c = style.Mix(look.Text, look.Page, 0.65)
			}
			panel.Rounded(gtx, image.Rect(px, y, px+lw, y+gtx.Dp(4)), 2, c)
		}
	}
}

// themeCard renders one style sheet with its 3-dot palette swatch.
func (a *settingsApp) themeCard(s styleSwatch, sub string, current bool, use func()) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				ctrl := a.use("style\x00"+s.Name, current, use)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return paletteDots(gtx, s.Page, s.Text, s.Accent, panel.Look(a.th).Edge)
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(a.th, 12, sub)
						l.Color = a.muted()
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(panel.Line(a.th, 14, s.Name, a.th.Fg)),
							layout.Rigid(l.Layout))
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(ctrl),
				)
			})
		})
	}
}

// paletteDots draws three crisp circular color swatches (page, text, accent).
func paletteDots(gtx layout.Context, page, text, accent, edge color.NRGBA) layout.Dimensions {
	d := gtx.Dp(14)
	gap := gtx.Dp(4)
	r := unit.Dp(7)
	cols := []color.NRGBA{page, text, accent}
	w := len(cols)*d + (len(cols)-1)*gap
	for i, c := range cols {
		x := i * (d + gap)
		box := image.Rect(x, 0, x+d, d)
		panel.Rounded(gtx, box, r, edge)
		panel.Rounded(gtx, box.Inset(max(1, gtx.Dp(1))), r-1, c)
	}
	return layout.Dimensions{Size: image.Pt(w, d)}
}

// accentCard renders clickable circular swatches for Theme default + all named
// accent presets.
func (a *settingsApp) accentCard(sw styleSwatch, ap *appearancePref, set func(func(*appearancePref))) layout.Widget {
	type item struct {
		key   string
		label string
		col   color.NRGBA
	}
	items := make([]item, 0, len(accentPresets)+1)
	items = append(items, item{key: "", label: "Theme", col: sw.Accent})
	for _, p := range accentPresets {
		items = append(items, item{key: p.Name, label: p.Label, col: p.Color})
	}
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				var kids []layout.FlexChild
				for i, it := range items {
					it := it
					id := "app-acc\x00" + it.key
					b := a.click[id]
					if b == nil {
						b = &widget.Clickable{}
						a.click[id] = b
					}
					if i > 0 {
						kids = append(kids, layout.Rigid(layout.Spacer{Width: 8}.Layout))
					}
					chosen := ap.Accent == it.key
					kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						for b.Clicked(gtx) {
							if !chosen {
								set(func(p *appearancePref) { p.Accent = it.key })
							}
						}
						return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									outer := gtx.Dp(26)
									box := image.Rect(0, 0, outer, outer)
									if chosen {
										panel.Rounded(gtx, box, 13, a.th.Fg)
										panel.Rounded(gtx, box.Inset(gtx.Dp(2)), 11, panel.Look(a.th).Card)
										panel.Rounded(gtx, box.Inset(gtx.Dp(4)), 9, it.col)
									} else {
										panel.Rounded(gtx, box.Inset(gtx.Dp(2)), 11, panel.Look(a.th).Edge)
										panel.Rounded(gtx, box.Inset(gtx.Dp(3)), 10, it.col)
									}
									return layout.Dimensions{Size: image.Pt(outer, outer)}
								}),
								layout.Rigid(layout.Spacer{Height: 3}.Layout),
								layout.Rigid(panel.Line(a.th, 10, it.label, func() color.NRGBA {
									if chosen {
										return a.th.Fg
									}
									return a.muted()
								}())),
							)
						})
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
			})
		})
	}
}

func (a *settingsApp) resetAppearanceCard(reset func()) layout.Widget {
	b := a.click["app-reset"]
	if b == nil {
		b = &widget.Clickable{}
		a.click["app-reset"] = b
	}
	return a.row("Reset appearance overrides", "Restore accent, wallpaper, corners, borders, gaps and bar to the active theme.", func(gtx layout.Context) layout.Dimensions {
		for b.Clicked(gtx) {
			reset()
		}
		return panel.Danger(a.th, b, "Reset")(gtx)
	})
}

// wallCard renders one wallpaper option with a miniature desktop thumbnail swatch.
func (a *settingsApp) wallCard(w wallOption, sw styleSwatch, accent color.NRGBA, current bool, use func(), remove func()) layout.Widget {
	previewWall := w.ID
	if previewWall == "" {
		previewWall = sw.Wall
	} else if previewWall == "none" {
		previewWall = ""
	}
	sub := w.Sub
	if w.ID == "" && sw.Wall != "" {
		sub = "Follows active theme (" + wallShortName(sw.Wall) + ")"
	}
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				ctrl := a.use("app-wall\x00"+w.ID, current, use)
				if remove != nil {
					ctrl = several(
						a.button("app-wall-rm\x00"+w.ID, "Remove", remove),
						ctrl,
					)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return wallThumb(gtx, previewWall, sw, accent, panel.Look(a.th).Edge)
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(a.th, 12, sub)
						l.Color = a.muted()
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(panel.Line(a.th, 14, w.Label, a.th.Fg)),
							layout.Rigid(l.Layout))
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(ctrl),
				)
			})
		})
	}
}

func wallThumb(gtx layout.Context, wall string, sw styleSwatch, accent, edge color.NRGBA) layout.Dimensions {
	tw, th := gtx.Dp(48), gtx.Dp(30)
	outer := image.Rect(0, 0, tw, th)
	panel.Rounded(gtx, outer, 6, edge)
	inner := outer.Inset(max(1, gtx.Dp(1)))
	radPx := gtx.Dp(5)
	defer gioclip.UniformRRect(inner, radPx).Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, sw.Page, gioclip.Rect(inner).Op())
	drawMiniWallpaper(gtx, inner, wall, sw, accent)
	return layout.Dimensions{Size: image.Pt(tw, th)}
}

// wallpaperImportRow lets the user paste/type a file or asset path or open an
// inline VFS browser to pick any PNG, JPEG or WebP asset with one click.
func (a *settingsApp) wallpaperImportRow() layout.Widget {
	browseLabel := "Browse…"
	if a.wall.open {
		browseLabel = "Hide Browser"
	}
	return a.row("Add image or asset", "Import any PNG, JPEG or WebP file or asset into godeep.db.", several(
		a.field("app-wall-path", "/Volumes/... or assets/...", "", 190, 0, func(s string) {
			a.importWallpaperPath(s)
		}),
		a.button("app-wall-import", "Import & Use", func() {
			a.importWallpaperPath(a.typed("app-wall-path"))
		}),
		a.button("app-wall-browse", browseLabel, func() {
			a.wall.open = !a.wall.open
			if a.wall.open && a.wall.dir == "" {
				a.browseWallDir("")
			}
		}),
	))
}

func (a *settingsApp) importWallpaperPath(p string) {
	p = strings.TrimSpace(p)
	if p == "" {
		a.note, a.bad = "Enter a file path or click Browse… to pick an image asset.", true
		return
	}
	a.work(func(ctx context.Context) error {
		opt, err := importAndSetWallpaper(ctx, a.env, p)
		if err != nil {
			return err
		}
		a.done <- func() {
			a.s.appear.Wallpaper = opt.ID
			delete(a.edits, "app-wall-path")
			a.note, a.bad = "Wallpaper set to "+opt.Label, false
		}
		return nil
	}, nil)
}

func (a *settingsApp) deleteWallpaper(wallID string) {
	a.work(func(ctx context.Context) error {
		_, err := removeCustomWallpaper(ctx, a.env, wallID)
		return err
	}, func(err error) {
		if err == nil {
			a.note, a.bad = "Removed "+wallShortName(wallID), false
		}
	})
}

// discoverWallPlaces builds quick-jump folders (including any reachable assets/
// folder) and chooses the best initial folder when dir == "".
func discoverWallPlaces(ctx context.Context, env Env) (places []wallPlace, startDir string) {
	seen := map[string]bool{}
	addPlace := func(label, p string) {
		if p == "" || seen[p] {
			return
		}
		if p != "/" {
			fsys, rel, err := openPath(ctx, env, p)
			if err != nil {
				return
			}
			info, err := fs.Stat(fsys, rel)
			if err != nil || !info.IsDir() {
				return
			}
		}
		seen[p] = true
		places = append(places, wallPlace{label: label, path: p})
	}

	// Check for an assets directory near env.Cwd, on /Volumes/host, or on GODEEPDATA.
	var assetDirs []string
	if env.Cwd != "" && env.Cwd != "/" {
		cwd := strings.TrimRight(strings.ReplaceAll(env.Cwd, "\\", "/"), "/")
		assetDirs = append(assetDirs, cwd+"/assets", cwd)
	}
	assetDirs = append(assetDirs, "/Volumes/host/assets", "/Volumes/GODEEPDATA/assets", "/Documents", "/Pictures")
	for _, cand := range assetDirs {
		if strings.HasSuffix(cand, "/assets") {
			addPlace("assets", cand)
			if startDir == "" && seen[cand] {
				startDir = cand
			}
		}
	}
	if env.Cwd != "" && env.Cwd != "/" {
		cwd := strings.TrimRight(strings.ReplaceAll(env.Cwd, "\\", "/"), "/")
		addPlace("Current", cwd)
		if startDir == "" && seen[cwd] {
			startDir = cwd
		}
	}
	for _, v := range userVolumes(ctx, env) {
		mp := vfs.MountPoint(v)
		addPlace(v, mp)
		if startDir == "" && (v == "Documents" || v == "GODEEPDATA" || v == "host") {
			startDir = mp
		}
	}
	addPlace("Volumes", "/")
	if startDir == "" {
		startDir = "/"
	}
	return places, startDir
}

func readWallDirEntries(ctx context.Context, env Env, dir string) ([]wallFileEntry, error) {
	if dir == "" || dir == "/" {
		var out []wallFileEntry
		for _, v := range userVolumes(ctx, env) {
			out = append(out, wallFileEntry{name: v, path: vfs.MountPoint(v), dir: true})
		}
		return out, nil
	}
	fsys, rel, err := openPath(ctx, env, dir)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(dir, "/")
	var dirs, pics []wallFileEntry
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := base + "/" + name
		if e.IsDir() {
			dirs = append(dirs, wallFileEntry{name: name, path: full, dir: true})
			continue
		}
		if !isWallpaperAsset(name) || strings.HasSuffix(strings.ToLower(name), ".screen.webp") {
			continue
		}
		var sz int64
		if info, ierr := e.Info(); ierr == nil {
			sz = info.Size()
		}
		pics = append(pics, wallFileEntry{name: name, path: full, size: sz})
	}
	slices.SortFunc(dirs, func(a, b wallFileEntry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	slices.SortFunc(pics, func(a, b wallFileEntry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	return append(pics, dirs...), nil
}

func (a *settingsApp) browseWallDir(target string) {
	a.wall.loading = true
	a.work(func(ctx context.Context) error {
		places, defDir := discoverWallPlaces(ctx, a.env)
		dir := target
		if dir == "" {
			dir = defDir
		}
		entries, err := readWallDirEntries(ctx, a.env, dir)
		if err != nil && target == "" && dir != "/" {
			dir = "/"
			entries, err = readWallDirEntries(ctx, a.env, dir)
		}
		a.done <- func() {
			a.wall.loading = false
			a.wall.places = places
			if err == nil {
				a.wall.dir = dir
				a.wall.entries = entries
			}
		}
		return err
	}, nil)
}

func wallParentDir(dir string) string {
	dir = strings.TrimRight(dir, "/")
	if dir == "" || dir == "/" || dir == "/Volumes" {
		return "/"
	}
	parent := path.Dir(dir)
	if parent == "." || parent == "/Volumes" {
		return "/"
	}
	return parent
}

func (a *settingsApp) wallBrowserCard() layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				var rows []layout.FlexChild

				// Quick-jump bar (assets, volumes, Up).
				var jumps []layout.Widget
				if a.wall.dir != "" && a.wall.dir != "/" {
					parent := wallParentDir(a.wall.dir)
					jumps = append(jumps, a.button("wall-up", "Up", func() { a.browseWallDir(parent) }))
				}
				for _, pl := range a.wall.places {
					pl := pl
					id := "wall-pl\x00" + pl.path
					b := a.click[id]
					if b == nil {
						b = &widget.Clickable{}
						a.click[id] = b
					}
					active := a.wall.dir == pl.path
					jumps = append(jumps, func(gtx layout.Context) layout.Dimensions {
						for b.Clicked(gtx) {
							if !active {
								a.browseWallDir(pl.path)
							}
						}
						if active {
							return panel.Primary(a.th, b, pl.label)(gtx)
						}
						return panel.Button(a.th, b, pl.label)(gtx)
					})
				}
				if len(jumps) > 0 {
					rows = append(rows,
						layout.Rigid(several(jumps...)),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
					)
				}

				loc := a.wall.dir
				if loc == "" {
					loc = "/"
				}
				rows = append(rows,
					layout.Rigid(panel.Line(a.th, 12, "Folder: "+loc, a.muted())),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
				)

				switch {
				case a.wall.loading && len(a.wall.entries) == 0:
					rows = append(rows, layout.Rigid(panel.Line(a.th, 13, "Scanning images and folders…", a.muted())))
				case len(a.wall.entries) == 0:
					rows = append(rows, layout.Rigid(panel.Line(a.th, 13, "No PNG, JPEG or WebP images or subfolders here.", a.muted())))
				default:
					const maxShown = 24
					shown := a.wall.entries
					if len(shown) > maxShown {
						shown = shown[:maxShown]
					}
					for i, ent := range shown {
						ent := ent
						if i > 0 {
							rows = append(rows, layout.Rigid(layout.Spacer{Height: 6}.Layout))
						}
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							var label, meta string
							var act layout.Widget
							if ent.dir {
								label = ent.name + "/"
								meta = "Folder"
								act = a.button("wall-dir\x00"+ent.path, "Open", func() {
									a.browseWallDir(ent.path)
								})
							} else {
								label = ent.name
								meta = size(ent.size)
								id := "wall-pick\x00" + ent.path
								b := a.click[id]
								if b == nil {
									b = &widget.Clickable{}
									a.click[id] = b
								}
								act = func(gtx layout.Context) layout.Dimensions {
									for b.Clicked(gtx) {
										a.importWallpaperPath(ent.path)
									}
									return panel.Primary(a.th, b, "Use as Wallpaper")(gtx)
								}
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(panel.Line(a.th, 13, label, a.th.Fg)),
										layout.Rigid(layout.Spacer{Width: 8}.Layout),
										layout.Rigid(panel.Line(a.th, 12, meta, a.muted())),
									)
								}),
								layout.Rigid(layout.Spacer{Width: 10}.Layout),
								layout.Rigid(act),
							)
						}))
					}
					if len(a.wall.entries) > maxShown {
						rows = append(rows,
							layout.Rigid(layout.Spacer{Height: 6}.Layout),
							layout.Rigid(panel.Line(a.th, 12, fmt.Sprintf("Showing %d of %d items — enter a path above to pick another file.", maxShown, len(a.wall.entries)), a.muted())),
						)
					}
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		})
	}
}
