package sh

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

func TestAppearancePrefValidation(t *testing.T) {
	for args, wantErr := range map[string]string{
		"accent gopher":      "",
		"accent Purple":      "",
		"accent #ff6b6b":     "",
		"accent #abc":        "",
		"accent default":     "",
		"accent neon-ultrav": "unknown accent",
		"wallpaper none":     "",
		"wallpaper ocean":    "",
		"wallpaper mars":     "",
		"wallpaper gopher":   "",
		"wallpaper default":  "",
		"fit cover":          "",
		"fit fill":           "",
		"fit contain":        "",
		"fit center":         "",
		"fit auto":           "",
		"fit stretch":        "wallpaper fit",
		"corners square":     "",
		"corners subtle":     "",
		"corners rounded":    "",
		"corners large":      "",
		"corners theme":      "",
		"corners huge":       "corners",
		"border none":        "",
		"border thin":        "",
		"border medium":      "",
		"border bold":        "",
		"border thick":       "border",
		"gaps none":          "",
		"gaps tight":         "",
		"gaps normal":        "",
		"gaps spacious":      "",
		"gaps giant":         "gaps",
		"shadow on":          "",
		"shadow off":         "",
		"shadow maybe":       "shadow",
		"bar show":           "",
		"bar hide":           "",
		"bar bottom":         "bar",
		"density compact":    "",
		"density regular":    "",
		"density spacious":   "",
		"density dense":      "density",
		"bogus value":        "unknown appearance setting",
	} {
		a := defAppearance
		err := a.set(strings.Fields(args))
		if (err == nil) != (wantErr == "") || err != nil && !strings.Contains(err.Error(), wantErr) {
			t.Errorf("set(%q): err=%v, want %q", args, err, wantErr)
		}
	}
	if _, canon, ok := parseHexRGB("#AbC"); !ok || canon != "#aabbcc" {
		t.Errorf("parseHexRGB(#AbC) = %q %v", canon, ok)
	}
	var a appearancePref
	if err := a.set([]string{"wallpaper", "ocean"}); err != nil || a.Wallpaper != wm.WallpaperOcean {
		t.Errorf("wallpaper ocean -> %q %v", a.Wallpaper, err)
	}
	if err := a.set([]string{"wallpaper", "mars"}); err != nil || a.Wallpaper != wm.WallpaperMars {
		t.Errorf("wallpaper mars -> %q %v", a.Wallpaper, err)
	}
	if err := a.set([]string{"wallpaper", "isometric"}); err != nil || a.Wallpaper != wm.WallpaperIsometric {
		t.Errorf("wallpaper isometric -> %q %v", a.Wallpaper, err)
	}
}

func TestApplyAppearance(t *testing.T) {
	sheet, err := wm.Style("godeep")
	if err != nil {
		t.Fatal(err)
	}
	base, _, err := wm.FromSheet(sheet, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Empty pref leaves theme and pad untouched.
	th := base
	pad := 14.0
	applyAppearance(&th, &pad, defAppearance, nil, 2)
	if th.BarAccent != base.BarAccent || th.CornerRadius != base.CornerRadius || th.BorderW != base.BorderW || pad != 14 {
		t.Fatalf("default appearance mutated theme: %+v pad=%v", th, pad)
	}

	// Full overrides at scale 2.
	pic := image.NewRGBA(image.Rect(0, 0, 4, 4))
	ap := appearancePref{
		Accent:       "purple",
		Wallpaper:    "custom/photo.webp",
		WallpaperFit: "contain",
		Corners:      "large",
		Border:       "bold",
		Gaps:         "spacious",
		Shadow:       "on",
		Bar:          "hide",
		Density:      "compact",
	}
	applyAppearance(&th, &pad, ap, pic, 2)
	wantPurple := color.RGBA{0xa8, 0x55, 0xf7, 0xff}
	if th.BarAccent != wantPurple || th.BorderFocus != wantPurple {
		t.Errorf("accent %v / %v, want %v", th.BarAccent, th.BorderFocus, wantPurple)
	}
	if th.Wallpaper != "custom/photo.webp" || th.WallpaperImage != pic || th.WallpaperFit != "contain" {
		t.Errorf("wallpaper %q img=%v fit=%q", th.Wallpaper, th.WallpaperImage != nil, th.WallpaperFit)
	}
	if th.CornerRadius != 32 || th.BorderW != 6 || th.GapsIn != 24 || th.GapsOut != 32 {
		t.Errorf("geometry r=%d bw=%d gaps=%d/%d", th.CornerRadius, th.BorderW, th.GapsIn, th.GapsOut)
	}
	if th.ShadowOff != 12 || th.ShowBar || th.TopBarH != 48 || pad != 8 {
		t.Errorf("chrome shadow=%d bar=%v barH=%d pad=%v", th.ShadowOff, th.ShowBar, th.TopBarH, pad)
	}

	// Wallpaper "none" clears picture.
	applyAppearance(&th, &pad, appearancePref{Wallpaper: "none"}, pic, 2)
	if th.Wallpaper != "" || th.WallpaperImage != nil {
		t.Errorf("wallpaper none left %q %v", th.Wallpaper, th.WallpaperImage)
	}
}

func TestAppearanceCmd(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := appearanceCmd(ctx, env, nil, args); err != nil {
			t.Fatalf("appearance %v: %v", args, err)
		}
		return out.String()
	}

	if s := run(); !strings.Contains(s, "theme     godeep") || !strings.Contains(s, "accent    theme") {
		t.Errorf("initial:\n%s", s)
	}
	run("light")
	if s := run(); !strings.Contains(s, "theme     godeep-light") {
		t.Errorf("after light:\n%s", s)
	}
	if s := run("theme"); !strings.Contains(s, "* godeep-light") || !strings.Contains(s, "  godeep\n") {
		t.Errorf("theme list:\n%s", s)
	}
	run("accent", "#ff6b6b")
	run("wallpaper", "mars")
	run("fit", "contain")
	run("corners", "square")
	run("border", "thin")
	run("gaps", "tight")
	run("shadow", "on")
	run("bar", "hide")
	run("density", "spacious")

	s := run()
	for _, want := range []string{"#ff6b6b", wm.WallpaperMars, "contain", "square", "thin", "tight", "on", "hide", "spacious"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	run("reset")
	if s := run(); !strings.Contains(s, "accent    theme") || !strings.Contains(s, "corners   theme") {
		t.Errorf("after reset:\n%s", s)
	}
	run("dark")
	if s := run(); !strings.Contains(s, "theme     godeep\n") {
		t.Errorf("after dark:\n%s", s)
	}
	if err := appearanceCmd(ctx, env, nil, []string{"theme", "nonexistent"}); err == nil {
		t.Error("nonexistent theme succeeded")
	}

	// Verify wallpaper list, direct VFS asset import, and removal.
	if ls := run("wallpaper"); !strings.Contains(ls, wm.WallpaperOcean) || !strings.Contains(ls, "GoDeep Ocean") {
		t.Errorf("wallpaper list missing GoDeep Ocean:\n%s", ls)
	}
	var pngBuf bytes.Buffer
	sample := image.NewNRGBA(image.Rect(0, 0, 16, 10))
	for y := range 10 {
		for x := range 16 {
			sample.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 12), G: 0x90, B: 0xc8, A: 0xff})
		}
	}
	if err := png.Encode(&pngBuf, sample); err != nil {
		t.Fatal(err)
	}
	wfs, rel, err := writable(ctx, env, "/Volumes/GODEEPDATA/ocean_asset.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := wfs.WriteFile(rel, pngBuf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if got := run("wallpaper", "/Volumes/GODEEPDATA/ocean_asset.png"); !strings.Contains(got, "wallpapers/ocean_asset.png") {
		t.Errorf("import wallpaper output:\n%s", got)
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if decoded := loadOverrideWallpaper(ctx, st, "godeep", "wallpapers/ocean_asset.png"); decoded == nil || decoded.Bounds().Dx() != 16 || decoded.Bounds().Dy() != 10 {
		t.Fatalf("loadOverrideWallpaper decoded = %v", decoded)
	}
	// Verify readFastSys preserves appearance and custom wallpapers across Settings refreshes.
	fast := readFastSys(ctx, env)
	if fast.appear.Wallpaper != "wallpapers/ocean_asset.png" {
		t.Errorf("readFastSys appear.Wallpaper = %q, want wallpapers/ocean_asset.png", fast.appear.Wallpaper)
	}
	foundCustom := false
	for _, w := range fast.walls {
		if w.ID == "wallpapers/ocean_asset.png" && w.Custom {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Errorf("readFastSys walls missing custom imported asset: %+v", fast.walls)
	}
	run("wallpaper", "rm", "ocean_asset.png")
	if s := run(); !strings.Contains(s, "wallpaper theme") {
		t.Errorf("after removing active custom wallpaper, expected fallback to theme:\n%s", s)
	}
}

func TestSettingsAppearancePane(t *testing.T) {
	ctx, env, _, _ := filesEnv(t)
	st, err := godeepDB(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Images("omarchy-tokyo-night").Put(ctx, settings.Image{
		Name: "0-liftoff.webp", Width: 3456, Height: 2234,
		Data: []byte("RIFF\x00\x00\x00\x00WEBP"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Images("omarchy-tokyo-night").Put(ctx, settings.Image{
		Name: "0-liftoff.screen.webp", Width: 3456, Height: 2234,
		Data: []byte("RIFF\x00\x00\x00\x00WEBP"),
	}); err != nil {
		t.Fatal(err)
	}

	walls := readWallOptions(ctx, st)
	foundLiftoff, foundRendition := false, false
	for _, w := range walls {
		if w.ID == "omarchy-tokyo-night/0-liftoff.webp" {
			foundLiftoff = true
		}
		if strings.Contains(w.ID, ".screen.webp") {
			foundRendition = true
		}
	}
	if !foundLiftoff || foundRendition {
		t.Fatalf("walls: foundLiftoff=%v foundRendition=%v (%+v)", foundLiftoff, foundRendition, walls)
	}

	swatches := readStyleSwatches(ctx, st)
	if len(swatches) < 4 {
		t.Fatalf("expected at least 4 built-in swatches, got %d", len(swatches))
	}

	// Render dark Appearance pane with default Ocean wallpaper + inline asset browser open.
	var assetPNG bytes.Buffer
	mini := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	mini.SetNRGBA(0, 0, color.NRGBA{0x12, 0x68, 0x82, 0xff})
	if err := png.Encode(&assetPNG, mini); err != nil {
		t.Fatal(err)
	}
	if wfs, rel, werr := writable(ctx, env, "/ram/reef.png"); werr == nil {
		_ = wfs.WriteFile(rel, assetPNG.Bytes())
	}

	s := sysState{
		mode:     "macos",
		style:    "godeep",
		swatches: swatches,
		walls:    walls,
		appear:   appearancePref{Accent: "purple", Corners: "rounded", Gaps: "normal", Shadow: "on"},
	}
	d, a := settingsDriver(t, env, "appearance", s)
	a.applyLocalPalette()
	a.wall.open = true
	a.wall.dir = "/ram"
	a.wall.places = []wallPlace{{label: "ram", path: "/ram"}, {label: "Volumes", path: "/"}}
	a.wall.entries, _ = readWallDirEntries(ctx, env, "/ram")
	d.frame()
	d.shot("settings-appearance-dark")

	wantPurple := color.NRGBA{0xa8, 0x55, 0xf7, 0xff}
	if a.th.ContrastBg != wantPurple {
		t.Errorf("local palette accent %v, want %v", a.th.ContrastBg, wantPurple)
	}

	// Switch to Light theme and verify local palette adapts cleanly.
	sLight := s
	sLight.style = "godeep-light"
	sLight.appear = appearancePref{Wallpaper: wm.WallpaperMars, Corners: "large", Border: "medium", Shadow: "on"}
	a.live.Store(&sLight)
	a.s = sLight
	a.applyLocalPalette()
	d.frame()
	d.shot("settings-appearance-light")

	// Scroll to inspect accent swatches, wallpaper browser & cards, window controls and reset.
	a.list.ScrollTo(6)
	d.frame()
	d.shot("settings-appearance-controls")
	a.list.ScrollTo(11)
	d.frame()
	d.shot("settings-appearance-wallpapers")
	a.list.ScrollTo(17)
	d.frame()
	d.shot("settings-appearance-windows")

	if !isLightColor(a.th.Bg) {
		t.Errorf("godeep-light page %v is not light", a.th.Bg)
	}
	look := style.LookOf(a.th.Bg, a.th.Fg, a.th.ContrastBg)
	if look.Card.R >= look.Page.R {
		t.Errorf("light theme card %v should lift darker than page %v", look.Card, look.Page)
	}

	// Verify persistence through setPref.
	setPref(a, "appearance", defAppearance, func(p *appearancePref) { p.Accent = "green"; p.Corners = "square" })
	d.frame()
	got := deskPref(ctx, st, "appearance", defAppearance)
	if got.Accent != "green" || got.Corners != "square" {
		t.Errorf("persisted %+v, want green/square", got)
	}
}
