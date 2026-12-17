package ave

import (
	"bytes"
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
	own, err := e.ownQP(ctx)
	note += own
	if err != nil {
		return note, err
	}
	note += e.Devices()[0]
	switch {
	case differ > 0:
		return note, fmt.Errorf("%d streams differ from Linux's", differ)
	case e.interrupts.Load() == 0: // polling alone would hide a lost interrupt
		return note, fmt.Errorf("no interrupt ever arrived (line requested: %v)", e.line != nil)
	}
	return note, nil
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

// ownQP finds out whether a picture may have another QP than the video was
// started with, which Params.BitRate needs: pictures given QP 40 in a video
// of QP 28 must be the bytes that a video of QP 40 has. Nothing uses BitRate
// yet, so a no is a note and no failure.
func (e *Encoder) ownQP(ctx context.Context) (string, error) {
	const pictures = 4
	encode := func(quality int, qp func(n uint32) int) (out [][]byte, err error) {
		v, err := e.Open(ctx, Params{Width: 640, Height: 480, FPSNum: 30, FPSDen: 1, GOP: 15, Quality: quality, Profile: High})
		if err != nil {
			return nil, err
		}
		v.s.forced = qp
		for n := range pictures {
			b, err := v.Encode(ctx, testPicture(640, 480, n))
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, v.Close()
	}
	want, err := encode(30, nil) // QP 40
	if err != nil {
		return "", err
	}
	got, err := encode(60, func(uint32) int { return 40 })
	if err != nil {
		return "a picture's own QP stops the encoder\n", err
	}
	same, sizes := 0, [2][]int{}
	for n := range want {
		if bytes.Equal(want[n], got[n]) {
			same++
		}
		sizes[0], sizes[1] = append(sizes[0], len(want[n])), append(sizes[1], len(got[n]))
	}
	return fmt.Sprintf("a picture's own QP: %d of %d pictures as in a video of that QP (%v bytes, %v wanted)\n", same, pictures, sizes[1], sizes[0]), nil
}
