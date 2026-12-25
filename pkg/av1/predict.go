package av1

import "godeep/pkg/vp9/soft"

// The ways to predict a block from the samples around it that are used here,
// by their numbers in the file.
const (
	predictDC      = 0
	predictV       = 1
	predictH       = 2
	predictSmooth  = 9
	predictSmoothV = 10
	predictSmoothH = 11
	predictPaeth   = 12
	predictLuma    = 13 // the chroma from the luma

	intraModes = 13
)

// smooth are the weights for blocks of 4, 8, 16, 32 and 64 samples.
var smooth = [5][]uint8{
	{255, 149, 85, 64},
	{255, 197, 146, 105, 73, 50, 37, 32},
	{255, 225, 196, 170, 145, 123, 102, 84, 68, 54, 43, 33, 26, 20, 17, 16},
	{255, 240, 225, 210, 196, 182, 169, 157, 145, 133, 122, 111, 101, 92, 83, 74, 66, 59, 52, 45, 39, 34, 29, 25, 21, 17, 14, 12, 10, 9, 8, 8},
	{255, 248, 240, 233, 225, 218, 210, 203, 196, 189, 182, 176, 169, 163, 156, 150, 144, 138, 133, 127, 121, 116, 111, 106, 101, 96, 91, 86, 82, 77, 73, 69,
		65, 61, 57, 54, 50, 47, 44, 41, 38, 35, 32, 29, 27, 25, 22, 20, 18, 16, 15, 13, 12, 10, 9, 8, 7, 6, 6, 5, 5, 4, 4, 4},
}

// edges are the samples around a block.
type edges struct {
	above, left       [64]uint8
	corner            uint8
	hasAbove, hasLeft bool
}

// collect takes the edges of the block of n samples at (x, y) from a plane that
// has samples until (wide, high).
func (c *coder) collect(p []uint8, stride, x, y, n, wide, high int, hasAbove, hasLeft bool) {
	e := &c.edges
	e.hasAbove, e.hasLeft = hasAbove, hasLeft
	at := y*stride + x
	above, left := e.above[:n], e.left[:n]
	if hasAbove {
		k := copy(above, p[at-stride:][:min(n, wide-x)])
		for ; k < n; k++ {
			above[k] = above[k-1]
		}
	}
	if hasLeft {
		for i := range left {
			left[i] = p[at-1+min(i, high-1-y)*stride]
		}
	}
	fill := func(to []uint8, v uint8) {
		for i := range to {
			to[i] = v
		}
	}
	switch {
	case hasAbove && hasLeft:
		e.corner = p[at-stride-1]
	case hasAbove:
		e.corner = above[0]
		fill(left, above[0])
	case hasLeft:
		e.corner = left[0]
		fill(above, left[0])
	default:
		e.corner = 128
		fill(above, 127)
		fill(left, 129)
	}
}

// predict writes the block of 4<<tx samples.
func (e *edges) predict(mode, tx int, dst []uint8, stride int) {
	n := 4 << tx
	above, left := e.above[:n], e.left[:n]
	weights := smooth[tx][:n]
	switch mode {
	case predictDC:
		v := e.mean(tx)
		for y := range n {
			row := dst[y*stride:][:n]
			for x := range row {
				row[x] = v
			}
		}
	case predictV:
		for y := range n {
			copy(dst[y*stride:][:n], above)
		}
	case predictH:
		for y := range n {
			row, v := dst[y*stride:][:n], left[y]
			for x := range row {
				row[x] = v
			}
		}
	case predictSmooth:
		right, bottom := uint32(above[n-1]), uint32(left[n-1])
		for y := range n {
			row, l, w := dst[y*stride:][:n], uint32(left[y]), uint32(weights[y])
			more := (256-w)*bottom + 256
			for x, a := range above {
				v := uint32(weights[x])
				row[x] = uint8((w*uint32(a) + more + v*l + (256-v)*right) >> 9)
			}
		}
	case predictSmoothV:
		bottom := uint32(left[n-1])
		for y := range n {
			row, w := dst[y*stride:][:n], uint32(weights[y])
			for x, a := range above {
				row[x] = uint8((w*uint32(a) + (256-w)*bottom + 128) >> 8)
			}
		}
	case predictSmoothH:
		right := uint32(above[n-1])
		for y := range n {
			row, l := dst[y*stride:][:n], uint32(left[y])
			for x, w := range weights {
				row[x] = uint8((uint32(w)*l + (256-uint32(w))*right + 128) >> 8)
			}
		}
	case predictPaeth:
		corner := int(e.corner)
		for y := range n {
			row, l := dst[y*stride:][:n], int(left[y])
			for x, a := range above {
				// The distances of what a plane would have there.
				fromLeft, fromAbove := int(a)-corner, l-corner
				both := fromLeft + fromAbove
				fromLeft, fromAbove, both = max(fromLeft, -fromLeft), max(fromAbove, -fromAbove), max(both, -both)
				switch {
				case fromLeft <= fromAbove && fromLeft <= both:
					row[x] = uint8(l)
				case fromAbove <= both:
					row[x] = a
				default:
					row[x] = e.corner
				}
			}
		}
	}
}

func (e *edges) mean(tx int) uint8 {
	n := 4 << tx
	sum, count := uint32(0), uint32(0)
	add := func(side []uint8) {
		for _, v := range side {
			sum += uint32(v)
		}
		count += uint32(n)
	}
	if e.hasAbove {
		add(e.above[:n])
	}
	if e.hasLeft {
		add(e.left[:n])
	}
	if count == 0 {
		return 128
	}
	return uint8((sum + count/2) / count)
}

// shape leaves in c.luma how the luma at (x, y) differs from its mean, in
// eighths, for a chroma block of 4<<tx samples there.
func (c *coder) shape(tx, x, y int) {
	e := c.e
	n := 4 << tx
	p, stride := e.pic.p[0][y*e.pic.stride[0]+x:], e.pic.stride[0]
	sum := int32(0)
	for i := range n {
		row := c.luma[i*n:][:n]
		if e.pic.subX != 0 {
			a, b := p[2*i*stride:][:2*n], p[(2*i+1)*stride:][:2*n]
			for j := range row {
				v := int32(a[2*j]) + int32(a[2*j+1]) + int32(b[2*j]) + int32(b[2*j+1])
				row[j] = int16(v * 2)
				sum += v * 2
			}
			continue
		}
		for j, v := range p[i*stride:][:n] {
			row[j] = int16(v) * 8
			sum += int32(v) * 8
		}
	}
	mean := int16((sum + int32(n*n/2)) >> (2*tx + 4))
	for i := range c.luma[:n*n] {
		c.luma[i] -= mean
	}
}

// fromLuma predicts a chroma block from c.luma.
func (c *coder) fromLuma(tx, alpha int, dst []uint8, stride int) {
	n := 4 << tx
	mean := int32(c.edges.mean(tx))
	for y := range n {
		row := dst[y*stride:][:n]
		for x, v := range c.luma[y*n:][:n] {
			d := int32(alpha) * int32(v)
			if d < 0 {
				d = -((32 - d) >> 6)
			} else {
				d = (d + 32) >> 6
			}
			row[x] = uint8(clip(mean+d, 0, 255))
		}
	}
}

// kernels are the filters for sixteenths of a sample, halved: for blocks wider
// than four samples, and for others.
var kernels = [2][16][8]int32{
	{{0, 0, 0, 64}, {0, 1, -3, 63, 4, -1}, {0, 1, -5, 61, 9, -2}, {0, 1, -6, 58, 14, -4, 1}, {0, 1, -7, 55, 19, -5, 1}, {0, 1, -7, 51, 24, -6, 1},
		{0, 1, -8, 47, 29, -6, 1}, {0, 1, -7, 42, 33, -6, 1}, {0, 1, -7, 38, 38, -7, 1}, {0, 1, -6, 33, 42, -7, 1}, {0, 1, -6, 29, 47, -8, 1},
		{0, 1, -6, 24, 51, -7, 1}, {0, 1, -5, 19, 55, -7, 1}, {0, 1, -4, 14, 58, -6, 1}, {0, 0, -2, 9, 61, -5, 1}, {0, 0, -1, 4, 63, -3, 1}},
	{{0, 0, 0, 64}, {0, 0, -2, 63, 4, -1}, {0, 0, -4, 61, 9, -2}, {0, 0, -5, 58, 14, -3}, {0, 0, -6, 55, 19, -4}, {0, 0, -6, 51, 24, -5}, {0, 0, -7, 47, 29, -5}, {0, 0, -6, 42, 33, -5},
		{0, 0, -6, 38, 38, -6}, {0, 0, -5, 33, 42, -6}, {0, 0, -5, 29, 47, -7}, {0, 0, -5, 24, 51, -6}, {0, 0, -4, 19, 55, -6}, {0, 0, -3, 14, 58, -5}, {0, 0, -2, 9, 61, -4}, {0, 0, -1, 4, 63, -2}},
}

// inter writes the block of n samples at (x, y) of plane, from those v away in
// the reference.
func (c *coder) inter(plane, x, y, n int, v vector) {
	e := c.e
	ref := e.ref
	fx, fy := int(v.x)*2, int(v.y)*2 // in sixteenths
	if plane > 0 && ref.subX != 0 {
		fx, fy = fx/2, fy/2
	}
	dst, stride := e.pic.p[plane][y*e.pic.stride[plane]+x:], e.pic.stride[plane]
	x, y = x+fx>>4, y+fy>>4
	fx, fy = fx&15, fy&15
	src, step, at := ref.p[plane], ref.stride[plane], y*ref.stride[plane]+x
	if w, h := ref.w[plane], ref.h[plane]; x < 3 || y < 3 || x+n+4 > w || y+n+4 > h {
		// The samples at the edges go on beyond them.
		step = 72
		for i := range n + 7 {
			from := ref.p[plane][min(max(y-3+i, 0), h-1)*ref.stride[plane]:][:w]
			row := c.around[i*step:][:n+7]
			if x >= 3 && x+n+4 <= w {
				copy(row, from[x-3:])
				continue
			}
			for j := range row {
				row[j] = from[min(max(x-3+j, 0), w-1)]
			}
		}
		src, at = c.around[:], 3*step+3
	}
	kind := b2i(n <= 4)
	kx, ky := &kernels[kind][fx], &kernels[kind][fy]
	switch {
	case fx == 0 && fy == 0:
		for i := range n {
			copy(dst[i*stride:][:n], src[at+i*step:][:n])
		}
	case fy == 0:
		for i := range n {
			across(dst[i*stride:][:n], src[at+i*step-3:][:n+7], kx)
		}
	case fx == 0:
		for i := range n {
			row := dst[i*stride:][:n]
			from := at + (i-3)*step
			s1, s2, s3, s4 := src[from+step:][:n], src[from+2*step:][:n], src[from+3*step:][:n], src[from+4*step:][:n]
			s5, s6 := src[from+5*step:][:n], src[from+6*step:][:n]
			for j := range row {
				sum := ky[1]*int32(s1[j]) + ky[2]*int32(s2[j]) + ky[3]*int32(s3[j]) + ky[4]*int32(s4[j]) + ky[5]*int32(s5[j]) + ky[6]*int32(s6[j])
				row[j] = uint8(clip((sum+32)>>6, 0, 255))
			}
		}
	default:
		for i := range n + 7 {
			s := src[at+(i-3)*step-3:][:n+7]
			to := c.half[i*64:][:n]
			for j := range to {
				s := s[j:][:7]
				to[j] = (kx[1]*int32(s[1]) + kx[2]*int32(s[2]) + kx[3]*int32(s[3]) + kx[4]*int32(s[4]) + kx[5]*int32(s[5]) + kx[6]*int32(s[6]) + 2) >> 2
			}
		}
		for i := range n {
			row := dst[i*stride:][:n]
			h := c.half[i*64:]
			s1, s2, s3, s4, s5, s6 := h[64:][:n], h[128:][:n], h[192:][:n], h[256:][:n], h[320:][:n], h[384:][:n]
			for j := range row {
				sum := ky[1]*s1[j] + ky[2]*s2[j] + ky[3]*s3[j] + ky[4]*s4[j] + ky[5]*s5[j] + ky[6]*s6[j]
				row[j] = uint8(clip((sum+512)>>10, 0, 255))
			}
		}
	}
}

func across(row, s []uint8, k *[8]int32) {
	for j := range row {
		s := s[j:][:7]
		sum := k[1]*int32(s[1]) + k[2]*int32(s[2]) + k[3]*int32(s[3]) + k[4]*int32(s[4]) + k[5]*int32(s[5]) + k[6]*int32(s[6])
		row[j] = uint8(clip((sum+34)>>6, 0, 255))
	}
}

func difference(a []uint8, as int, b []uint8, bs, w, h int) int {
	return soft.Difference(a, as, b, bs, w, h)
}
