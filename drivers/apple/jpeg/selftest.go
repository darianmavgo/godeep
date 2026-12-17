package jpeg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"time"
)

// testPicture is a picture with slopes, edges and fine detail, the same on
// every run.
func testPicture(w, h int, is422 bool) *Picture {
	p := &Picture{Width: w, Height: h, Is422: is422, YStride: w, CStride: w}
	rows := (h + 1) / 2
	if is422 {
		rows = h
	}
	p.Y, p.CbCr = make([]byte, w*h), make([]byte, w*rows)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := x*160/w + y*60/h + 16
			if dx, dy := x-w/2, y-h/2; dx*dx+dy*dy < h*h/16 {
				v = 235 - v/2
			}
			if x/32%4 == 1 && y/32%4 == 2 {
				v += (x*7 ^ y*13) & 31
			}
			p.Y[y*w+x] = byte(v)
		}
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < w/2; x++ {
			p.CbCr[y*w+2*x] = byte(64 + x*256/w)
			p.CbCr[y*w+2*x+1] = byte(192 - y*128/rows)
		}
	}
	return p
}

// references are SHA-256 sums of what this Mac's engine writes for
// testPicture under Linux (linux_test.go makes and checks them).
var references = []struct {
	w, h    int
	is422   bool
	quality int
	sum     string
}{
	{640, 480, false, 75, "d2cab0beacc798b3462a8770139a162c6176b45ff358e082e74e281c4bdab57c"},
	{656, 480, true, 90, "d2b968e33ffaf735ec63c1028d93bd51c74e4ce06628805594ff87cfce4cf649"},
	{1920, 1088, false, 50, "cb8996a01dff34dd3cff8cf5bcbd04323cd7581c5c9c5066e098967b7443d666"},
}

const (
	minPSNR   = 33 // dB, a file decoded by software against the picture
	speedRuns = 60
)

// check decodes file with Go's decoder and returns the PSNR in dB of luma
// and chroma together.
func check(file []byte, p *Picture) (float64, error) {
	im, err := jpeg.Decode(bytes.NewReader(file))
	if err != nil {
		return 0, fmt.Errorf("software can't decode the engine's file: %w", err)
	}
	ratio := image.YCbCrSubsampleRatio420
	rows := (p.Height + 1) / 2
	if p.Is422 {
		ratio, rows = image.YCbCrSubsampleRatio422, p.Height
	}
	y, ok := im.(*image.YCbCr)
	if !ok || y.SubsampleRatio != ratio || im.Bounds() != image.Rect(0, 0, p.Width, p.Height) {
		return 0, fmt.Errorf("the engine's file is a %T, %v", im, im.Bounds())
	}
	var sum float64
	add := func(a, b byte) { d := float64(a) - float64(b); sum += d * d }
	for r := 0; r < p.Height; r++ {
		for x := 0; x < p.Width; x++ {
			add(y.Y[r*y.YStride+x], p.Y[r*p.YStride+x])
		}
	}
	for r := 0; r < rows; r++ {
		for x := 0; x < p.Width/2; x++ {
			add(y.Cb[r*y.CStride+x], p.CbCr[r*p.CStride+2*x])
			add(y.Cr[r*y.CStride+x], p.CbCr[r*p.CStride+2*x+1])
		}
	}
	if sum == 0 {
		return 99, nil
	}
	return 10 * math.Log10(255*255*float64(p.Width*(p.Height+rows))/sum), nil
}

// SelfTest (dev.SelfTester, selftest TestJPEG) encodes pictures and compares
// the files with what the same engine writes under Linux and, decoded by
// software, with the pictures, then times 1080p.
func (e *Encoder) SelfTest(ctx context.Context) (string, error) {
	note, differ := "", 0
	for _, t := range references {
		p := testPicture(t.w, t.h, t.is422)
		file, err := e.Encode(ctx, p, t.quality)
		if err != nil {
			return note, fmt.Errorf("%dx%d: %w", t.w, t.h, err)
		}
		psnr, err := check(file, p)
		if err != nil {
			return note, fmt.Errorf("%dx%d, %d bytes: %w", t.w, t.h, len(file), err)
		}
		same := "the same file as under Linux"
		if sum := sha256.Sum256(file); hex.EncodeToString(sum[:]) != t.sum {
			same = "NOT the file Linux gets"
			differ++
		}
		note += fmt.Sprintf("%dx%d 4:2:2 %v quality %d: %d bytes, %.1f dB, %s\n", t.w, t.h, t.is422, t.quality, len(file), psnr, same)
		if psnr < minPSNR {
			return note, errors.New("the file isn't the picture")
		}
	}
	speed, err := e.speed(ctx)
	if err != nil {
		return note, err
	}
	note += speed + "\n" + e.Devices()[0]
	switch {
	case differ > 0:
		return note, fmt.Errorf("%d files differ from Linux's", differ)
	case e.interrupts.Load() == 0: // polling alone would hide a lost interrupt
		return note, fmt.Errorf("no interrupt ever arrived (line requested: %v)", e.line != nil)
	}
	return note, nil
}

// speed times encodes of one 1080p picture, without the copying.
func (e *Encoder) speed(ctx context.Context) (_ string, err error) {
	p := testPicture(1920, 1080, false)
	l, err := p.layout()
	if err != nil {
		return "", err
	}
	in, err := e.alloc.Alloc(l.size, 1<<14)
	if err != nil {
		return "", err
	}
	out, err := e.alloc.Alloc(l.w*l.h*3+headerRoom, 1<<14)
	if err != nil {
		in.Free()
		return "", err
	}
	defer func() {
		if !errors.Is(err, errStuck) {
			in.Free()
			out.Free()
		}
	}()
	l.store(in.Bytes, p)
	t0, n := time.Now(), 0
	for i := 0; i < speedRuns; i++ {
		if n, err = e.encode(ctx, &l, in, out, DefaultQuality); err != nil {
			return "", err
		}
	}
	d := time.Since(t0)
	return fmt.Sprintf("1920x1080: %d encodes in %v (%.0f a second), %d bytes each", speedRuns, d.Round(time.Millisecond), speedRuns/d.Seconds(), n), nil
}
