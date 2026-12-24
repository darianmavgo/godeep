package pic

import (
	"bytes"
	"compress/lzw"
	"image"
	"image/color"
	"io"
	"time"
)

// gifPart is what a GIF file has for one of its pictures.
type gifPart struct {
	at     image.Rectangle
	colors []byte
	clear  int // the color that lets through what is under it, or -1
	rows   bool
	bits   int
	data   []byte // in blocks
	drop   uint8
	delay  time.Duration
	ends   bool // its data does, and not the file in the middle of it
}

const once = -2

// readGIF takes a GIF file apart, up to where it is damaged or cut off. The
// size is that of the screen, or of the first picture if that is larger, as in
// Chromium. repeat is once if the file doesn't say anything about that.
func readGIF(b []byte) (size image.Point, repeat int, parts []gifPart) {
	repeat = once
	if len(b) < 13 {
		return size, repeat, nil
	}
	word := func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
	size = image.Pt(word(b[6:]), word(b[8:]))
	flags := b[10]
	b = b[13:]
	table := func(flags byte) []byte {
		n := 0
		if flags&0x80 != 0 {
			n = min(3<<(flags&7+1), len(b))
		}
		t := b[:n]
		b = b[n:]
		return t
	}
	// blocks skips blocks of data to behind an empty one or to the end.
	blocks := func() (data []byte, ends bool) {
		all := b
		for len(b) > 0 {
			n := int(b[0])
			if b = b[1:]; n == 0 {
				return all[:len(all)-len(b)], true
			}
			b = b[min(n, len(b)):]
		}
		return all, false
	}
	colors := table(flags)
	next := gifPart{clear: -1}
	for len(b) > 1 && len(parts) < mostParts {
		switch b[0] {
		case 0x21:
			kind := b[1]
			b = b[2:]
			d, _ := blocks()
			switch {
			case kind == 0xf9 && len(d) >= 5 && d[0] >= 4:
				next.clear = -1
				if d[1]&1 != 0 {
					next.clear = int(d[4])
				}
				next.delay = time.Duration(word(d[2:])) * 10 * time.Millisecond
				switch d[1] >> 2 & 7 {
				case 2:
					next.drop = dropClear
				case 3, 4:
					next.drop = dropBack
				default:
					next.drop = dropNone
				}
			case kind == 0xff && len(d) >= 16 && d[0] == 11 && (string(d[1:12]) == "NETSCAPE2.0" || string(d[1:12]) == "ANIMEXTS1.0") && d[12] == 3 && d[13] == 1:
				if repeat = word(d[14:]); repeat == 0 {
					repeat = Forever
				}
			}
		case 0x2c:
			if len(b) < 10 {
				return size, repeat, parts
			}
			p := next
			next = gifPart{clear: -1}
			p.at = image.Rect(0, 0, word(b[5:]), word(b[7:])).Add(image.Pt(word(b[1:]), word(b[3:])))
			flags := b[9]
			b = b[10:]
			p.rows, p.colors = flags&0x40 != 0, colors
			if own := table(flags); len(own) > 0 {
				p.colors = own
			}
			if len(b) > 0 {
				p.bits = int(b[0])
				b = b[1:]
				p.data, p.ends = blocks()
			}
			if len(parts) == 0 {
				size = image.Pt(max(size.X, p.at.Max.X), max(size.Y, p.at.Max.Y))
			}
			parts = append(parts, p)
		default: // 0x3b is the end
			return size, repeat, parts
		}
	}
	return size, repeat, parts
}

// picture decodes p as far as its data goes; the rest is clear.
func (p *gifPart) picture() (image.Image, error) {
	w, h := p.at.Dx(), p.at.Dy()
	if w*h > mostPixels {
		return nil, errMoving
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w == 0 || h == 0 || p.bits < 2 || p.bits > 8 {
		return img, nil
	}
	data := make([]byte, 0, len(p.data))
	for b := p.data; len(b) > 0; {
		n := min(int(b[0]), len(b)-1)
		data, b = append(data, b[1:1+n]...), b[1+n:]
	}
	points := make([]byte, w*h)
	r := lzw.NewReader(bytes.NewReader(data), lzw.LSB, p.bits)
	n, _ := io.ReadFull(r, points)
	_ = r.Close()
	var colors [256]color.NRGBA
	for i := range colors {
		if k := 3 * i; i != p.clear && k+3 <= len(p.colors) {
			colors[i] = color.NRGBA{R: p.colors[k], G: p.colors[k+1], B: p.colors[k+2], A: 255}
		}
	}
	row := 0 // of the data
	for _, pass := range [][2]int{{0, 8}, {4, 8}, {2, 4}, {1, 2}} {
		if !p.rows {
			pass = [2]int{0, 1}
		}
		for y := pass[0]; y < h && row*w < n; y += pass[1] {
			to := img.Pix[y*img.Stride:]
			for x, v := range points[row*w : min(n, (row+1)*w)] {
				c, d := colors[v], to[4*x:][:4:4]
				d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
			}
			row++
		}
	}
	return img, nil
}

// movingGIF finds the pictures of a GIF.
func movingGIF(b []byte) *Moving {
	size, repeat, parts := readGIF(b)
	if repeat == once {
		repeat = 0
	}
	return gifOf(size, repeat, parts)
}

func gifOf(size image.Point, repeat int, parts []gifPart) *Moving {
	m := &Moving{Size: size, Repeat: repeat}
	for i := range parts {
		p := &parts[i]
		m.add(part{at: p.at, over: p.clear >= 0 || p.at.Dx()*p.at.Dy() > 0 && !p.ends, drop: p.drop, decode: p.picture}, p.delay)
	}
	return m
}

// PartOfGIF finds the pictures of a GIF of which only the beginning is there:
// those that are complete. loops is whether the file says how often it plays.
// It is nil as long as there is no picture.
func PartOfGIF(b []byte, all bool) (m *Moving, loops bool) {
	if !bytes.HasPrefix(b, []byte("GIF8")) {
		return nil, false
	}
	size, repeat, parts := readGIF(b)
	if n := len(parts); n > 0 && !all && !parts[n-1].ends {
		parts = parts[:n-1]
	}
	if len(parts) == 0 || !fits(size) {
		return nil, false
	}
	if loops = repeat != once; !loops {
		repeat = 0
	}
	return gifOf(size, repeat, parts), loops
}

// firstOfGIF is the first picture of a GIF in the place where it belongs, as
// far as its data goes. It is nil if the file has none. Many sites use files of
// 1 pixel without any data as a spacer.
func firstOfGIF(b []byte) image.Image {
	size, _, parts := readGIF(b)
	if len(parts) == 0 || !fits(size) {
		return nil
	}
	m := &Moving{Size: size}
	m.add(part{at: parts[0].at, over: true, decode: parts[0].picture}, 0)
	return m.Player().Show(0)
}
