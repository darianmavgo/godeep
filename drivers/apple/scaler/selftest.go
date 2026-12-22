package scaler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"
)

func newPicture(f Format, w, h int, c Color) *Picture {
	p := &Picture{Format: f, Width: w, Height: h, Color: c}
	for i := 0; i < formats[f].planes; i++ {
		p.Stride[i] = w * formats[f].bpp[0]
		p.Planes[i] = make([]byte, p.Stride[i]*h>>i)
	}
	return p
}

// testPicture is a picture with slopes, an edge and fine detail, the same on
// every run.
func testPicture(f Format, w, h int, c Color) *Picture {
	p := newPicture(f, w, h, c)
	put := func(plane, x, y, v int) { // v of 1023
		row := p.Planes[plane][y*p.Stride[plane]:]
		if f == P010 {
			row[2*x], row[2*x+1] = byte(v<<6), byte(v>>2)
		} else {
			row[x] = byte(v >> 2)
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 100 + x*500/w + y*200/h
			if dx, dy := x-w/2, y-h/2; dx*dx+dy*dy < h*h/16 {
				v = 900 - v/2
			}
			if x/32%4 == 1 && y/32%4 == 2 {
				v += (x*7 ^ y*13) & 63
			}
			if f == BGRA {
				put(0, 4*x, y, v)
				put(0, 4*x+1, y, 200+(x+y)*600/(w+h))
				put(0, 4*x+2, y, 900-y*700/h)
				put(0, 4*x+3, y, 1023)
				continue
			}
			put(0, x, y, v)
			if x%2 == 0 && y%2 == 0 {
				put(1, x, y/2, 400+x*200/w)
				put(1, x+1, y/2, 600-y*200/h)
			}
		}
	}
	return p
}

func sum(p *Picture) string {
	h := sha256.New()
	for _, b := range p.Planes {
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// references are SHA-256 sums of what this Mac's engine makes of
// testPicture under Linux (linux_test.go makes and checks them).
var references = []struct {
	from, to Format
	w, h     int
	color    Color
	sum      string
}{
	{NV12, BGRA, 1920, 1080, Color{Matrix: 1}, "b9e966748b16994ee69eb6adaead61d6054b5b69204b1e8e8572c65d7a4141dc"},
	{BGRA, NV12, 1920, 1080, Color{Matrix: 1}, "444dd986605fa5d381792b53101a5b0db9f057a4a1ed70d2e5d1a7604f09b770"},
	{P010, BGRA, 1280, 720, Color{Matrix: 9}, "af0f06c03f4788623f616724119ef7d7d98e582d09cdd83c6616caf7a07f7189"},
	{NV12, BGRA, 640, 480, Color{Matrix: 6, Full: true}, "6b654f0172e7b5f420136f58d9a3182e71a0a4463674d97698ab0594ad5c61e9"},
	{P010, NV12, 1280, 720, Color{Matrix: 1}, "38b7c9d4ab8ec0d4f1f5292a4840ae7c6b8ecbfc12edae39d11837bc085d3c55"},
}

const (
	maxMean   = 2.5 // of 255: how far a picture may be from the formula, on average
	speedRuns = 60
)

// check compares the converted picture with the formula: luma, or the green
// channel, whose chroma is the nearest sample. It returns the mean
// difference, of 255.
func check(src, dst *Picture) (float64, error) {
	sample := func(p *Picture, plane, x, y int) float64 { // of 1
		row := p.Planes[plane][y*p.Stride[plane]:]
		if p.Format == P010 {
			return float64(int(row[2*x])|int(row[2*x+1])<<8) / 65535
		}
		return float64(row[x]) / 255
	}
	yuv := src
	if src.Format == BGRA {
		yuv = dst
	}
	m, err := newCSC(yuv.Color, src.Format != BGRA)
	if err != nil {
		return 0, err
	}
	var total float64
	for y := 0; y < src.Height; y++ {
		for x := 0; x < src.Width; x++ {
			var want, got float64
			switch {
			case src.Format != BGRA && dst.Format != BGRA:
				want, got = sample(src, 0, x, y), sample(dst, 0, x, y)
			case src.Format != BGRA:
				in := [3]float64{sample(src, 0, x, y), sample(src, 1, x&^1, y/2), sample(src, 1, x|1, y/2)}
				for i := range in {
					want += (in[i] + float64(m.pre[i])/(1<<24)) * float64(m.coef[1][i]) / 4096
				}
				got = sample(dst, 0, 4*x+1, y)
			default:
				for i := 0; i < 3; i++ {
					want += sample(src, 0, 4*x+2-i, y) * float64(m.coef[0][i]) / 4096
				}
				want += float64(m.post[0]) / (1 << 24)
				got = sample(dst, 0, x, y)
			}
			total += math.Abs(min(max(want, 0), 1) - got)
		}
	}
	return total * 255 / float64(src.Width*src.Height), nil
}

// SelfTest (dev.SelfTester, selftest TestScaler) converts pictures and
// compares them with what the same engine makes under Linux and with the
// formula, then times 1080p.
func (s *Scaler) SelfTest(ctx context.Context) (string, error) {
	note, differ := "", 0
	names := [...]string{BGRA: "BGRA", NV12: "NV12", P010: "P010"}
	for _, t := range references {
		src, dst := testPicture(t.from, t.w, t.h, t.color), newPicture(t.to, t.w, t.h, t.color)
		what := fmt.Sprintf("%s to %s, %dx%d", names[t.from], names[t.to], t.w, t.h)
		if err := s.Convert(ctx, dst, src); err != nil {
			return note, fmt.Errorf("%s: %w", what, err)
		}
		off, err := check(src, dst)
		if err != nil {
			return note, err
		}
		same := "the same picture as under Linux"
		if sum(dst) != t.sum {
			same = "NOT the picture Linux gets"
			differ++
		}
		note += fmt.Sprintf("%s: %.2f of 255 from the formula on average, %s\n", what, off, same)
		if off > maxMean {
			return note, errors.New("the converted picture is wrong")
		}
	}
	speed, err := s.speed(ctx)
	if err != nil {
		return note, err
	}
	note += speed + "\n" + s.Devices()[0]
	switch {
	case differ > 0:
		return note, fmt.Errorf("%d pictures differ from Linux's", differ)
	case s.interrupts.Load() == 0: // polling alone would hide a lost interrupt
		return note, fmt.Errorf("no interrupt ever arrived (line requested: %v)", s.line != nil)
	}
	return note, nil
}

// speed times conversions of one 1080p picture, without the copying.
func (s *Scaler) speed(ctx context.Context) (_ string, err error) {
	k, err := s.newWork(NV12, BGRA, 1920, 1080, Color{Matrix: 1})
	if err != nil {
		return "", err
	}
	defer func() { k.free(err) }()
	t0 := time.Now()
	for i := 0; i < speedRuns; i++ {
		if err = s.submit(ctx, k); err != nil {
			return "", err
		}
	}
	d := time.Since(t0)
	return fmt.Sprintf("1920x1080 NV12 to BGRA: %d in %v (%.0f a second)", speedRuns, d.Round(time.Millisecond), speedRuns/d.Seconds()), nil
}
