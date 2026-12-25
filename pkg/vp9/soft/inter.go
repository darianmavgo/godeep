package soft

import "encoding/binary"

// Prediction from other pictures (8.5.2).

type sample interface{ uint8 | uint16 }

type kernel = [8]int16

// Four samples of 16 bits are in a word.
const (
	lanes  = 0x0001000100010001
	low    = 0x00ff * lanes
	bias   = (128<<7 + 64) * lanes // keeps sums positive, and rounds
	nine   = 0x01ff * lanes
	less   = (0x8000 - 128) * lanes
	high   = 0x7fff * lanes
	beyond = (0x8000 - 256) * lanes
)

// settle makes samples of four sums of bias and products.
func settle(v uint64) uint64 {
	v = v>>7&nine + less
	v &= v >> 15 & lanes * 0xffff & high // below 0 it is 0
	return (v | (v+beyond)>>15&lanes*0xff) & low
}

// filterBytes filters w x h samples of src into dst, w up to a multiple of
// 8 unless it is 4. A result comes from 8 samples, step apart, the first at
// its own place in src. With avg it is averaged with what dst has.
func filterBytes(dst []uint8, ds int, src []uint8, ss, step int, k *kernel, w, h int, avg bool) {
	k0, k1, k2, k3 := uint64(k[0]), uint64(k[1]), uint64(k[2]), uint64(k[3])
	k4, k5, k6, k7 := uint64(k[4]), uint64(k[5]), uint64(k[6]), uint64(k[7])
	for y := 0; y < h; y++ {
		out := dst[y*ds:][:(w+7)&^7]
		s0 := src[y*ss:]
		s1 := s0[step:]
		s2 := s1[step:]
		s3 := s2[step:]
		s4 := s3[step:]
		s5 := s4[step:]
		s6 := s5[step:]
		s7 := s6[step:]
		for x := 0; x < w; x += 8 {
			v := binary.LittleEndian.Uint64(s0[x:])
			a, b := bias+v&low*k0, bias+v>>8&low*k0
			v = binary.LittleEndian.Uint64(s1[x:])
			a, b = a+v&low*k1, b+v>>8&low*k1
			v = binary.LittleEndian.Uint64(s2[x:])
			a, b = a+v&low*k2, b+v>>8&low*k2
			v = binary.LittleEndian.Uint64(s3[x:])
			a, b = a+v&low*k3, b+v>>8&low*k3
			v = binary.LittleEndian.Uint64(s4[x:])
			a, b = a+v&low*k4, b+v>>8&low*k4
			v = binary.LittleEndian.Uint64(s5[x:])
			a, b = a+v&low*k5, b+v>>8&low*k5
			v = binary.LittleEndian.Uint64(s6[x:])
			a, b = a+v&low*k6, b+v>>8&low*k6
			v = binary.LittleEndian.Uint64(s7[x:])
			a, b = a+v&low*k7, b+v>>8&low*k7
			put(out[x:], settle(a)|settle(b)<<8, w-x, avg)
		}
	}
}

func put(out []uint8, v uint64, n int, avg bool) {
	if n >= 8 {
		if avg {
			v = mean(v, binary.LittleEndian.Uint64(out))
		}
		binary.LittleEndian.PutUint64(out, v)
		return
	}
	if avg {
		v = mean(v, uint64(binary.LittleEndian.Uint32(out)))
	}
	binary.LittleEndian.PutUint32(out, uint32(v))
}

// mean is the mean of 8 samples and 8 others, rounded up.
func mean(a, b uint64) uint64 { return a | b - (a^b)>>1&0x7f7f7f7f7f7f7f7f }

func copyBytes(dst []uint8, ds int, src []uint8, ss, w, h int, avg bool) {
	for y := 0; y < h; y++ {
		if !avg {
			copy(dst[y*ds:][:w], src[y*ss:])
			continue
		}
		out, in := dst[y*ds:], src[y*ss:]
		for x := 0; x < w; x += 8 {
			put(out[x:], binary.LittleEndian.Uint64(in[x:]), w-x, true)
		}
	}
}

func filterWords(top int32) func(dst []uint16, ds int, src []uint16, ss, step int, k *kernel, w, h int, avg bool) {
	return func(dst []uint16, ds int, src []uint16, ss, step int, k *kernel, w, h int, avg bool) {
		k0, k1, k2, k3 := int32(k[0]), int32(k[1]), int32(k[2]), int32(k[3])
		k4, k5, k6, k7 := int32(k[4]), int32(k[5]), int32(k[6]), int32(k[7])
		for y := 0; y < h; y++ {
			out := dst[y*ds:][:w]
			s0 := src[y*ss:][:w+7*step]
			s1, s2, s3 := s0[step:][:w], s0[2*step:][:w], s0[3*step:][:w]
			s4, s5, s6, s7 := s0[4*step:][:w], s0[5*step:][:w], s0[6*step:][:w], s0[7*step:][:w]
			for x := range out {
				v := int32(s0[x])*k0 + int32(s1[x])*k1 + int32(s2[x])*k2 + int32(s3[x])*k3 +
					int32(s4[x])*k4 + int32(s5[x])*k5 + int32(s6[x])*k6 + int32(s7[x])*k7
				r := clip[uint16]((v+64)>>7, top)
				if avg {
					r = uint16((uint32(out[x]) + uint32(r) + 1) >> 1)
				}
				out[x] = r
			}
		}
	}
}

func copyWords(dst []uint16, ds int, src []uint16, ss, w, h int, avg bool) {
	for y := 0; y < h; y++ {
		out, in := dst[y*ds:][:w], src[y*ss:][:w]
		if !avg {
			copy(out, in)
			continue
		}
		for x, v := range in {
			out[x] = uint16((uint32(out[x]) + uint32(v) + 1) >> 1)
		}
	}
}

// around is for the samples a block needs of a picture that ends within
// them, or that is scaled.
const (
	aroundStride = 160
	aroundRows   = 144
)

// surround copies w x h samples from (x, y) of a plane, as if its edges
// went on.
func surround[T sample](to []T, p []T, stride, width, height, x, y, w, h int) {
	x0 := min(max(-x, 0), w)               // before the left edge
	x1 := max(min(width-x, w), min(x0, w)) // from here after the right one
	for i := 0; i < h; i++ {
		row := p[min(max(y+i, 0), height-1)*stride:][:width]
		out := to[i*aroundStride:][:w]
		for j := range out[:x0] {
			out[j] = row[0]
		}
		if x1 > x0 {
			copy(out[x0:x1], row[x+x0:])
		}
		for j := x1; j < w; j++ {
			out[j] = row[width-1]
		}
	}
}

// scale is how a reference picture's size compares with the picture's
// (8.5.2.3).
type scale struct {
	on           bool
	x, y         int // 1<<14 is the same size
	stepX, stepY int // in 16ths of a sample
}

func scaleOf(refW, refH, w, h int) scale {
	s := scale{x: refW << 14 / w, y: refH << 14 / h}
	s.on = refW != w || refH != h
	s.stepX, s.stepY = 16*s.x>>14, 16*s.y>>14
	return s
}

// interBlock predicts the w x h samples at (x, y) of a plane, of which
// only those in the picture are needed, from a reference.
func (t *tile[T]) interBlock(plane int, ref int, x, y, w, h int, m vector, k *[16]kernel, avg bool) {
	e := t.e
	pic, from := e.pic, e.refs[ref]
	ds := pic.stride[plane]
	dst := pic.p[plane][y*ds+x:]
	src, ss := from.p[plane], from.stride[plane]
	width, height := from.w[plane], from.h[plane]
	w, h = min(w, e.wide[plane]-x), min(h, e.high[plane]-y)

	mx, my := int(m.x)<<(1-e.subX[plane]), int(m.y)<<(1-e.subY[plane])
	x0, y0 := x+mx>>4, y+my>>4
	mx, my = mx&15, my&15
	base := y0*ss + x0
	if x0 < 3 || y0 < 3 || x0+w+4 > width || y0+h+4 > height {
		surround(t.around[:], src, ss, width, height, x0-3, y0-3, w+7, h+7)
		src, ss, base = t.around[:], aroundStride, 3*aroundStride+3
	}
	switch {
	case mx|my == 0:
		e.copy(dst, ds, src[base:], ss, w, h, avg)
	case my == 0:
		e.filter(dst, ds, src[base-3:], ss, 1, &k[mx], w, h, avg)
	case mx == 0:
		e.filter(dst, ds, src[base-3*ss:], ss, ss, &k[my], w, h, avg)
	default:
		e.filter(t.middle[:], 64, src[base-3*ss-3:], ss, 1, &k[mx], w, h+7, false)
		e.filter(dst, ds, t.middle[:], 64, 64, &k[my], w, h, avg)
	}
}

// scaledBlock is interBlock for a reference of another size. (bx, by) is
// where the block (bw x bh) begins that has these samples.
func (t *tile[T]) scaledBlock(plane int, ref int, bx, by, bw, bh, x, y, w, h int, m vector, k *[16]kernel, avg bool) {
	e := t.e
	s := &e.scales[ref]
	pic, from := e.pic, e.refs[ref]
	ds := pic.stride[plane]
	dst := pic.p[plane][(by+y)*ds+bx+x:]
	sx, sy := e.subX[plane], e.subY[plane]

	// The vector is limited to where all samples are the edge's.
	mx, my := int(m.x)<<(1-sx), int(m.y)<<(1-sy)
	right, below := e.miCols*8>>sx-bx-bw, e.miRows*8>>sy-by-bh
	mx = min(max(mx, (-bx-4-bw)*16), (right+4+bw)*16-16)
	my = min(max(my, (-by-4-bh)*16), (below+4+bh)*16-16)

	times := func(v, by int) int { return v * by >> 14 }
	x0, y0 := times(bx+x, s.x), times(by+y, s.y)
	// The fraction is taken of the place in luma samples, whatever the plane.
	mx = times(mx, s.x) + times((bx<<sx+x)*16, s.x)&15
	my = times(my, s.y) + times((by<<sy+y)*16, s.y)&15
	x0, y0 = x0+mx>>4, y0+my>>4
	mx, my = mx&15, my&15

	w, h = min(w, e.wide[plane]-bx-x), min(h, e.high[plane]-by-y)
	cols, rows := (mx+(w-1)*s.stepX)>>4+8, (my+(h-1)*s.stepY)>>4+8
	surround(t.around[:], from.p[plane], from.stride[plane], from.w[plane], from.h[plane], x0-3, y0-3, cols, rows)
	for i := 0; i < rows; i++ {
		in, out := t.around[i*aroundStride:], t.middle[i*64:][:w]
		at := mx
		for j := range out {
			out[j] = tap(in[at>>4:], 1, &k[at&15], t.top)
			at += s.stepX
		}
	}
	for i := 0; i < h; i++ {
		at := my + i*s.stepY
		in, out := t.middle[at>>4*64:], dst[i*ds:][:w]
		for j := range out {
			v := tap(in[j:], 64, &k[at&15], t.top)
			if avg {
				v = T((uint32(out[j]) + uint32(v) + 1) >> 1)
			}
			out[j] = v
		}
	}
}

func tap[T sample](in []T, step int, k *kernel, top int32) T {
	v := int32(64)
	for i, c := range k {
		v += int32(in[i*step]) * int32(c)
	}
	return clip[T](v>>7, top)
}
