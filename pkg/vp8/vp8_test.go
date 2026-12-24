package vp8

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"os"
	"testing"

	"godeep/pkg/h26x"
)

// The clips in testdata were made by libvpx through ffmpeg, and the checksums
// are of what libvpx decodes them to. main, low and noise have alternate
// pictures that are never shown, p1 to p3 are the bitstream's versions with
// simpler filters, parts has 4 partitions, and in fast the picture moves far
// beyond its edges.
func clips() []h26x.Clip { return h26x.Clips(os.DirFS("testdata"), ".ivf") }

func packets(b []byte) (out [][]byte) {
	for b = b[32:]; len(b) >= 12; {
		n := binary.LittleEndian.Uint32(b)
		out = append(out, b[12:12+n])
		b = b[12+n:]
	}
	return out
}

func sum(m *image.YCbCr) (s h26x.Sum) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	for y := range h {
		s.Y = crc32.Update(s.Y, crc32.IEEETable, m.Y[y*m.YStride:][:w])
	}
	for y := range (h + 1) / 2 {
		for x := range (w + 1) / 2 {
			s.CbCr = crc32.Update(s.CbCr, crc32.IEEETable, []byte{m.Cb[y*m.CStride+x], m.Cr[y*m.CStride+x]})
		}
	}
	return s
}

func TestClips(t *testing.T) {
	for _, c := range clips() {
		t.Run(c.Name, func(t *testing.T) {
			var d Decoder
			n := 0
			for i, b := range packets(c.Data) {
				m, err := d.Decode(b)
				if err != nil {
					t.Fatalf("packet %d: %v", i, err)
				}
				if m == nil {
					continue
				}
				if n >= len(c.Sums) {
					t.Fatal("too many pictures")
				}
				if got := sum(m); got != c.Sums[n] {
					t.Fatalf("picture %d (packet %d, key %v): %08x, libvpx has %08x", n, i, d.key, got, c.Sums[n])
				}
				n++
			}
			if n != len(c.Sums) {
				t.Errorf("%d pictures, not %d", n, len(c.Sums))
			}
		})
	}
}

// Damaged streams give errors or wrong pictures, and nothing worse.
func FuzzDecode(f *testing.F) {
	for _, c := range clips() {
		p := packets(c.Data)
		f.Add(p[0], p[1], p[2])
	}
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		if len(a) > 9 && int(a[7]&0x3f)<<8|int(a[6]) > 1000 || len(a) > 9 && int(a[9]&0x3f)<<8|int(a[8]) > 1000 {
			return
		}
		var d Decoder
		for _, p := range [][]byte{a, b, c, c} {
			_, _ = d.Decode(p)
		}
	})
}

func TestDamaged(t *testing.T) {
	var d Decoder
	if _, err := d.Decode([]byte{1, 2, 3, 4}); err == nil {
		t.Error("a picture without the one before it was decoded")
	}
	for _, c := range clips() {
		d = Decoder{}
		seed := uint32(1)
		for i, b := range packets(c.Data) {
			b = append([]byte(nil), b...)
			if i%3 == 1 {
				for range 4 {
					seed = seed*1664525 + 1013904223
					b[3+int(seed>>8)%(len(b)-3)] = byte(seed)
				}
			}
			if i%7 == 2 {
				b = b[:len(b)/2]
			}
			_, _ = d.Decode(b)
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, c := range clips() {
		if c.Name != "main" && c.Name != "noise" {
			continue
		}
		p := packets(c.Data)
		b.Run(fmt.Sprint(c.Name, "/", len(p)), func(b *testing.B) {
			for range b.N {
				var d Decoder
				for _, p := range p {
					if _, err := d.Decode(p); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
