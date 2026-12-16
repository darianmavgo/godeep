package dcp

import "image"

// The picture the HDMI port shows until the desktop uses it: eight color
// bars over a gray ramp, a white line around the edge (a cropped or scaled
// picture loses it) and a white box that moves with every frame. Pixels are
// 0xXXRRGGBB, little-endian.

var cardBars = [8]uint32{0xc0c0c0, 0xc0c000, 0x00c0c0, 0x00c000, 0xc000c0, 0xc00000, 0x0000c0, 0x202020}

// cardPixel is the card at x, y, without the box.
func cardPixel(x, y, w, h int) uint32 {
	switch {
	case x == 0 || y == 0 || x == w-1 || y == h-1:
		return 0xffffff
	case y < h*3/4:
		return cardBars[x*8/w]
	}
	g := uint32(x * 255 / (w - 1))
	return g<<16 | g<<8 | g
}

func testCard(b []byte, w, h, stride int) {
	cardRows(b, w, h, stride, image.Rect(0, 0, w, h))
}

// cardRows draws the part of the card inside r.
func cardRows(b []byte, w, h, stride int, r image.Rectangle) {
	r = r.Intersect(image.Rect(0, 0, w, h))
	if r.Empty() {
		return
	}
	// Rows differ only at the edges and where the bars end: make each kind
	// once in ordinary memory (the buffer's is slow to read).
	row := make([]byte, 4*r.Dx())
	kind := func(y int) int {
		switch {
		case y == 0 || y == h-1:
			return 0
		case y < h*3/4:
			return 1
		}
		return 2
	}
	last := -1
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if k := kind(y); k != last {
			for x := r.Min.X; x < r.Max.X; x++ {
				le.PutUint32(row[4*(x-r.Min.X):], cardPixel(x, y, w, h))
			}
			last = k
		}
		copy(b[y*stride+4*r.Min.X:], row)
	}
}

func fill(b []byte, stride int, r image.Rectangle, c uint32) {
	row := make([]byte, 4*r.Dx())
	for i := 0; i < len(row); i += 4 {
		le.PutUint32(row[i:], c)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(b[y*stride+4*r.Min.X:], row)
	}
}

// boxAt is the box in frame n: it crosses the picture's width, then starts
// over.
func boxAt(n, w, h int) image.Rectangle {
	side := h / 12
	x := n * 8 % (w - side)
	return image.Rect(x, h/2-side/2, x+side, h/2-side/2+side)
}
