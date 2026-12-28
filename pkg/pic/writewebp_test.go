package pic

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"golang.org/x/image/webp"
)

// What is written is read back the same by x/image's reader.
func TestEncodeWebP(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	kinds := map[string]func(x, y int) uint32{
		"plain":  func(x, y int) uint32 { return 0xff102030 },
		"noise":  func(x, y int) uint32 { return r.Uint32() },
		"slope":  func(x, y int) uint32 { return 0xff000000 | uint32(x&255)<<16 | uint32(y&255)<<8 | uint32((x+y)&255) },
		"boxes":  func(x, y int) uint32 { return 0xff000000 | uint32(x/7*y/5*77773)&0xffffff },
		"rarely": func(x, y int) uint32 { return 0xff000000 | uint32(1)<<min(23, int(r.ExpFloat64()*3)) },
	}
	for name, at := range kinds {
		for _, size := range [][2]int{{1, 1}, {1, 9}, {9, 1}, {2, 2}, {300, 200}, {513, 520}, {5000, 3}} {
			m := image.NewNRGBA(image.Rect(3, 4, 3+size[0], 4+size[1]))
			for i := 0; i < len(m.Pix); i += 4 {
				c := at(i/4%size[0], i/4/size[0])
				m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = byte(c>>16), byte(c>>8), byte(c), byte(c>>24)
			}
			for _, fast := range []bool{false, true} {
				var b bytes.Buffer
				if err := EncodeWebP(&b, m, fast); err != nil {
					t.Fatal(err)
				}
				n := b.Len()
				got, err := webp.Decode(&b)
				if err != nil {
					t.Fatalf("%s %v, fast %v: %v", name, size, fast, err)
				}
				if g, ok := got.(*image.NRGBA); !ok || !bytes.Equal(g.Pix, m.Pix) {
					t.Errorf("%s %v, fast %v: another picture, %T", name, size, fast, got)
				}
				if size[0] == 300 {
					t.Logf("%s, fast %v: %d bytes", name, fast, n)
				}
			}
		}
	}
	if EncodeWebP(&bytes.Buffer{}, image.NewNRGBA(image.Rect(0, 0, 16384, 1)), true) == nil {
		t.Error("a picture that is too wide has no error")
	}
}
