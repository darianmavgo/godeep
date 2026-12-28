package prores

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/darianmavgo/puremedia/prores"
	"github.com/darianmavgo/puremedia/prores/clips"
)

const (
	minPSNR   = 38 // dB, an encode against its source
	speedRuns = 30
)

// compare returns the largest difference between two pictures, how many
// samples differ by more than one step, and the PSNR in dB. Decoders clip
// to 4..1019 or not, so both are clipped first.
func compare(a, b *prores.Image) (most, off int, psnr float64, err error) {
	if a.Width != b.Width || a.Height != b.Height || a.Is444 != b.Is444 {
		return 0, 0, 0, fmt.Errorf("%dx%d against %dx%d", a.Width, a.Height, b.Width, b.Height)
	}
	var sum float64
	n := 0
	for i, p := range [][]uint16{a.Y, a.Cb, a.Cr} {
		q := [][]uint16{b.Y, b.Cb, b.Cr}[i]
		for j, v := range p {
			d := int(min(max(v, 4), 1019)) - int(min(max(q[j], 4), 1019))
			d = max(d, -d)
			most = max(most, d)
			if d > 1 {
				off++
			}
			sum += float64(d * d)
			n++
		}
	}
	if sum == 0 {
		return 0, 0, 99, nil
	}
	return most, off, 10 * math.Log10(1023*1023*float64(n)/sum), nil
}

// SelfTest (dev.SelfTester, selftest TestProRes) decodes two frames ffmpeg
// made and compares them with the software decoder, then encodes the
// pictures and checks the result with both decoders, then times 1080p.
func (c *Codec) SelfTest(ctx context.Context) (string, error) {
	note := ""
	var last *prores.Image
	for _, t := range []struct {
		name  string
		frame []byte
		prof  Profile
	}{{"4:4:4", clips.P4444, P4444}, {"4:2:2", clips.HQ422, HQ}} {
		want, err := prores.Decode(t.frame)
		if err != nil {
			return note, err
		}
		got, err := c.Decode(ctx, t.frame)
		if err != nil {
			return note, fmt.Errorf("%s decode: %w\n%s", t.name, err, note)
		}
		most, off, psnr, err := compare(got, want)
		if err != nil {
			return note, err
		}
		note += fmt.Sprintf("%s decode against software: largest difference %d of 1023, %d samples off by more than 1, %.1f dB\n", t.name, most, off, psnr)
		if most > 2 {
			return note, errors.New("the hardware's picture isn't the software's\n" + note)
		}
		b, err := c.Encode(ctx, want, t.prof)
		if err != nil {
			return note, fmt.Errorf("%s encode: %w\n%s", t.name, err, note)
		}
		soft, err := prores.Decode(b)
		if err != nil {
			return note, fmt.Errorf("%s: software can't decode the hardware's frame: %w\n%s", t.name, err, note)
		}
		_, _, psnr, err = compare(soft, want)
		if err != nil {
			return note, err
		}
		hard, err := c.Decode(ctx, b)
		if err != nil {
			return note, fmt.Errorf("%s: decode of its own frame: %w\n%s", t.name, err, note)
		}
		if most, _, _, err = compare(hard, soft); err != nil {
			return note, err
		}
		note += fmt.Sprintf("%s encode: %d bytes, %.1f dB from the source; its own decode differs from software by %d at most\n", t.name, len(b), psnr, most)
		if psnr < minPSNR || most > 2 {
			return note, errors.New("the hardware's encode is wrong\n" + note)
		}
		last = want
	}
	speed, err := c.speed(ctx, last)
	if err != nil {
		return note, fmt.Errorf("1080p: %w\n%s", err, note)
	}
	note += speed + "\n" + c.Devices()[0]
	// Polling alone would hide a lost interrupt and cap the speed at one
	// frame per poll.
	if c.interrupts.Load() == 0 {
		return note, fmt.Errorf("no interrupt ever arrived (line requested: %v)\n%s", c.line != nil, note)
	}
	return note, nil
}

// speed times encodes of a 1920x1080 picture tiled from im (4:2:2).
func (c *Codec) speed(ctx context.Context, im *prores.Image) (string, error) {
	big := &prores.Image{ChromaWidth: 960}
	big.Width, big.Height = 1920, 1080
	tile := func(src []uint16, w, dw int) []uint16 {
		dst := make([]uint16, dw*1080)
		for i := range dst {
			dst[i] = src[i/dw%im.Height*w+i%dw%w]
		}
		return dst
	}
	big.Y, big.Cb, big.Cr = tile(im.Y, im.Width, 1920), tile(im.Cb, im.ChromaWidth, 960), tile(im.Cr, im.ChromaWidth, 960)
	p, err := newPicture(1920, 1080, false)
	if err != nil {
		return "", err
	}
	b, free, err := c.buffers(p.bytes(), 1920*1088*3)
	if err != nil {
		return "", err
	}
	defer func() { free(err) }()
	p.store(b[0].Bytes, big)
	p.place(b[0].Bus)
	t0 := time.Now()
	for i := 0; i < speedRuns; i++ {
		if err = c.encode(ctx, &p, HQ, b[1]); err != nil {
			return "", err
		}
	}
	d := time.Since(t0)
	return fmt.Sprintf("1920x1080 422 HQ: %d encodes in %v (%.0f a second), %d bytes each", speedRuns, d.Round(time.Millisecond),
		speedRuns/d.Seconds(), be.Uint32(b[1].Bytes)), nil
}
