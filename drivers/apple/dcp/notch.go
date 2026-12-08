package dcp

import (
	"encoding/binary"
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
)

// The notch rows: iBoot's framebuffer covers the whole panel, and m1n1's
// simplefb starts NotchHeight rows into it, so the rows beside the notch
// are memory godeep can write without the DCP. Whether the panel shows
// them depends on what iBoot told the DCP to scan out: dcp notch is the
// experiment.

// encodePixel packs c in the boot framebuffer's format.
func encodePixel(format string, c color.RGBA) (uint32, error) {
	switch format {
	case "x2r10g10b10", "a2r10g10b10":
		s := func(v uint8) uint32 { return uint32(v)<<2 | uint32(v)>>6 }
		return s(c.R)<<20 | s(c.G)<<10 | s(c.B), nil
	case "x8r8g8b8", "a8r8g8b8":
		return 0xff<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B), nil
	}
	return 0, fmt.Errorf("framebuffer format %q", format)
}

// NotchPattern names what dcp notch draws.
func parseNotch(spec string) (func(x, y, w, h int) color.RGBA, error) {
	switch spec {
	case "", "bar":
		return func(int, int, int, int) color.RGBA { return color.RGBA{0x1e, 0x1f, 0x2e, 0xff} }, nil
	case "off", "black":
		return func(int, int, int, int) color.RGBA { return color.RGBA{A: 0xff} }, nil
	case "ruler":
		return ruler, nil
	}
	s := strings.TrimPrefix(spec, "#")
	if len(s) == 6 {
		if v, err := strconv.ParseUint(s, 16, 32); err == nil {
			c := color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}
			return func(int, int, int, int) color.RGBA { return c }, nil
		}
	}
	return nil, fmt.Errorf("notch: want bar, off, ruler or RRGGBB, not %q", spec)
}

// ruler paints 128-pixel bands, each its own hue around the colour wheel
// (band k of n), with white ticks every 16 pixels (taller every 64): a
// photo of the strip gives the notch's edges to 16 pixels.
func ruler(x, y, w, h int) color.RGBA {
	if x%16 == 0 && (y < h/4 || (x%64 == 0 && y < h/2) || x%128 == 0) {
		return color.RGBA{0xff, 0xff, 0xff, 0xff}
	}
	n := (w + 127) / 128
	return hue(float64(x/128) / float64(n))
}

func hue(t float64) color.RGBA {
	h := t * 6
	f := h - math.Floor(h)
	q, p := uint8(255*(1-f)), uint8(255*f)
	switch int(h) % 6 {
	case 0:
		return color.RGBA{255, p, 0, 255}
	case 1:
		return color.RGBA{q, 255, 0, 255}
	case 2:
		return color.RGBA{0, 255, p, 255}
	case 3:
		return color.RGBA{0, q, 255, 255}
	case 4:
		return color.RGBA{p, 0, 255, 255}
	}
	return color.RGBA{255, 0, q, 255}
}

// paintNotch writes the rows above m1n1's framebuffer.
func paintNotch(b BootFB, rows int, spec string) error {
	f, err := parseNotch(spec)
	if err != nil {
		return err
	}
	if b.Pix == nil || rows <= 0 || b.Width <= 0 {
		return fmt.Errorf("no notch rows to paint (board gave %d rows, %d bytes)", rows, len(b.Pix))
	}
	if rows*b.Stride > len(b.Pix) || b.Width*4 > b.Stride {
		return fmt.Errorf("notch rows %d x stride %d don't fit %d bytes", rows, b.Stride, len(b.Pix))
	}
	for y := range rows {
		row := b.Pix[y*b.Stride:]
		for x := range b.Width {
			v, err := encodePixel(b.Format, f(x, y, b.Width, rows))
			if err != nil {
				return err
			}
			binary.LittleEndian.PutUint32(row[4*x:], v)
		}
	}
	return nil
}
