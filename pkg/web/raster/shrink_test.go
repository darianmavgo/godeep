package skia

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestHalves(t *testing.T) {
	for _, c := range []struct{ w, h, tw, th, want int }{
		{100, 100, 100, 100, 0}, {100, 100, 51, 51, 0}, {100, 100, 50, 50, 1}, {101, 101, 51, 51, 1},
		{101, 101, 50, 50, 1}, {400, 400, 100, 100, 2}, {400, 400, 100, 300, 0}, {100, 100, 300, 300, 0},
	} {
		if n := halves(c.w, c.h, float64(c.tw)/float64(c.w), float64(c.th)/float64(c.h)); n != c.want {
			t.Errorf("%d by %d shown %d by %d is halved %d times, want %d", c.w, c.h, c.tw, c.th, n, c.want)
		}
	}
}

func grays(w, h int, v ...uint8) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, g := range v {
		m.SetRGBA(i%w, i/w, color.RGBA{g, g, g, 255})
	}
	return m
}

// Halving takes the mean of four pixels, or of nine where the size is odd.
func TestStretchHalves(t *testing.T) {
	dst := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	DrawImageStyled(dst, dst.Rect, grays(4, 2, 10, 20, 100, 200, 30, 40, 0, 0), Radii{}, false)
	if a, b := dst.Pix[0], dst.Pix[4]; a != 25 || b != 75 {
		t.Errorf("even: %d %d, want 25 75", a, b)
	}
	pic := halved(grays(3, 3, 16, 16, 16, 16, 160, 16, 16, 16, 16), true, true, 1, 1)
	if v := pic.Pix[0]; v != 52 { // 16*12/16 + 160*4/16
		t.Errorf("odd: %d, want 52", v)
	}
}

// Every size draws every pixel, and only inside the clip.
func TestStretchCovers(t *testing.T) {
	src := image.NewRGBA(image.Rect(3, 5, 3+37, 5+23))
	for i := range src.Pix {
		src.Pix[i] = 255
	}
	for w := 1; w < 90; w += 4 {
		for h := 1; h < 60; h += 3 {
			dst := image.NewNRGBA(image.Rect(0, 0, 50, 40))
			r := image.Rect(-5, 4, -5+w, 4+h)
			DrawImageStyled(dst, r, src, Radii{}, w%8 == 1)
			for y := range 40 {
				for x := range 50 {
					want := color.NRGBA{}
					if image.Pt(x, y).In(r) {
						want = color.NRGBA{255, 255, 255, 255}
					}
					if got := dst.NRGBAAt(x, y); got != want {
						t.Fatalf("%v: pixel %d,%d is %v, want %v", r, x, y, got, want)
					}
				}
			}
		}
	}
}

// profile is an ICC profile of a screen with the given colorants and gamma.
func profile(m [9]float64, gamma float64) []byte {
	b := make([]byte, 128)
	copy(b[16:], "RGB XYZ ")
	copy(b[36:], "acsp")
	b = binary.BigEndian.AppendUint32(b, 6)
	at := len(b) + 6*12
	var data []byte
	add := func(name string, d []byte) {
		b = append(b, name...)
		b = binary.BigEndian.AppendUint32(b, uint32(at+len(data)))
		b = binary.BigEndian.AppendUint32(b, uint32(len(d)))
		data = append(data, d...)
	}
	for i, c := range []string{"r", "g", "b"} {
		xyz := []byte("XYZ \x00\x00\x00\x00")
		for j := range 3 {
			xyz = binary.BigEndian.AppendUint32(xyz, uint32(int32(math.Round(m[3*j+i]*65536))))
		}
		add(c+"XYZ", xyz)
		curve := []byte("curv\x00\x00\x00\x00\x00\x00\x00\x01")
		add(c+"TRC", binary.BigEndian.AppendUint16(curve, uint16(math.Round(gamma*256))))
	}
	return append(b, data...)
}

func TestICC(t *testing.T) {
	// Adobe RGB (1998), adapted to D50.
	adobe := parseICC(profile([9]float64{0.60974, 0.20528, 0.14919, 0.31111, 0.62567, 0.06322, 0.01947, 0.06087, 0.74457}, 2.19921875))
	if adobe == nil || adobe.plain() {
		t.Fatal("Adobe RGB is read as nothing to do")
	}
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 1 }
	for _, c := range [][6]uint8{
		{255, 255, 255, 255, 255, 255}, {0, 0, 0, 0, 0, 0}, {128, 128, 128, 128, 128, 128},
		{0, 255, 0, 0, 255, 0}, {255, 0, 0, 255, 0, 0},
	} {
		r, g, b := adobe.of(c[0], c[1], c[2], encoded())
		if !near(r, c[3]) || !near(g, c[4]) || !near(b, c[5]) {
			t.Errorf("%v is %d %d %d in sRGB, want %v", c[:3], r, g, b, c[3:])
		}
	}
	if r, _, _ := adobe.of(150, 100, 100, encoded()); r < 158 {
		t.Errorf("a dull red of Adobe RGB is %d, which is no redder in sRGB", r)
	}
	srgb := parseICC(profile([9]float64{0.43607, 0.38515, 0.14307, 0.22249, 0.71687, 0.06061, 0.01392, 0.09708, 0.71410}, 2.2))
	if srgb == nil {
		t.Fatal("sRGB is not read")
	}
	if r, g, b := srgb.of(200, 100, 160, encoded()); !near(r, 200) || !near(g, 100) || !near(b, 160) {
		t.Errorf("sRGB changes 200 100 160 to %d %d %d", r, g, b)
	}
	// The curve of sRGB itself, not just a gamma like it.
	for i := range srgb.curve {
		para := []byte("para\x00\x00\x00\x00\x00\x03\x00\x00")
		for _, v := range []float64{2.4, 1 / 1.055, 0.055 / 1.055, 1 / 12.92, 0.04045} {
			para = binary.BigEndian.AppendUint32(para, uint32(int32(math.Round(v*65536))))
		}
		if !iccCurve(para, &srgb.curve[i]) {
			t.Fatal("the curve of sRGB is not read")
		}
	}
	if !srgb.plain() {
		t.Error("a picture in sRGB would be changed")
	}
}

// A cut or broken profile is no profile, and never stops the program.
func TestICCBroken(t *testing.T) {
	whole := profile([9]float64{0.6, 0.2, 0.15, 0.3, 0.6, 0.06, 0.02, 0.06, 0.74}, 2.2)
	for n := range whole {
		parseICC(whole[:n])
		b := append([]byte(nil), whole...)
		for _, v := range []byte{0, 0x7f, 0xff} {
			b[n] = v
			parseICC(b)
		}
	}
	for _, head := range []string{"\xff\xd8\xff\xe2\x00\x10ICC_PROFILE\x00\x01\x01", "\xff\xd8\xff\xe2\xff\xff", "\x89PNG\r\n\x1a\n\x00\x00\x00\x05iCCPa\x00\x00xx....", "RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00aaaaaaaaaaICCP\xff\xff\xff\x7f"} {
		for n := range head {
			iccOf([]byte(head[:n]))
		}
		iccOf([]byte(head))
	}
}
