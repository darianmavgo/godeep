package isp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"time"
)

// SelfTest (selftest TestCamera): two frames from the sensor. A real
// picture has light and detail in it, and sensor noise makes no two frames
// alike. Only those numbers are reported; no picture is kept.
func (c *Camera) SelfTest(ctx context.Context) (string, error) {
	a, err := c.Grab(ctx)
	if err != nil {
		return "", fmt.Errorf("first frame: %w", err)
	}
	first := bytes.Clone(a.NV12)
	b, err := c.Grab(ctx)
	if err != nil {
		return "", fmt.Errorf("second frame: %w", err)
	}
	mean, dev := luma(b)
	cb, cr := chroma(b)
	note := fmt.Sprintf("%dx%d NV12, strides %d/%d; luma mean %.1f, deviation %.1f; chroma mean Cb %.1f Cr %.1f (128: grey)", b.Width, b.Height, b.StrideY, b.StrideUV, mean, dev, cb, cr)
	have, _ := fs.Glob(fwFS, "fw/*.dat")
	if c.calibrated.Load() {
		note += "; calibrated"
	} else {
		note += fmt.Sprintf("; not calibrated (%d setfiles in the image)", len(have))
	}
	switch {
	case !c.calibrated.Load() && len(have) > 0:
		return "", errors.New("the image has setfiles but none was loaded: " + note)
	case dev < 0.5:
		return "", errors.New("the frame is one flat colour: " + note)
	case bytes.Equal(first, b.NV12):
		return "", errors.New("two frames are identical: " + note)
	}
	if len(have) > 0 {
		cmp, err := c.compare(ctx)
		if err != nil {
			return "", fmt.Errorf("%s; comparing with and without calibration: %w", note, err)
		}
		note += "; " + cmp
	}
	return note, nil
}

// compare films the same room for settle without calibration, then with
// it, each in a session of its own, and says how the last frames differ.
func (c *Camera) compare(ctx context.Context) (string, error) {
	const settle = 1500 * time.Millisecond
	var out []string
	for _, cal := range []bool{false, true} {
		c.noCal.Store(!cal)
		// Each start configures anew: wait for the session to end.
		select {
		case <-time.After(linger + 500*time.Millisecond):
		case <-ctx.Done():
			c.noCal.Store(false)
			return "", ctx.Err()
		}
		var last Frame
		var n int
		end := time.Now().Add(settle)
		err := c.Stream(ctx, func(f Frame) bool { last, n = f, n+1; return time.Now().Before(end) })
		c.noCal.Store(false)
		if err != nil {
			return "", err
		}
		if c.calibrated.Load() != cal {
			return "", fmt.Errorf("calibration %v asked, %v given", cal, c.calibrated.Load())
		}
		mean, dev := luma(last)
		cb, cr := chroma(last)
		name := map[bool]string{false: "without", true: "with"}[cal]
		out = append(out, fmt.Sprintf("%s calibration after %d frames: luma %.1f±%.1f, Cb %.1f Cr %.1f", name, n, mean, dev, cb, cr))
	}
	return strings.Join(out, "; "), nil
}

// chroma is the mean of a frame's Cb and Cr.
func chroma(f Frame) (cb, cr float64) {
	var n float64
	for y := range f.Height / 2 {
		off := f.Height*f.StrideY + y*f.StrideUV
		if off+f.Width > len(f.NV12) {
			break
		}
		row := f.NV12[off : off+f.Width]
		for i := 0; i+1 < len(row); i += 2 {
			cb, cr, n = cb+float64(row[i]), cr+float64(row[i+1]), n+1
		}
	}
	if n == 0 {
		return 128, 128
	}
	return cb / n, cr / n
}

// luma is the mean and standard deviation of a frame's Y plane.
func luma(f Frame) (mean, dev float64) {
	var n, sum, sq float64
	for y := range f.Height {
		off := y * f.StrideY
		if off+f.Width > len(f.NV12) {
			break
		}
		for _, v := range f.NV12[off : off+f.Width] {
			x := float64(v)
			n, sum, sq = n+1, sum+x, sq+x*x
		}
	}
	if n == 0 {
		return 0, 0
	}
	mean = sum / n
	return mean, math.Sqrt(max(0, sq/n-mean*mean))
}
