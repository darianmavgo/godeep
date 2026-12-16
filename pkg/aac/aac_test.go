package aac

import (
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"testing"
)

// Every code book must be complete and prefix-free, or streams would lose
// their place.
func TestBooks(t *testing.T) {
	for b, c := range codes {
		if n := []int{81, 81, 81, 81, 81, 81, 64, 64, 169, 169, 289, 121}[b]; len(c.bits) != n || len(c.code) != n {
			t.Fatalf("book %d has %d codes", b+1, len(c.bits))
		}
		leaves := 0
		for _, n := range trees[b] {
			for _, x := range n {
				if x == 0 {
					t.Errorf("book %d: an unused branch", b+1)
				}
				if x < 0 {
					leaves++
				}
			}
		}
		if leaves != len(c.bits) {
			t.Errorf("book %d: %d leaves", b+1, leaves)
		}
	}
	for i, r := range rates {
		if r.long[len(r.long)-1] != 1024 || r.short[len(r.short)-1] != 128 || r.tns >= len(r.long) || r.tnsS >= len(r.short)+3 {
			t.Errorf("rate %d: %+v", i, r)
		}
	}
}

// The fast transform is the definition's (4.6.11.3).
func TestTransform(t *testing.T) {
	for _, m := range []int{128, 1024} {
		in, out := make([]float64, m), make([]float64, 2*m)
		for i := range in {
			in[i] = rand.Float64() - 0.5
		}
		newTransform(m).inverse(in, out)
		for n := 0; n < 2*m; n += 1 + m/64 {
			want := 0.0
			for k, v := range in {
				want += v * math.Cos(math.Pi/float64(m)*(float64(n)+0.5+float64(m)/2)*(float64(k)+0.5))
			}
			want /= float64(m)
			if math.Abs(out[n]-want) > 1e-12 {
				t.Fatalf("%d: sample %d is %g instead of %g", m, n, out[n], want)
			}
		}
	}
	for _, w := range [][2][]float64{windowLong, windowShort} {
		for _, v := range w {
			for i := range v { // what overlap-add needs
				if s := v[i]*v[i] + v[len(v)-1-i]*v[len(v)-1-i]; math.Abs(s-1) > 1e-12 {
					t.Fatalf("a window sums to %g at %d", s, i)
				}
			}
		}
	}
}

// testdata/clip.aac (ffmpeg's encoder: short blocks, noise shaping,
// intensity stereo) decodes to what ffmpeg's decoder gives, clip.s16. On
// 13 longer streams of 8 to 96 kHz and on recordings from phones the two
// agreed to 2e-6 but for the bands coded as noise, which are as loud.
func TestClip(t *testing.T) {
	b, err := os.ReadFile("testdata/clip.aac")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/clip.s16")
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDecoder([]byte{0x11, 0x90})
	if err != nil || d.Rate != 48000 || d.Channels != 2 {
		t.Fatal(d, err)
	}
	for len(b) > 0 {
		n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5 // of the ADTS frame
		out, err := d.Decode(b[7:n])
		if err != nil || len(out) != 2 {
			t.Fatal(len(out), err)
		}
		b = b[n:]
		for i := range out[0] {
			for _, c := range out {
				w := float64(int16(binary.LittleEndian.Uint16(want)))
				if want = want[2:]; math.Abs(float64(c[i])*32768-w) > 2 && math.Abs(w) < 32767 {
					t.Fatalf("%g instead of %g, %d samples left", c[i]*32768, w, len(want)/4)
				}
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("%d samples missing", len(want)/4)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x21, 0x10, 0x05, 0x20, 0xa4, 0x1b, 0xff, 0xc0})
	if b, err := os.ReadFile("testdata/clip.aac"); err == nil {
		for i := 0; i < 4; i++ {
			n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5])>>5
			f.Add(b[7:n])
			b = b[n:]
		}
	}
	f.Add([]byte{0x01, 0x40, 0x22, 0x80, 0xa3, 0x7f, 0xf8, 0x85, 0x2d})
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := NewDecoder([]byte{0x11, 0x90})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			out, _ := d.Decode(b)
			l, r := Stereo(out)
			if len(l) != len(r) {
				t.Error(len(l), len(r))
			}
		}
		NewDecoder(b)
	})
}
