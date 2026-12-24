package pic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"
)

// exif is a TIFF file that says only how the picture is turned.
func exif(turn uint16, o binary.AppendByteOrder) []byte {
	b := []byte("II*\x00")
	if o.String() == "BigEndian" {
		b = []byte("MM\x00*")
	}
	b = o.AppendUint32(b, 8)
	b = o.AppendUint16(b, 1)
	b = o.AppendUint16(b, 0x112)
	b = o.AppendUint16(b, 3)
	b = o.AppendUint32(b, 1)
	b = o.AppendUint16(b, turn)
	return o.AppendUint32(append(b, 0, 0), 0)
}

func jpegTurned(t testing.TB, img image.Image, data []byte) []byte {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	b := out.Bytes()
	data = append([]byte("Exif\x00\x00"), data...)
	app := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(data)+2))
	return bytes.Join([][]byte{b[:2], app, data, b[2:]}, nil)
}

// The corners of the picture, from the top left and by line, once turned: what
// Chromium 162 shows of exif-orientation-*.jpg of the web platform tests.
var corners = [9]string{1: "GYBR", 2: "YGRB", 3: "RBYG", 4: "BRGY", 5: "GBYR", 6: "BGRY", 7: "RYBG", 8: "YRGB"}

func TestTurned(t *testing.T) {
	colors := map[byte]color.NRGBA{'G': {0, 128, 0, 255}, 'Y': {255, 255, 0, 255}, 'B': {0, 0, 255, 255}, 'R': {255, 0, 0, 255}}
	src := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			src.SetNRGBA(x, y, colors["GYBR"[x/32+y/16*2]])
		}
	}
	corner := func(img image.Image) (s string) {
		b := img.Bounds()
		for i := range 4 {
			x, y := b.Min.X+b.Dx()*(1+2*(i%2))/4, b.Min.Y+b.Dy()*(1+2*(i/2))/4
			best, least := byte('?'), 1<<30
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			for name, want := range colors {
				d := func(a, b uint8) int { return (int(a) - int(b)) * (int(a) - int(b)) }
				if n := d(c.R, want.R) + d(c.G, want.G) + d(c.B, want.B); n < least {
					best, least = name, n
				}
			}
			s += string(best)
		}
		return s
	}
	for turn := uint16(1); turn <= 8; turn++ {
		size := image.Pt(64, 32)
		if turn >= 5 {
			size = image.Pt(32, 64)
		}
		check := func(kind string, b []byte) {
			img, _, err := Decode(b)
			if err != nil {
				t.Fatal(kind, turn, err)
			}
			if got := corner(img); got != corners[turn] || img.Bounds().Size() != size {
				t.Errorf("%s %d: %s %v, want %s %v", kind, turn, got, img.Bounds().Size(), corners[turn], size)
			}
		}
		check("jpeg", jpegTurned(t, src, exif(turn, binary.LittleEndian)))
		check("jpeg, big end first", jpegTurned(t, src, exif(turn, binary.BigEndian)))
		var out bytes.Buffer
		if err := png.Encode(&out, src); err != nil {
			t.Fatal(err)
		}
		b := out.Bytes()
		head := len(pngStart) + 25
		chunk := pngChunk(nil, "eXIf", exif(turn, binary.BigEndian))
		check("png", bytes.Join([][]byte{b[:head], chunk, b[head:]}, nil))
		if turn == 6 { // after the pixels it doesn't count
			late := bytes.Join([][]byte{b[:len(b)-12], chunk, b[len(b)-12:]}, nil)
			if Turned(late) != 1 {
				t.Error("EXIF data after the pixels of a PNG counts")
			}
		}
	}
	for _, turn := range []uint16{0, 9, 65535} {
		if Turned(jpegTurned(t, src, exif(turn, binary.LittleEndian))) != 1 {
			t.Error("there is no orientation", turn)
		}
	}
}

// Every kind of picture turns like one of colors, sample by sample.
func TestTurnKinds(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		w, h := 1+r.IntN(9), 1+r.IntN(9)
		whole := image.Rect(0, 0, w, h)
		fill := func(b []byte) {
			for i := range b {
				b[i] = byte(r.Uint32())
			}
		}
		n, rgba, gray, pal := image.NewNRGBA(whole), image.NewRGBA(whole), image.NewGray(whole), image.NewPaletted(whole, color.Palette{color.Black, color.White, color.NRGBA{9, 8, 7, 255}})
		fill(n.Pix)
		fill(gray.Pix)
		for i := range pal.Pix {
			pal.Pix[i] = uint8(r.IntN(3))
		}
		for i := range rgba.Pix {
			rgba.Pix[i] = 255 - uint8(r.IntN(2)*(i%4/3^1)*200) // solid
		}
		all := []image.Image{n, rgba, gray, pal, image.NewNRGBA64(whole)}
		for ratio := image.YCbCrSubsampleRatio444; ratio <= image.YCbCrSubsampleRatio410; ratio++ {
			y := image.NewYCbCr(whole, ratio)
			fill(y.Y)
			fill(y.Cb)
			fill(y.Cr)
			all = append(all, y, y.SubImage(image.Rect(w/2, h/2, w, h)))
		}
		for _, img := range all {
			b := img.Bounds()
			for turn := 1; turn <= 8; turn++ {
				got := Turn(img, turn)
				w, h := b.Dx(), b.Dy()
				for y := range h {
					for x := range w {
						to := [9]image.Point{1: {x, y}, 2: {w - 1 - x, y}, 3: {w - 1 - x, h - 1 - y}, 4: {x, h - 1 - y}, 5: {y, x}, 6: {h - 1 - y, x}, 7: {h - 1 - y, w - 1 - x}, 8: {y, w - 1 - x}}[turn]
						a := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y))
						if turn == 1 {
							to = to.Add(b.Min)
						}
						if c := color.NRGBAModel.Convert(got.At(to.X, to.Y)); a != c {
							t.Fatalf("%T %v turn %d: %v at %d,%d, want %v", img, b, turn, c, x, y, a)
						}
					}
				}
			}
		}
	}
}

func FuzzTurned(f *testing.F) {
	f.Add(jpegTurned(f, image.NewGray(image.Rect(0, 0, 8, 8)), exif(6, binary.BigEndian)))
	f.Add([]byte(pngStart + "\x00\x00\x00\x04eXIfMM\x00*"))
	f.Add([]byte("\x00\x00\x00\x10ftypavif\x00\x00\x00\x00\x00\x00\x00\x29meta\x00\x00\x00\x00\x00\x00\x00\x1diprp\x00\x00\x00\x15ipco\x00\x00\x00\x09irot\x01\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v := Turned(b); v < 1 || v > 8 {
			t.Fatal(v)
		}
	})
}
