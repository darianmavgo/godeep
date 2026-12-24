package pic

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math/bits"
)

var errBMP = errors.New("bmp: bad file")

// bmpFile is what the headers of a BMP file say, checked as Chromium's
// bmp_image_reader.cc checks it.
type bmpFile struct {
	w, h    int
	down    bool // the first row is the top one
	bits    int
	packed  uint32 // the compression
	colors  []color.NRGBA
	masks   [4]uint32
	hasMask bool // for what isn't opaque
	data    []byte
}

const (
	bmpRGB = iota
	bmpRLE8
	bmpRLE4
	bmpFields
	_
	_
	bmpAlphaFields
	bmpRLE24 = 100 // number 4 of OS/2
)

func readBMP(b []byte) (*bmpFile, error) {
	if len(b) < 26 || b[0] != 'B' || b[1] != 'M' {
		return nil, errBMP
	}
	u16 := func(i int) int { return int(binary.LittleEndian.Uint16(b[i:])) }
	u32 := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
	at, size := u32(10), u32(14)
	if size > 1<<16 || uint64(len(b)) < 14+uint64(size) {
		return nil, errBMP
	}
	head := int(size)
	f := &bmpFile{}
	os1, os2 := head == 12, false
	used := uint32(0)
	switch {
	case os1:
		f.w, f.h, f.bits = u16(18), u16(20), u16(24)
	case head >= 16:
		field := func(i int) uint32 { // those that a short header lacks are 0
			if i+4 > head {
				return 0
			}
			return u32(14 + i)
		}
		h := int32(field(8))
		f.w, f.h, f.bits = int(int32(field(4))), int(h), u16(28)
		if h < 0 {
			f.h, f.down = -int(h), true
		}
		f.packed, used = field(16), field(32)
		windows := head == 40 || head == 52 || head == 56 || head == 108 || head == 124
		if !windows && head <= 64 && (head&3 == 0 || head == 42 || head == 46) {
			if os2 = true; f.packed == 4 {
				f.packed = bmpRLE24
			}
		} else if !windows {
			return nil, errBMP
		}
	default:
		return nil, errBMP
	}
	ok := f.w > 0 && f.h > 0 && f.w < 1<<16 && f.h < 1<<16 && f.w*f.h <= mostPixels && !(f.down && (os1 || os2))
	switch f.bits {
	case 1, 4, 8, 24:
	case 2, 16, 32:
		ok = ok && !os1 && !os2
	default:
		ok = false
	}
	switch f.packed {
	case bmpRGB:
	case bmpRLE8:
		ok = ok && f.bits <= 8
	case bmpRLE4:
		ok = ok && f.bits <= 4
	case bmpFields, bmpAlphaFields:
		ok = ok && !os1 && !os2 && (f.bits == 16 || f.bits == 32)
	case bmpRLE24:
		ok = ok && os2 && f.bits == 24
	default:
		ok = false
	}
	if !ok {
		return nil, errBMP
	}
	end := 14 + head
	if f.bits >= 16 {
		n := 0 // of masks
		if f.packed == bmpFields || f.packed == bmpAlphaFields {
			if n = 3; head >= 56 || head < 52 && f.packed == bmpAlphaFields {
				n = 4
			}
			if head < 52 {
				if len(b) < end+4*n || at != 0 && int(at) < end+4*n {
					return nil, errBMP
				}
				end += 4 * n
			}
			for i := range n {
				f.masks[i] = u32(54 + 4*i)
			}
		} else {
			if f.masks = [4]uint32{0xff0000, 0xff00, 0xff}; f.bits == 16 {
				f.masks = [4]uint32{0x7c00, 0x3e0, 0x1f}
			}
			if head >= 56 && !os2 {
				f.masks[3] = u32(66)
			}
		}
		var all uint32
		for i := range f.masks {
			if f.bits < 32 {
				f.masks[i] &= 1<<f.bits - 1
			}
			m := f.masks[i]
			if run := m >> bits.TrailingZeros32(m); all&m != 0 || run&(run+1) != 0 {
				return nil, errBMP
			}
			all |= m
		}
		f.hasMask = f.masks[3] != 0
	} else {
		n, each := 1<<f.bits, 4
		if used > 0 && int64(used) < int64(n) {
			n = int(used)
		}
		if os1 {
			each = 3
		}
		if at != 0 && int64(at) < int64(end+n*each) {
			n = max(0, int(at)-end) / each
		}
		if len(b) < end+n*each {
			return nil, errBMP
		}
		for ; n > 0; n-- {
			f.colors = append(f.colors, color.NRGBA{R: b[end+2], G: b[end+1], B: b[end], A: 255})
			end += each
		}
	}
	if at != 0 {
		if int64(at) < int64(end) && f.bits >= 16 || int64(at) > int64(len(b)) {
			return nil, errBMP
		}
		end = int(at)
	}
	f.data = b[end:]
	return f, nil
}

// decodeBMP decodes a BMP file, as far as its data goes.
func decodeBMP(b []byte) (image.Image, error) {
	f, err := readBMP(b)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, f.w, f.h))
	row := func(y int) []byte { // y counts as in the file
		if !f.down {
			y = f.h - 1 - y
		}
		return img.Pix[y*img.Stride:][:4*f.w]
	}
	switch f.packed {
	case bmpRLE8, bmpRLE4, bmpRLE24:
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
		f.unpack(row)
	default:
		f.plain(img, row)
	}
	return img, nil
}

// color is that of the palette. What is beyond it is black.
func (f *bmpFile) color(i int) color.NRGBA {
	if i < len(f.colors) {
		return f.colors[i]
	}
	return color.NRGBA{A: 255}
}

func (f *bmpFile) plain(img *image.NRGBA, row func(int) []byte) {
	var shift, wide [4]int
	for i, m := range f.masks {
		if m != 0 {
			shift[i], wide[i] = bits.TrailingZeros32(m), bits.OnesCount32(m)
		}
	}
	part := func(v uint32, i int) uint8 {
		if wide[i] == 0 {
			return 0
		}
		v = v & f.masks[i] >> shift[i]
		if wide[i] >= 8 {
			return uint8(v >> (wide[i] - 8))
		}
		top := uint32(1)<<wide[i] - 1
		return uint8((v*255 + top/2) / top)
	}
	stride := (f.w*f.bits + 31) / 32 * 4
	seen := false // an alpha that isn't 0
	last := 0
	for y := 0; y < f.h && len(f.data) >= (f.w*f.bits+7)/8; y++ {
		line := f.data[:min(stride, len(f.data))]
		f.data = f.data[len(line):]
		to := row(y)
		for x := range f.w {
			d := to[4*x:][:4:4]
			switch f.bits {
			case 16, 32:
				var v uint32
				if f.bits == 16 {
					v = uint32(binary.LittleEndian.Uint16(line[2*x:]))
				} else {
					v = binary.LittleEndian.Uint32(line[4*x:])
				}
				d[0], d[1], d[2], d[3] = part(v, 0), part(v, 1), part(v, 2), 255
				if f.hasMask {
					d[3] = part(v, 3)
					seen = seen || d[3] != 0
				}
			case 24:
				d[0], d[1], d[2], d[3] = line[3*x+2], line[3*x+1], line[3*x], 255
			default:
				k := x * f.bits
				c := f.color(int(line[k/8]) >> (8 - f.bits - k%8) & (1<<f.bits - 1))
				d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
			}
		}
		last = y
	}
	if f.hasMask && !seen { // files that say so and then have only zeros are meant to be seen
		for y := range last + 1 {
			for to := row(y); len(to) > 0; to = to[4:] {
				to[3] = 255
			}
		}
	}
}

// unpack reads the runs of the packed kinds. What they leave out
// stays black, and what is too long for its row isn't seen.
func (f *bmpFile) unpack(row func(int) []byte) {
	x, y, b := 0, 0, f.data
	set := func(c color.NRGBA) {
		if x < f.w {
			d := row(y)[4*x:][:4:4]
			d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
		}
		x++
	}
	for y < f.h && len(b) >= 2 {
		n, code := int(b[0]), int(b[1])
		if n == 0 {
			b = b[2:]
			switch code {
			case 0:
				x, y = 0, y+1
				continue
			case 1:
				return
			case 2:
				if len(b) < 2 {
					return
				}
				x, y, b = x+int(b[0]), y+int(b[1]), b[2:]
				continue
			}
			var long int // of the points that follow as they are
			switch f.packed {
			case bmpRLE24:
				long = 3 * code
			case bmpRLE4:
				long = (code + 1) / 2
			default:
				long = code
			}
			for i := range code {
				switch f.packed {
				case bmpRLE24:
					if 3*i+3 > len(b) {
						return
					}
					set(color.NRGBA{R: b[3*i+2], G: b[3*i+1], B: b[3*i], A: 255})
				case bmpRLE4:
					if i/2 >= len(b) {
						return
					}
					set(f.color(int(b[i/2]) >> (4 - i%2*4) & 15))
				default:
					if i >= len(b) {
						return
					}
					set(f.color(int(b[i])))
				}
			}
			b = b[min(len(b), long+long%2):]
			continue
		}
		c := [2]color.NRGBA{}
		switch f.packed {
		case bmpRLE24:
			if len(b) < 4 {
				return
			}
			c[0] = color.NRGBA{R: b[3], G: b[2], B: b[1], A: 255}
			c[1] = c[0]
			b = b[4:]
		case bmpRLE4:
			c[0], c[1] = f.color(code>>4), f.color(code&15)
			b = b[2:]
		default:
			c[0] = f.color(code)
			c[1] = c[0]
			b = b[2:]
		}
		for i := range min(n, max(0, f.w-x)) {
			set(c[i%2])
		}
	}
}
