package vp8

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"testing"
	"time"
)

// clipPictures are the pictures of a clip.
func clipPictures(t testing.TB, name string) (out []*image.YCbCr) {
	t.Helper()
	for _, c := range clips() {
		if c.Name != name {
			continue
		}
		var d Decoder
		for _, b := range packets(c.Data) {
			m, err := d.Decode(b)
			if err != nil {
				t.Fatal(err)
			}
			if m != nil {
				n := *m
				n.Y, n.Cb, n.Cr = bytes.Clone(m.Y), bytes.Clone(m.Cb), bytes.Clone(m.Cr)
				out = append(out, &n)
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no clip ", name)
	}
	return out
}

// drawn is a picture as pages draw them: flat areas, sharp edges, and a box
// that moves over it.
func drawn(w, h, at int) *image.YCbCr {
	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			v := uint8(235)
			switch {
			case x >= at && x < at+40 && y >= at/2 && y < at/2+40:
				v = 60
			case y/8%2 == 0 && x*7%13 < 5 && x < w/2:
				v = 16
			}
			m.Y[m.YOffset(x, y)] = v
			c := m.COffset(x, y)
			m.Cb[c], m.Cr[c] = 128, 128
			if v == 60 {
				m.Cb[c], m.Cr[c] = 90, 200
			}
		}
	}
	return m
}

func loudness(a, b *image.YCbCr) float64 { // PSNR of the luma
	sum := 0.
	w, h := a.Rect.Dx(), a.Rect.Dy()
	for y := range h {
		for x := range w {
			d := float64(a.Y[y*a.YStride+x]) - float64(b.Y[y*b.YStride+x])
			sum += d * d
		}
	}
	return 10 * math.Log10(255*255*float64(w*h)/max(sum, 1e-3))
}

// What the encoder writes, the decoder turns into exactly the pictures that the
// encoder goes on from, like the ones it got, and at about the size asked for.
func TestEncode(t *testing.T) {
	var moving []*image.YCbCr
	for i := range 60 {
		moving = append(moving, drawn(321, 181, i))
	}
	for _, c := range []struct {
		name string
		all  []*image.YCbCr
		rate int
		like float64 // at least
	}{
		{"main", clipPictures(t, "main"), 400e3, 28},
		{"noise", clipPictures(t, "noise"), 2e6, 20},
		{"fast", clipPictures(t, "fast"), 1e6, 24},
		{"odd", clipPictures(t, "odd"), 300e3, 26},
		{"tiny", clipPictures(t, "tiny"), 100e3, 26},
		{"drawn", moving, 1e6, 30},
		{"drawn, few bits", moving, 60e3, 18},
	} {
		e, d := Encoder{Bitrate: c.rate}, Decoder{}
		size, keys, worst, sum := 0, 0, 1000., 0.
		start := time.Now()
		for i, m := range c.all {
			b, key, err := e.Encode(m, i == 20, time.Second/30)
			if err != nil {
				t.Fatal(c.name, err)
			}
			size += len(b)
			if key {
				keys++
			}
			got, err := d.Decode(b)
			if err != nil {
				t.Fatalf("%s, picture %d: %v", c.name, i, err)
			}
			if got.Rect != m.Rect.Sub(m.Rect.Min) || !bytes.Equal(got.Y, e.d.img.Y) || !bytes.Equal(got.Cb, e.d.img.Cb) || !bytes.Equal(got.Cr, e.d.img.Cr) {
				t.Fatalf("%s, picture %d (key %v, q %d): not what the encoder has", c.name, i, key, e.qi)
			}
			l := loudness(m, got)
			worst, sum = min(worst, l), sum+l
		}
		long := time.Since(start)
		rate := float64(8*size) * 30 / float64(len(c.all))
		t.Logf("%s: %v, %d pictures, %d keys, %.0f of %d kbit/s, %.1f dB (least %.1f), q %d, %.1f ms each", c.name, c.all[0].Rect.Max, len(c.all), keys, rate/1000, c.rate/1000, sum/float64(len(c.all)), worst, e.qi, float64(long.Microseconds())/1000/float64(len(c.all)))
		if sum/float64(len(c.all)) < c.like {
			t.Errorf("%s: too different", c.name)
		}
		if len(c.all) >= 30 && rate > 2*float64(c.rate) {
			t.Errorf("%s: too large", c.name)
		}
	}
}

// A picture that stays as it is costs next to nothing, and a new size begins
// with a key picture.
func TestEncodeStill(t *testing.T) {
	e := Encoder{Bitrate: 1e6}
	m := drawn(320, 240, 30)
	for i := range 40 {
		b, key, err := e.Encode(m, false, time.Second/30)
		if err != nil || key != (i == 0) || i > 30 && len(b) > 200 {
			t.Fatal(i, key, len(b), err)
		}
	}
	if _, key, err := e.Encode(drawn(100, 50, 0), false, 0); err != nil || !key {
		t.Error("the size changed without a key picture", err)
	}
	for _, m := range []*image.YCbCr{image.NewYCbCr(image.Rect(0, 0, 0, 4), image.YCbCrSubsampleRatio420), image.NewYCbCr(image.Rect(0, 0, 4, 4), image.YCbCrSubsampleRatio444)} {
		if _, _, err := e.Encode(m, false, 0); err == nil {
			t.Error("no error for", m.Rect, m.SubsampleRatio)
		}
	}
}

func FuzzEncode(f *testing.F) {
	f.Add([]byte("some samples"), uint8(17), uint8(9), uint32(1e5))
	f.Fuzz(func(t *testing.T, b []byte, w, h uint8, rate uint32) {
		if len(b) == 0 || w == 0 || h == 0 {
			return
		}
		e, d := Encoder{Bitrate: int(rate)}, Decoder{}
		m := image.NewYCbCr(image.Rect(0, 0, int(w), int(h)), image.YCbCrSubsampleRatio420)
		for i := range 4 {
			for j, p := range [][]uint8{m.Y, m.Cb, m.Cr} {
				for k := range p {
					p[k] = b[(k*(i+1)+j+k/int(w)*i)%len(b)]
				}
			}
			out, _, err := e.Encode(m, false, time.Second/30)
			if err != nil {
				t.Fatal(err)
			}
			got, err := d.Decode(out)
			if err != nil {
				t.Fatal(i, err)
			}
			if !bytes.Equal(got.Y, e.d.img.Y) || !bytes.Equal(got.Cb, e.d.img.Cb) {
				t.Fatal(i, "not what the encoder has")
			}
		}
	})
}

func BenchmarkEncode(b *testing.B) {
	for _, size := range []image.Point{{640, 360}, {1280, 720}} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var all []*image.YCbCr
			for i := range 10 {
				all = append(all, drawn(size.X, size.Y, 5*i))
			}
			e := Encoder{Bitrate: 25e5}
			for i := range b.N {
				if _, _, err := e.Encode(all[i%10], false, time.Second/30); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Pictures aside can be left out: the others decode to the same without them.
func TestEncodeAside(t *testing.T) {
	e, all, some := Encoder{Bitrate: 3e5}, Decoder{}, Decoder{}
	for i := range 24 {
		e.Aside = i%4 != 0
		b, key, err := e.Encode(drawn(161, 90, i), i == 13, time.Second/30)
		if err != nil || key != (i == 0 || i == 13) {
			t.Fatal(i, key, err)
		}
		got, err := all.Decode(b)
		if err != nil || !bytes.Equal(got.Y, e.d.img.Y) || !bytes.Equal(got.Cr, e.d.img.Cr) {
			t.Fatal(i, "not what the encoder has", err)
		}
		if l := loudness(drawn(161, 90, i), got); l < 25 {
			t.Errorf("picture %d: %.1f dB", i, l)
		}
		if e.Aside && !key {
			continue
		}
		less, err := some.Decode(b)
		if err != nil || !bytes.Equal(got.Y, less.Y) || !bytes.Equal(got.Cb, less.Cb) {
			t.Fatal(i, "differs without those aside", err)
		}
	}
}
