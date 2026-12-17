package ave

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// testPicture is picture n of a moving test video, the same on every run:
// slopes, a disc and a patch of fine detail, both moving.
func testPicture(w, h, n int) *Picture {
	p := &Picture{YStride: w, CStride: w, Y: make([]byte, w*h), CbCr: make([]byte, w*(h/2))}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := x*160/w + y*40/h + 16
			if dx, dy := x-w/3-6*n, y-h/2-2*n; dx*dx+dy*dy < h*h/16 {
				v = 235 - v/2
			}
			if (x+3*n)/32%4 == 1 && y/32%4 == 2 {
				v += ((x+3*n)*7 ^ y*13) & 31
			}
			p.Y[y*w+x] = byte(v)
		}
	}
	for y := 0; y < h/2; y++ {
		for x := 0; x < w/2; x++ {
			p.CbCr[y*w+2*x] = byte(64 + x*128/(w/2) + n)
			p.CbCr[y*w+2*x+1] = byte(192 - y*128/(h/2))
		}
	}
	return p
}

// references are SHA-256 sums of what this Mac's encoder writes for the test
// video under Linux (linux_test.go makes and checks them).
var references = []struct {
	in       Params
	pictures int
	sum      string
}{
	{Params{Width: 640, Height: 480, FPSNum: 30, FPSDen: 1, GOP: 4, Quality: 50, Profile: Main}, 6, "206f4d9e8f02e61026b6ac3b7cbe35e6dd362ae40477ff96df8aa3048311eee9"},
	{Params{Width: 1920, Height: 1080, FPSNum: 60, FPSDen: 1, GOP: 30, Quality: 70, Profile: High}, 5, "0c8dbad53524c093d01e5c8e12edf6f80798e99e35393ced104904e397318d4e"},
	{Params{Width: 704, Height: 496, FPSNum: 30000, FPSDen: 1001, GOP: 2, Quality: 90, Profile: Baseline}, 4, "88f6fa72eafaf54c7c45e7efebda484d3ef05e64a00c308997b652e3d51885c1"},
}

const speedPictures = 120

// SelfTest (dev.SelfTester, selftest TestAVE) encodes short videos and
// compares them with what the same encoder writes under Linux, then times
// 1080p.
func (e *Encoder) SelfTest(ctx context.Context) (string, error) {
	note, differ := "", 0
	for _, t := range references {
		name := fmt.Sprintf("%dx%d profile %d quality %d", t.in.Width, t.in.Height, t.in.Profile, t.in.Quality)
		t0 := time.Now()
		v, err := e.Open(ctx, t.in)
		if err != nil {
			return note, fmt.Errorf("%s: %w", name, err)
		}
		opened := time.Since(t0)
		h, sizes := sha256.New(), []int{}
		for n := 0; n < t.pictures; n++ {
			b, err := v.Encode(ctx, testPicture(t.in.Width, t.in.Height, n))
			if err != nil {
				return note, fmt.Errorf("%s: %w", name, err)
			}
			h.Write(b)
			sizes = append(sizes, len(b))
		}
		t0 = time.Now()
		if err := v.Close(); err != nil {
			return note, fmt.Errorf("%s: %w", name, err)
		}
		same := "the same stream as under Linux"
		if hex.EncodeToString(h.Sum(nil)) != t.sum {
			same = "NOT the stream Linux gets"
			differ++
		}
		note += fmt.Sprintf("%s: %d pictures of %v bytes, %s (opened in %v, closed in %v)\n", name, t.pictures, sizes, same,
			opened.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))
	}
	speed, err := e.speed(ctx)
	note += speed
	if err != nil {
		return note, err
	}
	note += e.Devices()[0] + "\n"
	switch {
	case differ > 0:
		return note, fmt.Errorf("%d streams differ from Linux's", differ)
	case e.interrupts.Load() == 0: // polling alone would hide a lost interrupt
		return note, fmt.Errorf("no interrupt ever arrived (line requested: %v)", e.line != nil)
	}
	return note + e.experiments(ctx), nil
}

// speed times 1080p with every picture slot in use, without copying the
// pictures in.
func (e *Encoder) speed(ctx context.Context) (string, error) {
	v, err := e.Open(ctx, Params{Width: 1920, Height: 1080, FPSNum: 60, FPSDen: 1, GOP: 60, Quality: 60, Profile: High})
	if err != nil {
		return "", err
	}
	s, total := v.s, 0
	var took time.Duration
	err = e.ask(ctx, func() error {
		for i := 0; i < frameSlots; i++ {
			if err := s.load(i, testPicture(1920, 1080, i)); err != nil {
				return err
			}
		}
		t0, taken := time.Now(), uint32(0)
		for taken < speedPictures {
			if s.n < speedPictures && s.n-taken < frameSlots {
				if err := s.submit(e); err != nil {
					return e.fail(err)
				}
				continue
			}
			b, err := s.collect(e, taken)
			if err != nil {
				return e.fail(err)
			}
			total += len(b)
			taken++
		}
		took = time.Since(t0)
		return nil
	})
	if err != nil {
		return "", err
	}
	asked := "with the PMP's speed"
	if e.slow != nil {
		asked = "without the PMP's speed: " + e.slow.Error()
	}
	return fmt.Sprintf("1920x1080: %d pictures in %v (%.0f a second), %d KB, %s\n", speedPictures, took.Round(time.Millisecond),
		speedPictures/took.Seconds(), total>>10, asked), v.Close()
}

// word is a 32-bit word of a command.
type word struct {
	at int
	v  uint32
}

// experiments look for the word of Start that keeps P pictures from costing
// 130 KB each, even of a still film (docs/mac/NativeMac.md). The ones that
// may stop the firmware are last: nothing starts it again before the next
// boot, so this is the last thing the self test does, and never fails it.
var experiments = [][]word{
	nil, // as it is
	{{0xffb4, 24}, {0xffb8, 24}, {0xffbc, 24}}, // the control: another QP
	// The doubles 1.0 and 0.5 that newer chips get below the QP limits.
	{{0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xfce0, 1}}, // 6% less under Linux
	{{0xfce0, 2}}, {{0xfce0, 3}}, {{0xfce0, 4}}, {{0xfce0, 0x10}}, {{0xfce0, 0x100}},
	{{0xfce0, 1}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xfcf4, 1}}, {{0xfcf4, 2}}, {{0xfcf4, 3}},
	{{0xfcf0, 0}}, {{0xfcf0, 1}}, {{0xfcf0, 7}}, // "skip mode", 3 otherwise
	{{0xffac, 2}}, {{0xffac, 0x10}}, {{0xffac, 0x100}}, {{0xffac, 0x3f800000}},
	{{0xff70, 0x10}}, {{0xff70, 0x100}}, {{0xff70, 0x3f800000}}, {{0xff74, 0x3ff00000}},
	{{0xff74, 0x3ff00000}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xfd30, 2}}, {{0xfcd8, 0x8202}},
	{{0x68, 1}}, {{0x6c, 1}}, {{0x74, 1}}, {{0x7c, 1}}, {{0x80, 1}}, {{0x84, 1}},
	// The firmware's own rate control at 8 Mbit/s: modes 4 and 1.
	{{0xff50, 4}, {0xff30, 8e6}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
	{{0xff50, 1}, {0xff30, 8e6}, {0xfcd8, 0x8202}, {0xff7c, 0x3ff00000}, {0xff84, 0x3fe00000}},
}

// grainy is the test video's first picture with grain, which the key picture
// loses at QP 36: what a camera's still film is to the encoder.
func grainy(w, h int) *Picture {
	p, r := testPicture(w, h, 0), uint32(1)
	for i, v := range p.Y {
		r ^= r << 13
		r ^= r >> 17
		r ^= r << 5
		p.Y[i] = byte(min(max(int(v)+int(r>>8%13)-6, 16), 235))
	}
	return p
}

func (e *Encoder) experiments(ctx context.Context) string {
	const w, h, quality = 1920, 1080, 42 // QP 36
	note, pic := "experiments, a still film's pictures in bytes:\n", grainy(w, h)
	for _, words := range experiments {
		name := "as it is"
		if words != nil {
			name = ""
			for _, w := range words {
				name += fmt.Sprintf("%x=%x ", w.at, w.v)
			}
		}
		sizes, err := e.experiment(ctx, Params{Width: w, Height: h, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: quality, Profile: High}, words, pic)
		note += fmt.Sprintf("  %s: %v\n", name, sizes)
		if err != nil {
			return note + fmt.Sprintf("  stopped there: %v\n", err)
		}
	}
	return note
}

func (e *Encoder) experiment(ctx context.Context, in Params, words []word, pic *Picture) (sizes []int, err error) {
	v, err := e.open(ctx, in, words)
	if err != nil {
		return nil, err
	}
	for range 4 {
		b, err := v.Encode(ctx, pic)
		if err != nil {
			return sizes, err
		}
		sizes = append(sizes, len(b))
	}
	return sizes, v.Close()
}
