package wm

import (
	"bytes"
	"image/color"
	"testing"
)

func TestOceanWallpaper(t *testing.T) {
	if !KnownWallpaper(WallpaperOcean) || !KnownWallpaper("godeep_wallpaper_ocean.jpeg") {
		t.Fatal("the default ocean picture (and jpeg alias) is not a built-in wallpaper")
	}
	img := oceanPicture()
	if img == nil || img.Bounds().Dx() < 2 || img.Bounds().Dy() < 2 {
		t.Fatal("godeep_wallpaper_ocean.webp did not decode")
	}
	bg := color.RGBA{0x2b, 0x2d, 0x31, 0xff}
	const w, h = 640, 400
	buf := CompositeBGRX(img, w, h, bg, bg)
	if len(buf) != w*h*4 {
		t.Fatalf("buf %d bytes", len(buf))
	}
	// Full-bleed ocean wallpaper should paint non-background pixels across corners and center.
	wantBG := []byte{bg.B, bg.G, bg.R, 0xff}
	for _, pt := range [][2]int{{0, 0}, {w - 1, 0}, {w / 2, h / 2}, {w - 1, h - 1}} {
		got := buf[pt[1]*w*4+pt[0]*4 : pt[1]*w*4+pt[0]*4+4]
		if bytes.Equal(got, wantBG) {
			t.Errorf("ocean pixel (%d,%d) = %v, equals flat background", pt[0], pt[1], got)
		}
	}
}

func TestIsometricWallpaper(t *testing.T) {
	if !KnownWallpaper(WallpaperIsometric) || !KnownWallpaper("godeep_isometric.jpeg") {
		t.Fatal("the isometric picture (and legacy jpeg alias) is not a built-in wallpaper")
	}
	img := isometricPicture()
	if img == nil || img.Bounds().Dx() < 2 || img.Bounds().Dy() < 2 {
		t.Fatal("godeep_isometric.webp did not decode")
	}
	// Corners of the embedded isometric picture must be transparent so it
	// composites cleanly onto any desktop background.
	_, _, _, a := img.At(0, 0).RGBA()
	if a != 0 {
		t.Fatalf("corner alpha = %#x, want 0 (transparent)", a)
	}
	bg := color.RGBA{0x2b, 0x2d, 0x31, 0xff}
	const w, h = 640, 400
	buf := ContainZoomBGRX(img, w, h, bg, bg, isometricZoom)
	if len(buf) != w*h*4 {
		t.Fatalf("buf %d bytes", len(buf))
	}
	px := func(x, y int) []byte { return buf[y*w*4+x*4 : y*w*4+x*4+4] }
	wantBG := []byte{bg.B, bg.G, bg.R, 0xff}
	// Outer 20% margin on all sides must be pure desktop background (2x zoomed out).
	for _, pt := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}, {w / 2, h / 10}, {w / 10, h / 2}} {
		if got := px(pt[0], pt[1]); !bytes.Equal(got, wantBG) {
			t.Errorf("margin pixel (%d,%d) = %v, want bg %v", pt[0], pt[1], got, wantBG)
		}
	}
	// Center must show the opaque isometric artwork, not the background.
	if got := px(w/2, h/2); bytes.Equal(got, wantBG) {
		t.Errorf("center pixel = %v, equals background (artwork missing)", got)
	}
}

func TestMarsSunrise(t *testing.T) {
	const w, h = 400, 240
	img := RenderWallpaper(WallpaperMars, w, h)
	if img == nil || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		t.Fatalf("picture %v", img)
	}
	if RenderWallpaper("0-liftoff.webp", w, h) != nil || RenderWallpaper(WallpaperMars, 1, h) != nil {
		t.Fatal("unknown name or a tiny size should not paint")
	}

	zenith := img.NRGBAAt(w-8, 4)
	if zenith.R <= zenith.G || zenith.G < zenith.B || zenith.R > 120 {
		t.Errorf("overhead sky %v, want dark rust", zenith)
	}

	// Far from the sun, just above where the dunes sit on the right.
	skyY := marsHorizon(w-8, w, h) - 4
	horizonSky := img.NRGBAAt(w-8, skyY)
	if horizonSky.R < 180 || horizonSky.R <= horizonSky.G || horizonSky.G <= horizonSky.B {
		t.Errorf("sky near the horizon %v, want pale apricot", horizonSky)
	}

	cx, cy, rad, _ := marsSun(w, h)
	disk := img.NRGBAAt(cx, cy)
	if disk.R < 230 || disk.G < 230 || disk.B < 230 {
		t.Errorf("sun %v at %d,%d, want near white", disk, cx, cy)
	}
	halo := img.NRGBAAt(cx, cy-rad*3)
	far := img.NRGBAAt(w-8, cy-rad*3)
	if halo.B < far.B+40 || halo.B <= halo.R {
		t.Errorf("halo %v should be bluer than the sky beside it %v", halo, far)
	}

	ground := img.NRGBAAt(w/2, h-6)
	if ground.R <= ground.G || ground.G < ground.B || ground.R > 80 {
		t.Errorf("foreground %v, want dark dust", ground)
	}

	left := marsHorizon(0, w, h)
	mid := marsHorizon(w/2, w, h)
	ridge := marsHorizon(w*4/5, w, h)
	if left == mid && mid == ridge {
		t.Fatal("dune line is flat")
	}
	if ridge >= mid {
		t.Errorf("right ridge y %d should sit above the middle y %d", ridge, mid)
	}
}
