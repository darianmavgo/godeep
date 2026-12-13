// Command mklogo makes every logo asset from godeep_logo.png (the repo root):
//
//	assets/logo/godeep-1024.png      the logo, corners transparent
//	assets/logo/godeep.icns          macOS icon (GoDeep.app, the boot picker's volume icon)
//	assets/logo/godeep.ico           Windows icon, 16-256 px (the debug app's Desktop shortcut)
//	assets/logo/favicon.ico          16, 32, 48 px (website)
//	assets/logo/favicon-16.png, favicon-32.png, apple-touch-icon.png (180),
//	assets/logo/icon-192.png, icon-512.png (web app manifest sizes)
//	assets/logo/m1n1.logo            m1n1's custom logo payload: the logo m1n1
//	                                 draws at boot (tools/m1n1boot -logo), on
//	                                 the stable slot: the godeep that booted
//	assets/logo/m1n1-dev.logo        the same from assets/labcoat.png (the
//	                                 gopher in a lab coat), on the dev slots
//	                                 (latest, slot-a, slot-b): the build under
//	                                 test. -devonly makes just this one.
//	assets/logo/goboot.logo          the same from bootloaderlogo.webp (GoBoot's
//	                                 own boot loader logo, embedded in GoBoot
//	                                 and used by make install goboot).
//	                                 -gobootonly makes just this one.
//	kernel/wm/logo.png               128 px, embedded in the desktop's top bar
//	drivers/simplefb/logo.png        320 px, the boot screen's logo (splash.go)
//	tools/logrecv/favicon.ico        the debug dashboard's tab icon (embedded)
//	docs/favicon.ico, favicon-32.png, apple-touch-icon.png, logo.png
//	                                 the GitHub Pages site (docs/index.html)
//
// The source is a full-bleed rounded square on white. mklogo flood-fills the
// white corners from the image's corners and turns them transparent, keeping
// the anti-aliased edge (alpha from how far each edge pixel is from white).
// The macOS icon is inset to 824/1024 like Apple's app icon grid, so it sits
// at the same size as other icons in Finder and the boot picker.
//
// Run: go run ./tools/mklogo (make logo).
package mklogo

import (
	"bytes"
	"encoding/binary"
	"flag"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

func Main() {
	src := flag.String("src", "godeep_logo.png", "source logo (square, on white)")
	out := flag.String("o", "assets/logo", "output directory")
	wmOut := flag.String("wm", "kernel/wm/logo.png", "the top bar's embedded logo")
	splashOut := flag.String("splash", "drivers/simplefb/logo.png", "the boot screen's embedded logo")
	site := flag.String("site", "docs", "website directory (GitHub Pages)")
	logrecv := flag.String("logrecv", "tools/logrecv/favicon.ico", "the debug dashboard's favicon")
	devSrc := flag.String("dev", "assets/labcoat.png", "the dev slots' boot logo source (m1n1-dev.logo); empty: skip")
	devOnly := flag.Bool("devonly", false, "make only m1n1-dev.logo")
	gobootSrc := flag.String("goboot", "bootloaderlogo.webp", "GoBoot's boot loader logo source (goboot.logo); empty: skip")
	gobootOnly := flag.Bool("gobootonly", false, "make only goboot.logo")
	flag.Parse()

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	if *gobootOnly {
		if *gobootSrc == "" {
			log.Fatal("-gobootonly requires -goboot")
		}
		if err := logoPayload(*gobootSrc, filepath.Join(*out, "goboot.logo")); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *devSrc != "" {
		if err := logoPayload(*devSrc, filepath.Join(*out, "m1n1-dev.logo")); err != nil {
			log.Fatal(err)
		}
	}
	if *devOnly {
		return
	}
	if *gobootSrc != "" {
		if err := logoPayload(*gobootSrc, filepath.Join(*out, "goboot.logo")); err != nil {
			log.Fatal(err)
		}
	}

	f, err := os.Open(*src)
	if err != nil {
		log.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	logo := cutCorners(img)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	write := func(name string, data []byte) {
		if err := os.WriteFile(name, data, 0o644); err != nil {
			log.Fatal(err)
		}
		log.Printf("%s (%d bytes)", name, len(data))
	}
	p := func(name string) string { return filepath.Join(*out, name) }

	write(p("godeep-1024.png"), encode(scale(logo, 1024)))
	for _, s := range []struct {
		name string
		px   int
	}{{"favicon-16.png", 16}, {"favicon-32.png", 32}, {"apple-touch-icon.png", 180}, {"icon-192.png", 192}, {"icon-512.png", 512}} {
		write(p(s.name), encode(scale(small(logo, s.px), s.px)))
	}
	fav := ico(logo, 16, 32, 48)
	write(p("favicon.ico"), fav)
	write(p("godeep.ico"), ico(logo, 16, 24, 32, 48, 64, 128, 256))
	write(p("godeep.icns"), icns(inset(logo, 824.0/1024)))
	write(p("m1n1.logo"), m1n1Logo(logo))
	write(*wmOut, encode(scale(tight(logo), 128)))
	write(*splashOut, encode(scale(tight(logo), 320)))
	write(*logrecv, fav)
	if *site != "" {
		write(filepath.Join(*site, "favicon.ico"), fav)
		write(filepath.Join(*site, "favicon-32.png"), encode(scale(small(logo, 32), 32)))
		write(filepath.Join(*site, "apple-touch-icon.png"), encode(scale(logo, 180)))
		write(filepath.Join(*site, "logo.png"), encode(scale(logo, 256)))
	}
}

// logoPayload writes an m1n1_logo_256128 payload from a PNG or WebP source.
// Sources with opaque light corners get cutCorners; sources whose corners are
// already transparent keep their native alpha.
func logoPayload(src, out string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	nrgba := toNRGBA(img)
	if !hasTransparentCorner(nrgba) {
		nrgba = cutCorners(nrgba)
	}
	b := m1n1Logo(nrgba)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	log.Printf("%s (%d bytes, from %s)", out, len(b), src)
	return nil
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Bounds().Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func hasTransparentCorner(img *image.NRGBA) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return false
	}
	for _, c := range []image.Point{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if img.NRGBAAt(c.X, c.Y).A < 255 {
			return true
		}
	}
	return false
}

// cutCorners returns img with the white outside its rounded square made
// transparent.
func cutCorners(img image.Image) *image.NRGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)

	// The body colour: the centre of the left edge, inside the rounded square.
	body := out.NRGBAAt(0, h/2)
	lum := func(c color.NRGBA) float64 { return (float64(c.R) + float64(c.G) + float64(c.B)) / 3 }
	bodyL := lum(body)
	light := func(c color.NRGBA) bool { return lum(c) > bodyL+12 }

	// Flood fill the light pixels connected to the four corners.
	seen := make([]bool, w*h)
	var stack []image.Point
	for _, c := range []image.Point{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if light(out.NRGBAAt(c.X, c.Y)) {
			stack = append(stack, c)
			seen[c.Y*w+c.X] = true
		}
	}
	for len(stack) > 0 {
		q := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		c := out.NRGBAAt(q.X, q.Y)
		// Alpha: how much of the body colour this pixel is (white = 0).
		a := (255 - lum(c)) / (255 - bodyL)
		a = min(max(a, 0), 1)
		if a < 0.02 {
			out.SetNRGBA(q.X, q.Y, color.NRGBA{})
		} else {
			out.SetNRGBA(q.X, q.Y, color.NRGBA{body.R, body.G, body.B, uint8(a*255 + 0.5)})
		}
		for _, d := range []image.Point{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			n := q.Add(d)
			if n.X < 0 || n.Y < 0 || n.X >= w || n.Y >= h || seen[n.Y*w+n.X] {
				continue
			}
			seen[n.Y*w+n.X] = true
			if light(out.NRGBAAt(n.X, n.Y)) {
				stack = append(stack, n)
			} else if c := out.NRGBAAt(n.X, n.Y); lum(c) > bodyL+2 {
				// The anti-aliased rim just inside: partly transparent.
				a := (255 - lum(c)) / (255 - bodyL)
				out.SetNRGBA(n.X, n.Y, color.NRGBA{body.R, body.G, body.B, uint8(min(max(a, 0), 1)*255 + 0.5)})
			}
		}
	}
	return out
}

// small picks the art for a target size: under 64 px the full logo's
// padding leaves the face too small to read, so it uses tight.
func small(logo *image.NRGBA, px int) *image.NRGBA {
	if px < 64 {
		return tight(logo)
	}
	return logo
}

// tight crops the logo to its central 66% (the face) and rounds the
// corners again, for favicons and the top bar.
func tight(logo *image.NRGBA) *image.NRGBA {
	n := logo.Bounds().Dx()
	c := int(float64(n) * 0.17)
	s := n - 2*c
	out := image.NewNRGBA(image.Rect(0, 0, s, s))
	draw.Draw(out, out.Bounds(), logo, image.Pt(c, c), draw.Src)
	r := float64(s) * 0.2 // corner radius, like the original's
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			a := cornerCoverage(float64(x)+0.5, float64(y)+0.5, float64(s), r)
			if a < 1 {
				px := out.NRGBAAt(x, y)
				px.A = uint8(float64(px.A) * a)
				out.SetNRGBA(x, y, px)
			}
		}
	}
	return out
}

// cornerCoverage is how much of the pixel centred at (x, y) lies inside a
// sizeÃ—size square with corners of radius r (1 px anti-aliasing).
func cornerCoverage(x, y, size, r float64) float64 {
	cx := min(max(x, r), size-r)
	cy := min(max(y, r), size-r)
	dx, dy := x-cx, y-cy
	d := dx*dx + dy*dy
	if d <= (r-0.5)*(r-0.5) {
		return 1
	}
	dist := math.Sqrt(d) - r // > 0 outside the arc
	return min(max(0.5-dist, 0), 1)
}

func scale(src image.Image, px int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, px, px))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}

// inset shrinks src to frac of its size, centred on a transparent canvas.
func inset(src *image.NRGBA, frac float64) *image.NRGBA {
	n := src.Bounds().Dx()
	dst := image.NewNRGBA(image.Rect(0, 0, n, n))
	s := int(float64(n)*frac + 0.5)
	o := (n - s) / 2
	draw.CatmullRom.Scale(dst, image.Rect(o, o, o+s, o+s), src, src.Bounds(), draw.Src, nil)
	return dst
}

// m1n1Logo writes m1n1's custom logo payload (omacom/m1n1 src/payload.c):
// the magic, then the logo at 256x256 (Retina screens) and 128x128, 4 bytes
// a pixel: R, G, B and one m1n1 ignores. m1n1 copies the pixels as they
// are, so the transparent corners are composited onto black, the colour of
// the screen it draws on.
func m1n1Logo(logo *image.NRGBA) []byte {
	var b bytes.Buffer
	b.WriteString("m1n1_logo_256128")
	for _, px := range []int{256, 128} {
		img := scale(logo, px)
		for y := 0; y < px; y++ {
			for x := 0; x < px; x++ {
				c := img.NRGBAAt(x, y)
				over := func(v uint8) byte { return byte((uint32(v)*uint32(c.A) + 127) / 255) }
				b.Write([]byte{over(c.R), over(c.G), over(c.B), 0})
			}
		}
	}
	return b.Bytes()
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

// ico writes a Windows/web .ico holding PNG images (supported by every
// current browser).
func ico(src *image.NRGBA, sizes ...int) []byte {
	var hdr, data bytes.Buffer
	binary.Write(&hdr, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, s := range sizes {
		p := encode(scale(small(src, s), s))
		dim := uint8(s)
		if s >= 256 {
			dim = 0
		}
		binary.Write(&hdr, binary.LittleEndian, struct {
			W, H, Colors, Reserved uint8
			Planes, BPP            uint16
			Size, Offset           uint32
		}{dim, dim, 0, 0, 1, 32, uint32(len(p)), uint32(offset)})
		data.Write(p)
		offset += len(p)
	}
	return append(hdr.Bytes(), data.Bytes()...)
}

// icns writes a macOS icon family of PNG entries (macOS 10.7+ reads these).
func icns(src image.Image) []byte {
	entries := []struct {
		typ string
		px  int
	}{
		{"icp4", 16}, {"icp5", 32}, {"icp6", 64},
		{"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024},
		{"ic11", 32}, {"ic12", 64}, {"ic13", 256}, {"ic14", 512},
	}
	var body bytes.Buffer
	for _, e := range entries {
		p := encode(scale(src, e.px))
		body.WriteString(e.typ)
		binary.Write(&body, binary.BigEndian, uint32(8+len(p)))
		body.Write(p)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}
