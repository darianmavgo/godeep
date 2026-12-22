package sh

import (
	"context"
	"fmt"
	"image"

	"godeep/kernel/font"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// deskAssets is what a style stored in godeep.db brings beside its sheet.
type deskAssets struct {
	pic        image.Image // the wallpaper (background-image), decoded; nil: none or built in
	mono, bold []byte      // the terminal font's files; nil: the built-in JetBrains Mono
}

// desktopStyle is the desktop's style sheet, wallpaper and terminal font. name "" is the
// one godeep.db names (desktop.style current, set by omarchystyle), else
// defaultStyle. A sheet stored in godeep.db (desktop.styles) comes before
// a built-in one of the same name, and its background-image is a picture
// from the images table under the style's name.
//
// A stored style that can't be used (a sheet that doesn't parse, a
// picture that doesn't decode) is reported and skipped: the desktop still
// starts, with the built-in style or without the picture.
func desktopStyle(ctx context.Context, env Env, name string) (*style.Sheet, deskAssets, error) {
	explicit := name != ""
	st, dbErr := godeepDB(ctx, env)
	if dbErr == nil && !explicit {
		var cur string
		if ok, err := st.Get(ctx, settings.DesktopStyle, "current", &cur); err == nil && ok && cur != "" {
			name = cur
		}
	}
	if name == "" {
		name = defaultStyle
	}
	if dbErr == nil {
		var ss settings.StyleSheet
		ok, err := st.Get(ctx, settings.DesktopStyles, name, &ss)
		if err == nil && ok {
			sheet, err := style.Parse(ss.GSS)
			if err == nil {
				as := deskAssets{pic: storedPicture(ctx, env, st, name, sheet)}
				as.mono, as.bold = storedFont(ctx, env, st, name)
				return sheet, as, nil
			}
			fmt.Fprintf(env.errOut(), "desktop: style %s in %s: %v\n", name, st.Path(), err)
		} else if err != nil {
			fmt.Fprintf(env.errOut(), "desktop: %s: %v\n", st.Path(), err)
		}
	}
	sheet, err := wm.Style(name)
	if err != nil && !explicit && name != defaultStyle {
		fmt.Fprintf(env.errOut(), "desktop: %v; using %s\n", err, defaultStyle)
		sheet, err = wm.Style(defaultStyle)
	}
	var as deskAssets
	if err == nil && dbErr == nil {
		as.mono, as.bold = storedFont(ctx, env, st, name)
	}
	return sheet, as, err
}

// storedPicture is the decoded background-image of the stored style name,
// or nil (none, a built-in picture, or one that isn't there).
func storedPicture(ctx context.Context, env Env, st *settings.Store, name string, sheet *style.Sheet) image.Image {
	bg, ok := sheet.Word("desktop", "background-image")
	if !ok || bg == "" || wm.KnownWallpaper(bg) {
		return nil
	}
	// The screen-sized copy first (omarchystyle makes one of a picture
	// larger than the Mac's panel): a fifth of the pixels to decode.
	img, ok, err := st.Images(name).Get(ctx, wm.RenditionName(bg))
	if err != nil || !ok {
		img, ok, err = st.Images(name).Get(ctx, bg)
	}
	if err != nil || !ok {
		fmt.Fprintf(env.errOut(), "desktop: style %s: no picture %s in %s (%v): solid background\n", name, bg, st.Path(), err)
		return nil
	}
	pic, err := wm.DecodePicture(img.Data)
	if err != nil {
		fmt.Fprintf(env.errOut(), "desktop: style %s: picture %s: %v: solid background\n", name, bg, err)
		return nil
	}
	return pic
}

// storedFont is the stored style name's terminal font files (regular and
// bold), falling back to the most recently stored font family in godeep.db
// (e.g. JetBrainsMono Nerd Font imported from Omarchy) so built-in styles
// like godeep still use the installed monospace/Nerd Font when available.
func storedFont(ctx context.Context, env Env, st *settings.Store, name string) (regular, bold []byte) {
	loadNS := func(ns string) ([]byte, []byte, bool) {
		fs := st.Fonts(ns)
		r, ok, err := fs.Get(ctx, "regular")
		if err != nil {
			fmt.Fprintf(env.errOut(), "desktop: style %s: font: %v: using JetBrains Mono\n", ns, err)
			return nil, nil, false
		}
		if !ok || len(r.Data) == 0 {
			return nil, nil, false
		}
		var bData []byte
		if b, ok, err := fs.Get(ctx, "bold"); err == nil && ok {
			bData = b.Data
		}
		return r.Data, bData, true
	}
	if r, b, ok := loadNS(name); ok {
		return r, b
	}
	nss, err := st.FontNamespaces(ctx)
	if err != nil {
		return nil, nil
	}
	for _, ns := range nss {
		if ns == name {
			continue
		}
		if r, b, ok := loadNS(ns); ok {
			return r, b
		}
	}
	return nil, nil
}

// terminalFont is the terminals' face at size pixels: the style's font
// from godeep.db, or the built-in JetBrains Mono when it has none or it doesn't parse.
func terminalFont(as deskAssets, size float64) (*font.Face, error) {
	if len(as.mono) > 0 {
		if f, err := font.MonoFrom(as.mono, as.bold, size); err == nil {
			return f, nil
		}
	}
	return font.Mono(size)
}
