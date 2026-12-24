package soft

// The inverse transforms (8.7). A pass reads rows and writes columns, so
// that both passes read what lies together.

func round14(v int) int { return (v + 1<<13) >> 14 }

// turn rotates (a, b): the two halves of a butterfly.
func turn(a, b int32, cos, sin int) (int32, int32) {
	x, y := int(a), int(b)
	return int32(round14(x*cos - y*sin)), int32(round14(x*sin + y*cos))
}

const c16 = 11585 // cos(pi/4) * 2^14

func half(a, b int32) (sum, diff int32) {
	x, y := int(a), int(b)
	return int32(round14((x + y) * c16)), int32(round14((x - y) * c16))
}

func dct4(a, b, c, d int32) (int32, int32, int32, int32) {
	s, t := half(a, c)
	u, v := turn(b, d, 6270, 15137)
	return s + v, t + u, t - u, s - v
}

func dct8(in, out *[8]int32) {
	a, b, c, d := dct4(in[0], in[2], in[4], in[6])
	e, h := turn(in[1], in[7], 3196, 16069)
	f, g := turn(in[5], in[3], 13623, 9102)
	e, f = e+f, e-f
	h, g = h+g, h-g
	g, f = half(g, f)
	out[0], out[7] = a+h, a-h
	out[1], out[6] = b+g, b-g
	out[2], out[5] = c+f, c-f
	out[3], out[4] = d+e, d-e
}

func dct16(in, out *[16]int32) {
	var even [8]int32
	dct8(&[8]int32{in[0], in[2], in[4], in[6], in[8], in[10], in[12], in[14]}, &even)
	a, h := turn(in[1], in[15], 1606, 16305)
	b, g := turn(in[9], in[7], 12665, 10394)
	c, f := turn(in[5], in[11], 7723, 14449)
	d, e := turn(in[13], in[3], 15679, 4756)
	a, b = a+b, a-b
	d, c = d+c, d-c
	e, f = e+f, e-f
	h, g = h+g, h-g
	b, g = turn(g, b, 6270, 15137)
	c, f = turn(-c, f, 6270, 15137)
	a, d = a+d, a-d
	b, c = b+c, b-c
	h, e = h+e, h-e
	g, f = g+f, g-f
	f, c = half(f, c)
	e, d = half(e, d)
	for i, v := range [8]int32{h, g, f, e, d, c, b, a} {
		out[i], out[15-i] = even[i]+v, even[i]-v
	}
}

func dct32(in, out *[32]int32) {
	var head, even [16]int32
	for i := range head {
		head[i] = in[2*i]
	}
	dct16(&head, &even)
	var o [16]int32
	o[0], o[15] = turn(in[1], in[31], 804, 16364)
	o[1], o[14] = turn(in[17], in[15], 12140, 11003)
	o[2], o[13] = turn(in[9], in[23], 7005, 14811)
	o[3], o[12] = turn(in[25], in[7], 15426, 5520)
	o[4], o[11] = turn(in[5], in[27], 3981, 15893)
	o[5], o[10] = turn(in[21], in[11], 14053, 8423)
	o[6], o[9] = turn(in[13], in[19], 9760, 13160)
	o[7], o[8] = turn(in[29], in[3], 16207, 2404)

	o[0], o[1] = o[0]+o[1], o[0]-o[1]
	o[3], o[2] = o[3]+o[2], o[3]-o[2]
	o[4], o[5] = o[4]+o[5], o[4]-o[5]
	o[7], o[6] = o[7]+o[6], o[7]-o[6]
	o[8], o[9] = o[8]+o[9], o[8]-o[9]
	o[11], o[10] = o[11]+o[10], o[11]-o[10]
	o[12], o[13] = o[12]+o[13], o[12]-o[13]
	o[15], o[14] = o[15]+o[14], o[15]-o[14]

	o[1], o[14] = turn(o[14], o[1], 3196, 16069)
	o[2], o[13] = turn(-o[2], o[13], 3196, 16069)
	o[5], o[10] = turn(o[10], o[5], 13623, 9102)
	o[6], o[9] = turn(-o[6], o[9], 13623, 9102)

	o[0], o[3] = o[0]+o[3], o[0]-o[3]
	o[1], o[2] = o[1]+o[2], o[1]-o[2]
	o[7], o[4] = o[7]+o[4], o[7]-o[4]
	o[6], o[5] = o[6]+o[5], o[6]-o[5]
	o[8], o[11] = o[8]+o[11], o[8]-o[11]
	o[9], o[10] = o[9]+o[10], o[9]-o[10]
	o[15], o[12] = o[15]+o[12], o[15]-o[12]
	o[14], o[13] = o[14]+o[13], o[14]-o[13]

	o[2], o[13] = turn(o[13], o[2], 6270, 15137)
	o[3], o[12] = turn(o[12], o[3], 6270, 15137)
	o[4], o[11] = turn(-o[4], o[11], 6270, 15137)
	o[5], o[10] = turn(-o[5], o[10], 6270, 15137)

	for i := 0; i < 4; i++ {
		o[i], o[7-i] = o[i]+o[7-i], o[i]-o[7-i]
		o[15-i], o[8+i] = o[15-i]+o[8+i], o[15-i]-o[8+i]
	}
	for i := 4; i < 8; i++ {
		o[15-i], o[i] = half(o[15-i], o[i])
	}
	for i := range even {
		out[i], out[31-i] = even[i]+o[15-i], even[i]-o[15-i]
	}
}

func adst4(in, out *[4]int32) {
	const s1, s2, s3, s4 = 5283, 9929, 13377, 15212
	a, b, c, d := int(in[0]), int(in[1]), int(in[2]), int(in[3])
	x := s1*a + s4*c + s2*d
	y := s2*a - s1*c - s4*d
	z := s3 * b
	out[0] = int32(round14(x + z))
	out[1] = int32(round14(y + z))
	out[2] = int32(round14(s3 * (a - c + d)))
	out[3] = int32(round14(x + y - z))
}

// cross is a butterfly of two rotations: (a, b) by c and s, plus and minus
// (d, e) by c2 and s2, rounded once.
func cross(a, b int32, c, s int, d, e int32, c2, s2 int) (int32, int32, int32, int32) {
	p, q := int(a)*c+int(b)*s, int(a)*s-int(b)*c
	u, v := int(d)*c2+int(e)*s2, int(d)*s2-int(e)*c2
	return int32(round14(p + u)), int32(round14(q + v)), int32(round14(p - u)), int32(round14(q - v))
}

func adst8(in, out *[8]int32) {
	a, b, e, f := cross(in[7], in[0], 16305, 1606, in[3], in[4], 10394, 12665)
	c, d, g, h := cross(in[5], in[2], 14449, 7723, in[1], in[6], 4756, 15679)
	a, c = a+c, a-c
	b, d = b+d, b-d
	e, f, g, h = cross(e, f, 15137, 6270, g, h, -6270, 15137)
	c, d = half(c, d)
	g, h = half(g, h)
	*out = [8]int32{a, -e, g, -c, d, -h, f, -b}
}

func adst16(in, out *[16]int32) {
	var x [16]int32
	x[0], x[1], x[8], x[9] = cross(in[15], in[0], 16364, 804, in[7], in[8], 11003, 12140)
	x[2], x[3], x[10], x[11] = cross(in[13], in[2], 15893, 3981, in[5], in[10], 8423, 14053)
	x[4], x[5], x[12], x[13] = cross(in[11], in[4], 14811, 7005, in[3], in[12], 5520, 15426)
	x[6], x[7], x[14], x[15] = cross(in[9], in[6], 13160, 9760, in[1], in[14], 2404, 16207)
	for i := 0; i < 4; i++ {
		x[i], x[i+4] = x[i]+x[i+4], x[i]-x[i+4]
	}
	x[8], x[9], x[12], x[13] = cross(x[8], x[9], 16069, 3196, x[12], x[13], -3196, 16069)
	x[10], x[11], x[14], x[15] = cross(x[10], x[11], 9102, 13623, x[14], x[15], -13623, 9102)
	for _, i := range [4]int{0, 1, 8, 9} {
		x[i], x[i+2] = x[i]+x[i+2], x[i]-x[i+2]
	}
	x[4], x[5], x[6], x[7] = cross(x[4], x[5], 15137, 6270, x[6], x[7], -6270, 15137)
	x[12], x[13], x[14], x[15] = cross(x[12], x[13], 15137, 6270, x[14], x[15], -6270, 15137)
	x[2], x[3] = half(-x[3], -x[2])
	x[6], x[7] = half(x[7], x[6])
	x[10], x[11] = half(x[11], x[10])
	x[14], x[15] = half(-x[15], -x[14])
	*out = [16]int32{x[0], -x[8], x[12], -x[4], x[6], x[14], x[10], x[2], x[3], x[11], x[15], x[7], x[5], -x[13], x[9], -x[1]}
}

// line is one pass over one line of a transform of 4<<size.
func line(size int, adst bool, in, out []int32) {
	switch size {
	case 0:
		in, out := (*[4]int32)(in), (*[4]int32)(out)
		if adst {
			adst4(in, out)
		} else {
			out[0], out[1], out[2], out[3] = dct4(in[0], in[1], in[2], in[3])
		}
	case 1:
		if adst {
			adst8((*[8]int32)(in), (*[8]int32)(out))
		} else {
			dct8((*[8]int32)(in), (*[8]int32)(out))
		}
	case 2:
		if adst {
			adst16((*[16]int32)(in), (*[16]int32)(out))
		} else {
			dct16((*[16]int32)(in), (*[16]int32)(out))
		}
	default:
		dct32((*[32]int32)(in), (*[32]int32)(out))
	}
}

func clip[T sample](v, top int32) T {
	if uint32(v) > uint32(top) {
		if v < 0 {
			return 0
		}
		return T(top)
	}
	return T(v)
}

// addTransform adds a transform block to dst: coef, of which the first eob
// in its scan can be set, is cleared again. kind is 0 for DCT both ways,
// and has 1 for ADST down and 2 for ADST across.
func addTransform[T sample](dst []T, stride int, coef *[1024]int32, size, kind, eob int, top int32) {
	n := 4 << size
	shift := min(4+size, 6)
	if eob == 1 && kind == 0 {
		v := round14(round14(int(coef[0])*c16) * c16)
		v = (v + 1<<(shift-1)) >> shift
		coef[0] = 0
		if v == 0 {
			return
		}
		for y := 0; y < n; y++ {
			row := dst[y*stride:][:n]
			for x := range row {
				row[x] = clip[T](int32(row[x])+int32(v), top)
			}
		}
		return
	}
	// The rows that can have anything: a scan gets to a far row late.
	rows := n
	if kind == 0 {
		switch {
		case size == 3 && eob <= 34, size == 2 && eob <= 38:
			rows = 8
		case size == 3 && eob <= 135:
			rows = 16
		case size == 2 && eob <= 10, size == 1 && eob <= 12:
			rows = 4
		}
	}
	var mid [1024]int32
	var out [32]int32
	for y := 0; y < rows; y++ {
		in := coef[y*n:][:n]
		line(size, kind&2 != 0, in, out[:])
		clear(in)
		for x, v := range out[:n] {
			mid[x*n+y] = v
		}
	}
	round := int32(1) << (shift - 1)
	for x := 0; x < n; x++ {
		line(size, kind&1 != 0, mid[x*n:][:n], out[:])
		at := x
		for _, v := range out[:n] {
			dst[at] = clip[T](int32(dst[at])+(v+round)>>shift, top)
			at += stride
		}
	}
}

// addLossless adds a Walsh-Hadamard block (8.7.1.10).
func addLossless[T sample](dst []T, stride int, coef *[1024]int32, top int32) {
	pass := func(a, c, d, b int32) (int32, int32, int32, int32) {
		a += c
		d -= b
		e := (a - d) >> 1
		b = e - b
		c = e - c
		return a - b, b, c, d + c
	}
	var mid [16]int32
	for y := 0; y < 4; y++ {
		in := coef[4*y:][:4]
		mid[y], mid[4+y], mid[8+y], mid[12+y] = pass(in[0]>>2, in[1]>>2, in[2]>>2, in[3]>>2)
		clear(in)
	}
	for x := 0; x < 4; x++ {
		in := mid[4*x:][:4]
		var v [4]int32
		v[0], v[1], v[2], v[3] = pass(in[0], in[1], in[2], in[3])
		for y, v := range v {
			at := y*stride + x
			dst[at] = clip[T](int32(dst[at])+v, top)
		}
	}
}
