package pic

import (
	"bytes"
	"compress/lzw"
	"image"
	"image/color"
	"io"
)

// partOfGIF is the first picture of a GIF that ends too early, as far as it
// goes; the rest is clear, as in Chromium. It is nil if the file has none.
// Many sites use such files, of 1 pixel and without any data, as a spacer.
func partOfGIF(b []byte) image.Image {
	if len(b) < 13 {
		return nil
	}
	word := func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
	w, h, flags := word(b[6:]), word(b[8:]), b[10]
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
	colors, clear := table(flags), -1
	// blocks takes blocks of data until an empty one or the end.
	blocks := func() (data []byte) {
		for len(b) > 0 {
			n := int(b[0])
			b = b[1:]
			if n == 0 {
				break
			}
			n = min(n, len(b))
			data, b = append(data, b[:n]...), b[n:]
		}
		return data
	}
	for len(b) > 1 && b[0] == 0x21 {
		kind := b[1]
		b = b[2:]
		if d := blocks(); kind == 0xf9 && len(d) >= 4 && d[0]&1 != 0 {
			clear = int(d[3])
		}
	}
	if len(b) < 10 || b[0] != 0x2c {
		return nil
	}
	at := image.Rect(0, 0, word(b[5:]), word(b[7:])).Add(image.Pt(word(b[1:]), word(b[3:])))
	flags = b[9]
	b = b[10:]
	if own := table(flags); len(own) > 0 {
		colors = own
	}
	if w == 0 || h == 0 {
		w, h = at.Max.X, at.Max.Y
	}
	if w <= 0 || h <= 0 || w*h > 1<<26 || at.Dx()*at.Dy() > 1<<26 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if len(b) == 0 || b[0] < 2 || b[0] > 8 {
		return img
	}
	bits := int(b[0])
	b = b[1:]
	points := make([]byte, at.Dx()*at.Dy())
	r := lzw.NewReader(bytes.NewReader(blocks()), lzw.LSB, bits)
	n, _ := io.ReadFull(r, points)
	_ = r.Close()
	rows := make([]int, 0, at.Dy()) // in the order in which they come
	for _, pass := range [][2]int{{0, 8}, {4, 8}, {2, 4}, {1, 2}} {
		if flags&0x40 == 0 {
			pass = [2]int{0, 1}
		}
		for y := pass[0]; y < at.Dy() && len(rows) < at.Dy(); y += pass[1] {
			rows = append(rows, y)
		}
	}
	for i, c := range points[:n] {
		if k := int(c) * 3; int(c) != clear && k+3 <= len(colors) {
			img.SetNRGBA(at.Min.X+i%at.Dx(), at.Min.Y+rows[i/at.Dx()], color.NRGBA{R: colors[k], G: colors[k+1], B: colors[k+2], A: 255})
		}
	}
	return img
}
