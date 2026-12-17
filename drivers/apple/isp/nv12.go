package isp

import (
	"fmt"
	"time"
)

// Frame is one NV12 picture the ISP returned. NV12 is the Y plane
// (StrideY bytes per row) followed by the interleaved UV plane
// (StrideUV bytes per row, Height/2 rows). The bytes are a copy, so the
// driver can reuse the DMA buffer.
type Frame struct {
	Width, Height     int
	StrideY, StrideUV int
	NV12              []byte
	At                time.Time // when the sensor saw it
}

// latency is how long a frame takes from the sensor to its buffer, as the
// firmware reports it (34.4 ms at 30 frames a second, 2026-12-17 boot).
const latency = 34 * time.Millisecond

// NV12ToXRGB converts a limited-range BT.601 NV12 frame to packed
// XRGB8888 (B, G, R, 0xff), the order gpu.Surface uses.
func NV12ToXRGB(f Frame) ([]byte, error) {
	w, h := f.Width, f.Height
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || w%2 != 0 || h%2 != 0 {
		return nil, fmt.Errorf("isp: bad frame size %dx%d", w, h)
	}
	if f.StrideY < w || f.StrideUV < w {
		return nil, fmt.Errorf("isp: stride %d/%d is narrower than %d", f.StrideY, f.StrideUV, w)
	}
	ySize := f.StrideY * h
	uvSize := f.StrideUV * (h / 2)
	if len(f.NV12) < ySize+uvSize {
		return nil, fmt.Errorf("isp: NV12 is %d bytes, need %d", len(f.NV12), ySize+uvSize)
	}
	y := f.NV12[:ySize]
	uv := f.NV12[ySize : ySize+uvSize]
	out := make([]byte, 4*w*h)
	for row := 0; row < h; row++ {
		ys := y[row*f.StrideY : row*f.StrideY+w]
		us := uv[(row/2)*f.StrideUV:]
		d := out[row*4*w:]
		for x := 0; x < w; x++ {
			c := int(ys[x]) - 16
			if c < 0 {
				c = 0
			}
			u := int(us[x&^1]) - 128
			v := int(us[x&^1+1]) - 128
			d[4*x] = clip8((298*c + 516*u + 128) >> 8)
			d[4*x+1] = clip8((298*c - 100*u - 208*v + 128) >> 8)
			d[4*x+2] = clip8((298*c + 409*v + 128) >> 8)
			d[4*x+3] = 0xff
		}
	}
	return out, nil
}

func clip8(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// Letterbox nearest-neighbour scales a packed XRGB image into dst, centered.
// dst stride is dstStride bytes per row. Source stride is 4*srcW.
func Letterbox(dst []byte, dstStride, dstW, dstH int, src []byte, srcW, srcH int) error {
	if dstW <= 0 || dstH <= 0 || srcW <= 0 || srcH <= 0 {
		return fmt.Errorf("isp: bad letterbox %dx%d from %dx%d", dstW, dstH, srcW, srcH)
	}
	if len(src) < 4*srcW*srcH || len(dst) < dstStride*dstH || dstStride < 4*dstW {
		return fmt.Errorf("isp: letterbox buffer is short")
	}
	// Scale as a fixed-point ratio: dst pixels per source pixel, then fit.
	scaleW := dstW / srcW
	scaleH := dstH / srcH
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	if scale < 1 {
		scale = 1
		// Source is larger than the display: sample it down.
		return letterboxDown(dst, dstStride, dstW, dstH, src, srcW, srcH)
	}
	dw, dh := srcW*scale, srcH*scale
	x0 := (dstW - dw) / 2
	y0 := (dstH - dh) / 2
	for y := 0; y < dh; y++ {
		sy := y / scale
		srow := src[sy*4*srcW:]
		drow := dst[(y0+y)*dstStride+4*x0:]
		for x := 0; x < dw; x++ {
			sx := x / scale
			d := drow[4*x : 4*x+4]
			s := srow[4*sx : 4*sx+4]
			d[0], d[1], d[2], d[3] = s[0], s[1], s[2], s[3]
		}
	}
	return nil
}

func letterboxDown(dst []byte, dstStride, dstW, dstH int, src []byte, srcW, srcH int) error {
	// Fit the source inside the destination. 16.16 steps.
	fitW, fitH := dstW, dstH
	if srcW*dstH < srcH*dstW {
		fitW = srcW * dstH / srcH
	} else if srcH != 0 {
		fitH = srcH * dstW / srcW
	}
	if fitW < 1 {
		fitW = 1
	}
	if fitH < 1 {
		fitH = 1
	}
	x0 := (dstW - fitW) / 2
	y0 := (dstH - fitH) / 2
	for y := 0; y < fitH; y++ {
		sy := y * srcH / fitH
		srow := src[sy*4*srcW:]
		drow := dst[(y0+y)*dstStride+4*x0:]
		for x := 0; x < fitW; x++ {
			sx := x * srcW / fitW
			d := drow[4*x : 4*x+4]
			s := srow[4*sx : 4*sx+4]
			d[0], d[1], d[2], d[3] = s[0], s[1], s[2], s[3]
		}
	}
	return nil
}
