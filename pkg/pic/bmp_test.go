package pic

import (
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

// bmpOf makes a BMP file with a header of size head, and rest behind it.
func bmpOf(head, w, h, bits, packed int, rest ...byte) []byte {
	b := make([]byte, 14+head)
	copy(b, "BM")
	put := func(at, v int) { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
	put(14, head)
	put(18, w)
	put(22, h)
	b[26], b[28] = 1, byte(bits)
	put(30, packed)
	return append(b, rest...)
}

func TestBMP(t *testing.T) {
	two := []byte{1, 2, 3, 0, 4, 5, 6, 0} // colors
	add := func(a []byte, b ...byte) []byte { return append(append([]byte{}, a...), b...) }
	fields := []byte{0xff, 0, 0, 0, 0, 0xff, 0, 0, 0, 0, 0xff, 0}
	alpha := bmpOf(56, 2, 1, 32, 3, 9, 8, 7, 100, 0, 0, 0, 0)
	copy(alpha[54:], add(fields, 0, 0, 0, 0xff))
	none := append([]byte{}, alpha...)
	none[73] = 0
	pal := make([]byte, 1024)
	copy(pal, two)
	for name, c := range map[string]struct {
		b    []byte
		want []color.NRGBA // nil if it can't be read
	}{
		"24 bits, from below": {bmpOf(40, 1, 2, 24, 0, 1, 2, 3, 0, 4, 5, 6, 0), []color.NRGBA{{6, 5, 4, 255}, {3, 2, 1, 255}}},
		"24 bits, from above": {bmpOf(40, 1, -2, 24, 0, 1, 2, 3, 0, 4, 5, 6, 0), []color.NRGBA{{3, 2, 1, 255}, {6, 5, 4, 255}}},
		"a row is missing":    {bmpOf(40, 1, 2, 24, 0, 1, 2, 3, 0, 4), []color.NRGBA{{}, {3, 2, 1, 255}}},
		"32 bits, no alpha":   {bmpOf(40, 1, 1, 32, 0, 1, 2, 3, 77), []color.NRGBA{{3, 2, 1, 255}}},
		"alpha":               {alpha, []color.NRGBA{{9, 8, 7, 100}, {}}},
		"alpha is always 0":   {none, []color.NRGBA{{9, 8, 7, 255}, {0, 0, 0, 255}}},
		"16 bits":             {bmpOf(40, 2, 1, 16, 0, 0xff, 0x7f, 0x1f, 0), []color.NRGBA{{255, 255, 255, 255}, {0, 0, 255, 255}}},
		"1 bit":               {bmpOf(40, 2, 1, 1, 0, add(two, 0x40, 0, 0, 0)...), []color.NRGBA{{3, 2, 1, 255}, {6, 5, 4, 255}}},
		"runs of 8 bits":      {bmpOf(40, 3, 1, 8, 1, add(pal, 2, 1, 0, 1)...), []color.NRGBA{{6, 5, 4, 255}, {6, 5, 4, 255}, {0, 0, 0, 255}}},
		"a run too long":      {bmpOf(40, 1, 2, 8, 1, add(pal, 9, 1, 0, 0, 1, 0)...), []color.NRGBA{{3, 2, 1, 255}, {6, 5, 4, 255}}},
		"no size":             {bmpOf(40, 0, 1, 24, 0, 1, 2, 3, 0), nil},
		"too large":           {bmpOf(40, 65535, 65535, 1, 0, two...), nil},
		"height without sign": {bmpOf(40, 1, -1<<31, 24, 0, 1, 2, 3, 0), nil},
		"masks overlap":       {bmpOf(40, 1, 1, 32, 3, add(fields[:8], 0xff, 0, 0, 0, 1, 2, 3, 4)...), nil},
		"cut off":             {bmpOf(40, 1, 1, 24, 0)[:40], nil},
	} {
		img, _, err := DecodeStored(c.b)
		if (err != nil) != (c.want == nil) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for i, want := range c.want {
			b := img.Bounds()
			if got := img.(*image.NRGBA).NRGBAAt(i%b.Dx(), i/b.Dx()); got != want {
				t.Errorf("%s: %d is %v and not %v", name, i, got, want)
			}
		}
	}
}

func FuzzBMP(f *testing.F) {
	f.Add(bmpOf(40, 3, 2, 8, 1, 1, 2, 3, 4, 2, 1, 0, 1))
	f.Add(bmpOf(56, 2, 1, 32, 3, 9, 8, 7, 100, 0, 0, 0, 0))
	f.Add(bmpOf(64, 3, 2, 24, 4, 2, 1, 2, 3, 0, 3, 1, 2, 3, 4, 5, 6, 7, 8, 9))
	f.Fuzz(func(t *testing.T, b []byte) {
		if h, err := readBMP(b); err == nil && h.w*h.h < 1<<20 {
			_, _ = decodeBMP(b)
		}
	})
}
