package skia

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
)

var errICO = errors.New("ico: bad file")

// isICO reports whether b is a Windows icon or cursor, as most sites'
// favicon.ico is.
func isICO(b []byte) bool {
	return len(b) >= 22 && b[0] == 0 && b[1] == 0 && (b[2] == 1 || b[2] == 2) && b[3] == 0 && (b[4] != 0 || b[5] != 0) && b[9] == 0
}

// decodeICO returns the largest picture of an icon, and of those the one with
// the most colors, as Chromium does.
func decodeICO(b []byte) (image.Image, error) {
	le := binary.LittleEndian
	n := int(le.Uint16(b[4:]))
	var best []byte
	area, depth := 0, -1
	for i := range n {
		at := 6 + 16*i
		if at+16 > len(b) {
			break
		}
		e := b[at:]
		w, h, bits := int(e[0]), int(e[1]), int(le.Uint16(e[6:]))
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if b[2] == 2 { // a cursor has its hot spot there
			bits = 0
		}
		size, from := uint64(le.Uint32(e[8:])), uint64(le.Uint32(e[12:]))
		if from >= uint64(len(b)) || w*h < area || w*h == area && bits <= depth {
			continue
		}
		best, area, depth = b[from:min(from+size, uint64(len(b)))], w*h, bits
	}
	if bytes.HasPrefix(best, []byte("\x89PNG")) {
		return png.Decode(bytes.NewReader(best))
	}
	return decodeDIB(best)
}

// decodeDIB decodes a bitmap without a file header that has a mask of one bit
// to the pixel below it.
func decodeDIB(b []byte) (image.Image, error) {
	le := binary.LittleEndian
	if len(b) < 40 {
		return nil, errICO
	}
	head, w, h := int(le.Uint32(b)), int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bits, packed, used := int(le.Uint16(b[14:])), le.Uint32(b[16:]), int(le.Uint32(b[32:]))
	up := h > 0
	if !up {
		h = -h
	}
	h /= 2 // the mask counts
	if head < 40 || head > len(b) || w <= 0 || h <= 0 || w > 1024 || h > 1024 || packed != 0 {
		return nil, errICO
	}
	b = b[head:]
	var pal []byte
	switch bits {
	case 1, 4, 8:
		if used <= 0 || used > 1<<bits {
			used = 1 << bits
		}
		if len(b) < 4*used {
			return nil, errICO
		}
		pal, b = b[:4*used], b[4*used:]
	case 16, 24, 32:
	default:
		return nil, errICO
	}
	row, maskRow := (w*bits+31)/32*4, (w+31)/32*4
	if len(b) < row*h {
		return nil, errICO
	}
	mask := b[row*h:]
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	alpha := false
	for y := range h {
		line := y
		if up {
			line = h - 1 - y
		}
		src := b[line*row:]
		for x := range w {
			c := color.NRGBA{A: 255}
			switch bits {
			case 32:
				c = color.NRGBA{src[4*x+2], src[4*x+1], src[4*x], src[4*x+3]}
				alpha = alpha || c.A != 0
			case 24:
				c.R, c.G, c.B = src[3*x+2], src[3*x+1], src[3*x]
			case 16:
				v := int(le.Uint16(src[2*x:]))
				five := func(v int) uint8 { return uint8((v & 31) * 255 / 31) }
				c.R, c.G, c.B = five(v>>10), five(v>>5), five(v)
			default:
				i := int(src[x*bits/8]) >> (8 - bits - x*bits%8) & (1<<bits - 1)
				if i < used {
					c.R, c.G, c.B = pal[4*i+2], pal[4*i+1], pal[4*i]
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	if alpha { // which says it better than the mask
		return img, nil
	}
	for y := range h {
		line := y
		if up {
			line = h - 1 - y
		}
		for x := range w {
			a := uint8(255)
			if at := line*maskRow + x/8; at < len(mask) && mask[at]>>(7-x%8)&1 != 0 {
				a = 0
			}
			img.Pix[img.PixOffset(x, y)+3] = a
		}
	}
	return img, nil
}

// ICOSizes are the sizes of the pictures in a Windows icon, nil if b is none.
func ICOSizes(b []byte) (out []image.Point) {
	if !isICO(b) {
		return nil
	}
	for i := range int(binary.LittleEndian.Uint16(b[4:])) {
		at := 6 + 16*i
		if at+16 > len(b) {
			break
		}
		s := image.Pt(int(b[at]), int(b[at+1]))
		if s.X == 0 {
			s.X = 256
		}
		if s.Y == 0 {
			s.Y = 256
		}
		out = append(out, s)
	}
	return out
}
