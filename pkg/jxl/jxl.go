// Package jxl decodes JPEG XL pictures (ISO/IEC 18181), still ones and those
// that move.
package jxl

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"time"
)

const boxStart = "\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a"

func init() {
	for _, start := range []string{"\xff\x0a", boxStart} {
		image.RegisterFormat("jxl", start, decode, decodeConfig)
	}
}

func decode(r io.Reader) (image.Image, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	img, _, err := Decode(b)
	if err != nil {
		return nil, err
	}
	return img, nil
}

func decodeConfig(r io.Reader) (image.Config, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return image.Config{}, err
	}
	c, err := Read(b)
	return image.Config{ColorModel: color.NRGBAModel, Width: c.Width, Height: c.Height}, err
}

// Is reports whether b begins as a JPEG XL file does.
func Is(b []byte) bool {
	return len(b) >= 12 && (b[0] == 0xff && b[1] == 0x0a || string(b[:12]) == boxStart)
}

// Config is what a file says about its picture.
type Config struct {
	Width, Height int // as the file has it
	Turn          int // how to turn it, as in EXIF, 1 to 8
	Moves         bool
	Loops         int // 0 is without end
	Alpha         bool
	Gray          bool
	Bits          int
	Cut           bool   // Each and Decode: the file ends early, and its picture lacks something
	ICC           []byte // the profile of what Decode gives, or nil for sRGB
}

// Frame is one picture of a file.
type Frame struct {
	Image *image.NRGBA
	Time  time.Duration
}

// codestream takes the picture out of the boxes it can be in.
func codestream(b []byte) ([]byte, error) {
	if !Is(b) {
		return nil, errors.New("jxl: not a JPEG XL file")
	}
	if b[0] == 0xff {
		return b, nil
	}
	parts, last := map[uint32][]byte{}, false
	var out []byte
	for next := uint32(0); len(b) >= 8 && !last; {
		n, name, head := uint64(binary.BigEndian.Uint32(b)), string(b[4:8]), uint64(8)
		if n == 1 {
			if len(b) < 16 {
				break
			}
			n, head = binary.BigEndian.Uint64(b[8:]), 16
		}
		if n == 0 {
			n = uint64(len(b))
		}
		if n < head {
			return nil, errors.New("jxl: a box is too small")
		}
		n = min(n, uint64(len(b)))
		data := b[min(head, n):n]
		b = b[n:]
		switch name {
		case "jxlc":
			return data, nil
		case "jxlp":
			if len(data) < 4 {
				return nil, errors.New("jxl: a box is too small")
			}
			parts[binary.BigEndian.Uint32(data)] = data[4:]
			for {
				p, ok := parts[next]
				if !ok {
					if p, ok = parts[next|1<<31]; !ok {
						break
					}
					last = true
				}
				out = append(out, p...)
				next++
			}
		}
	}
	if len(out) == 0 {
		return nil, ErrShort
	}
	return out, nil
}

func open(b []byte) (d *decoder, rest []byte, err error) {
	defer caught(&err)
	if b, err = codestream(b); err != nil {
		return
	}
	r := newBits(b)
	d = &decoder{fileHeader: readFile(r)}
	check(d.width*d.height <= mostSamples, "the picture is too large")
	rest = b[r.at()/8:]
	if d.preview[0] > 0 {
		small := *d
		h := *d.fileHeader
		h.width, h.height = d.preview[0], d.preview[1]
		small.fileHeader = &h
		n, _, _ := small.next(rest)
		enough(n <= len(rest))
		rest = rest[n:]
	}
	return
}

func (d *decoder) config() Config {
	c := Config{Width: d.width, Height: d.height, Turn: d.orientation, Moves: d.animated, Loops: int(d.loops),
		Gray: d.colour.space == spaceGray, Bits: int(d.depth.bits)}
	if !d.xyb {
		c.ICC = d.icc
	}
	for _, e := range d.extra {
		c.Alpha = c.Alpha || e.kind == kindAlpha
	}
	return c
}

// Read says what is in a file without decoding the picture.
func Read(b []byte) (c Config, err error) {
	defer caught(&err)
	if b, err = codestream(b); err != nil {
		return
	}
	d := &decoder{fileHeader: readFile(newBits(b))}
	return d.config(), nil
}

// Decode decodes the first picture of a file.
func Decode(b []byte) (*image.NRGBA, Config, error) {
	var first *image.NRGBA
	c, err := Each(b, func(f Frame) bool {
		first = f.Image
		return false
	})
	if first == nil && err == nil {
		err = ErrShort
	}
	return first, c, err
}

// Each decodes the pictures of a file one after the other, until show returns
// false.
func Each(b []byte, show func(Frame) bool) (c Config, err error) {
	d, rest, err := open(b)
	if err != nil {
		return
	}
	c = d.config()
	defer caught(&err)
	shown := false
	defer func() {
		if e := recover(); e != nil {
			if f, ok := e.(failure); ok && f.err == ErrShort && !shown && !d.animated {
				if p := d.averages(); p != nil {
					c.Cut = true
					show(Frame{Image: d.picture(p)})
					return
				}
			}
			panic(e)
		}
	}()
	for {
		n, planes, h := d.next(rest)
		if planes != nil {
			c.Cut = c.Cut || n > len(rest)
			shown = true
			f := Frame{Image: d.picture(planes)}
			if d.animated {
				f.Time = time.Duration(float64(h.duration) * float64(d.ticks[1]) / float64(d.ticks[0]) * float64(time.Second))
			}
			if !show(f) {
				return
			}
		}
		if h.last {
			return
		}
		enough(n <= len(rest))
		rest = rest[n:]
	}
}

// picture makes 8 bits for each colour of planes.
func (d *decoder) picture(p []*plane) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, d.width, d.height))
	var row [4][]float32
	for i := range row {
		row[i] = make([]float32, d.width)
	}
	alpha, black := -1, -1
	for i, e := range d.extra {
		if e.kind == kindAlpha && alpha < 0 {
			alpha = i
		}
		if e.kind == kindBlack && black < 0 {
			black = i
		}
	}
	for y := range d.height {
		for c := range 3 {
			copy(row[c], p[c].row(y))
		}
		for i, e := range d.extra {
			if e.kind == kindSpot {
				for x, s := range p[3+i].row(y)[:d.width] {
					s *= e.spot[3]
					for c := range 3 {
						row[c][x] = s*e.spot[c] + (1-s)*row[c][x]
					}
				}
			}
		}
		if black >= 0 {
			for x, k := range p[3+black].row(y)[:d.width] {
				for c := range 3 {
					row[c][x] *= k
				}
			}
		}
		out := img.Pix[y*img.Stride:][:4*d.width]
		if alpha >= 0 {
			copy(row[3], p[3+alpha].row(y))
			// Chromium leaves gray as it is.
			if d.extra[alpha].associated && d.colour.space != spaceGray {
				for x, a := range row[3] {
					if a > 0 {
						for c := range 3 {
							row[c][x] /= a
						}
					}
				}
			}
		}
		d.output().show(d.intensity, [][]float32{row[0], row[1], row[2]})
		for x := range d.width {
			o := out[4*x:][:4]
			o[0], o[1], o[2], o[3] = byteOf(row[0][x]), byteOf(row[1][x]), byteOf(row[2][x]), 255
			if alpha >= 0 {
				o[3] = byteOf(row[3][x])
			}
		}
	}
	return img
}

func byteOf(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	return uint8(min(v, 1)*255 + 0.5)
}

// averages makes a picture from the frame of averages that is the finest so
// far, for a file that ends before there is more.
func (d *decoder) averages() []*plane {
	if !d.xyb || len(d.extra) > 0 {
		return nil
	}
	for i, p := range d.lf {
		if p == nil {
			continue
		}
		out := make([]*plane, 3)
		for c := range out {
			out[c] = p[c]
			for l := i; l >= 0; l-- {
				out[c] = enlarge(out[c], 8, d.up[2]).cut(ceilDiv(d.width, 1<<(3*l)), ceilDiv(d.height, 1<<(3*l)))
			}
		}
		d.fromXYB(out)
		return out
	}
	return nil
}
