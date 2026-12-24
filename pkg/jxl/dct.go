package jxl

import "math"

// halves holds, for each power of two n, 1/(2cos((i+0.5)π/n)).
var halves = func() (t [9][]float32) {
	for k := 1; k < 9; k++ {
		n := 1 << k
		t[k] = make([]float32, n/2)
		for i := range t[k] {
			t[k][i] = float32(1 / (2 * math.Cos((float64(i)+0.5)*math.Pi/float64(n))))
		}
	}
	return
}()

// idct turns the 1<<k frequencies in v into samples. tmp is as large as v.
func idct(v, tmp []float32, k uint) {
	switch k {
	case 0:
		return
	case 1:
		v[0], v[1] = v[0]+v[1], v[0]-v[1]
		return
	case 2:
		idct4((*[4]float32)(v))
		return
	case 3:
		idct8((*[8]float32)(v))
		return
	}
	n := 1 << k
	h := n / 2
	even, odd := tmp[:h], tmp[h:n]
	for i := range h {
		even[i], odd[i] = v[2*i], v[2*i+1]
	}
	for i := h - 1; i > 0; i-- {
		odd[i] += odd[i-1]
	}
	odd[0] *= math.Sqrt2
	idct(even, v[:h], k-1)
	idct(odd, v[h:n], k-1)
	by := halves[k][:h]
	for i, e := range even {
		m := odd[i] * by[i]
		v[i], v[n-1-i] = e+m, e-m
	}
}

const (
	half40 = 0.541196100146197
	half41 = 1.3065629648763764
	half80 = 0.5097955791041592
	half81 = 0.6013448869350453
	half82 = 0.8999762231364156
	half83 = 2.5629154477415055
)

func four(a, b, c, d float32) (float32, float32, float32, float32) {
	e0, e1 := a+c, a-c
	d += b
	b *= math.Sqrt2
	o0, o1 := (b+d)*half40, (b-d)*half41
	return e0 + o0, e1 + o1, e1 - o1, e0 - o0
}

func idct4(v *[4]float32) { v[0], v[1], v[2], v[3] = four(v[0], v[1], v[2], v[3]) }

func idct8(v *[8]float32) {
	e0, e1, e2, e3 := four(v[0], v[2], v[4], v[6])
	o0, o1, o2, o3 := four(v[1]*math.Sqrt2, v[3]+v[1], v[5]+v[3], v[7]+v[5])
	o0, o1, o2, o3 = o0*half80, o1*half81, o2*half82, o3*half83
	v[0], v[1], v[2], v[3] = e0+o0, e1+o1, e2+o2, e3+o3
	v[7], v[6], v[5], v[4] = e0-o0, e1-o1, e2-o2, e3-o3
}

// idct2 is idct both ways: over the 1<<long numbers in each of the 1<<short
// rows of v, then over the columns.
func idct2(v, tmp []float32, short, long uint) {
	n, m := 1<<long, 1<<short
	for i := range m {
		idct(v[i*n:][:n], tmp, long)
	}
	// four columns at a time, to use what the processor has at hand
	col := tmp[:4*m]
	rest := tmp[4*m:]
	step := min(n, 4)
	for x := 0; x < n; x += step {
		for i := range m {
			for j, s := range v[i*n+x:][:step] {
				col[j*m+i] = s
			}
		}
		for j := range step {
			idct(col[j*m:][:m], rest, short)
		}
		for i := range m {
			for j := range step {
				v[i*n+x+j] = col[j*m+i]
			}
		}
	}
}

// lows holds, for n = 1, 2, 4 … 32, what turns the means of n blocks into the n
// lowest frequencies of the 8n samples that they are of.
var lows = func() (t [6][]float32) {
	for k := range t {
		n := 1 << k
		t[k] = make([]float32, n*n)
		for f := range n {
			by := math.Sqrt2 / float64(n)
			if f == 0 {
				by = 1 / float64(n)
			} else {
				a := math.Pi * float64(f) / float64(8*n)
				by *= 8 * math.Sin(a/2) / math.Sin(4*a)
			}
			for p := range n {
				t[k][f*n+p] = float32(by * math.Cos(math.Pi*float64(f*(2*p+1))/float64(2*n)))
			}
		}
	}
	return
}()

// lowest puts the lowest frequencies of a block into v, given the means of its
// parts of 8×8, which are row by row in lf.
func lowest(v, lf []float32, cx, cy int) {
	var mid [32 * 32]float32
	mx, my := lows[log2(cx)], lows[log2(cy)]
	for y := range cy {
		for f := range cx {
			s := float32(0)
			for x, m := range lf[y*cx:][:cx] {
				s += m * mx[f*cx+x]
			}
			mid[y*cx+f] = s
		}
	}
	long := 8 * max(cx, cy)
	for g := range cy {
		for f := range cx {
			s := float32(0)
			for y := range cy {
				s += mid[y*cx+f] * my[g*cy+y]
			}
			if cy >= cx {
				v[f*long+g] = s
			} else {
				v[g*long+f] = s
			}
		}
	}
}

// kinds of blocks.
const (
	blockDCT = iota
	blockIdentity
	block2
	block4
	block16
	block32
	block16x8 // height and width
	block8x16
	block32x8
	block8x32
	block32x16
	block16x32
	block4x8
	block8x4
	blockAFV0
	blockAFV1
	blockAFV2
	blockAFV3
	block64
	block64x32
	block32x64
	block128
	block128x64
	block64x128
	block256
	block256x128
	block128x256
	blockKinds
)

var (
	acrossOf = [blockKinds]uint8{1, 1, 1, 1, 2, 4, 1, 2, 1, 4, 2, 4, 1, 1, 1, 1, 1, 1, 8, 4, 8, 16, 8, 16, 32, 16, 32}
	downOf   = [blockKinds]uint8{1, 1, 1, 1, 2, 4, 2, 1, 4, 1, 4, 2, 1, 1, 1, 1, 1, 1, 8, 8, 4, 16, 16, 8, 32, 32, 16}
	shapeOf  = [blockKinds]uint8{0, 1, 1, 1, 2, 3, 4, 4, 5, 5, 6, 6, 1, 1, 1, 1, 1, 1, 7, 8, 8, 9, 10, 10, 11, 12, 12}
	tableOf  = [blockKinds]uint8{0, 1, 2, 3, 4, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 10, 10, 11, 12, 12, 13, 14, 14, 15, 16, 16}
)

// samples turns the frequencies of a block into its samples, in place. It
// reports whether these are column by column. v has room for more behind them.
func samples(v, tmp, lf []float32, kind int) (columns bool) {
	cx, cy := int(acrossOf[kind]), int(downOf[kind])
	switch kind {
	case blockIdentity, block2, block4, block8x4, block4x8, blockAFV0, blockAFV1, blockAFV2, blockAFV3:
		v[0] = lf[0]
		small((*[64]float32)(v), kind)
		return false
	case blockDCT:
		v[0] = lf[0]
		idct2(v[:64], tmp, 3, 3)
		return true
	}
	lowest(v, lf, cx, cy)
	idct2(v, tmp, 3+log2(min(cx, cy)), 3+log2(max(cx, cy)))
	return cy >= cx
}

// small is for the blocks of 8×8 that aren't one plain DCT.
func small(v *[64]float32, kind int) {
	c := *v
	corners := [4]float32{
		c[0] + c[1] + c[8] + c[9],
		c[0] + c[1] - c[8] - c[9],
		c[0] - c[1] + c[8] - c[9],
		c[0] - c[1] - c[8] + c[9],
	}
	var b, tmp [32]float32
	switch kind {
	case blockIdentity:
		for y := range 2 {
			for x := range 2 {
				sum := float32(0)
				for i := 1; i < 16; i++ {
					sum += c[(y+i/4*2)*8+x+i%4*2]
				}
				mid := corners[y*2+x] - sum/16
				at := v[y*32+x*4:]
				for i := range 16 {
					at[i/4*8+i%4] = c[(y+i/4*2)*8+x+i%4*2] + mid
				}
				at[9] = mid
				at[0] = c[(y+2)*8+x+2] + mid
			}
		}
	case block2:
		for s := 1; s < 8; s *= 2 {
			c = *v
			for y := range s {
				for x := range s {
					a, b, d, e := c[y*8+x], c[y*8+s+x], c[(y+s)*8+x], c[(y+s)*8+s+x]
					v[y*16+x*2] = a + b + d + e
					v[y*16+x*2+1] = a + b - d - e
					v[y*16+8+x*2] = a - b + d - e
					v[y*16+8+x*2+1] = a - b - d + e
				}
			}
		}
	case block4:
		for y := range 2 {
			for x := range 2 {
				for i := range 16 {
					b[i] = c[(y+i/4*2)*8+x+i%4*2]
				}
				b[0] = corners[y*2+x]
				idct2(b[:16], tmp[:], 2, 2)
				for i := range 16 {
					v[(y*4+i%4)*8+x*4+i/4] = b[i]
				}
			}
		}
	case block8x4, block4x8:
		for p := range 2 {
			for i := range 4 {
				copy(b[i*8:], c[(p+i*2)*8:][:8])
			}
			b[0] = c[0] + c[8] - float32(2*p)*c[8]
			idct2(b[:], tmp[:], 2, 3)
			for i := range 32 {
				if kind == block8x4 {
					v[i%8*8+p*4+i/8] = b[i]
				} else {
					v[(p*4+i/8)*8+i%8] = b[i]
				}
			}
		}
	default:
		ax, ay := (kind-blockAFV0)&1, (kind-blockAFV0)>>1
		for i := range 16 {
			b[i] = c[i/4*16+i%4*2]
		}
		b[0] = (c[0] + c[8] + c[1]) * 4
		for i := range 16 {
			s := float32(0)
			for j, f := range b[:16] {
				s += f * afvBasis[j*16+i]
			}
			y, x := i/4, i%4
			if ay == 1 {
				y = 3 - y
			}
			if ax == 1 {
				x = 3 - x
			}
			v[(y+ay*4)*8+ax*4+x] = s
		}
		for i := range 16 {
			b[i] = c[i/4*16+i%4*2+1]
		}
		b[0] = c[0] + c[8] - c[1]
		idct2(b[:16], tmp[:], 2, 2)
		for i := range 16 {
			v[(i%4+ay*4)*8+(1-ax)*4+i/4] = b[i]
		}
		for i := range 4 {
			copy(b[i*8:], c[(1+i*2)*8:][:8])
		}
		b[0] = c[0] - c[8]
		idct2(b[:], tmp[:], 2, 3)
		for i := range 32 {
			v[(i/8+(1-ay)*4)*8+i%8] = b[i]
		}
	}
}

// afvBasis holds the 16 patterns of the corner that is cut off in AFV blocks.
var afvBasis = [256]float32{
	0.25, 0.25, 0.25, 0.25,
	0.25, 0.25, 0.25, 0.25,
	0.25, 0.25, 0.25, 0.25,
	0.25, 0.25, 0.25, 0.25,
	0.876902929799142, 0.2206518106944235, -0.10140050393753763, -0.1014005039375375,
	0.2206518106944236, -0.10140050393753777, -0.10140050393753772, -0.10140050393753763,
	-0.10140050393753758, -0.10140050393753769, -0.1014005039375375, -0.10140050393753768,
	-0.10140050393753768, -0.10140050393753759, -0.10140050393753763, -0.10140050393753741,
	0.0, 0.0, 0.40670075830260755, 0.44444816619734445,
	0.0, 0.0, 0.19574399372042936, 0.2929100136981264,
	-0.40670075830260716, -0.19574399372042872, 0.0, 0.11379074460448091,
	-0.44444816619734384, -0.29291001369812636, -0.1137907446044814, 0.0,
	0.0, 0.0, -0.21255748058288748, 0.3085497062849767,
	0.0, 0.4706702258572536, -0.1621205195722993, 0.0,
	-0.21255748058287047, -0.16212051957228327, -0.47067022585725277, -0.1464291867126764,
	0.3085497062849487, 0.0, -0.14642918671266536, 0.4251149611657548,
	0.0, -0.7071067811865474, 0.0, 0.0,
	0.7071067811865476, 0.0, 0.0, 0.0,
	0.0, 0.0, 0.0, 0.0,
	0.0, 0.0, 0.0, 0.0,
	-0.4105377591765233, 0.6235485373547691, -0.06435071657946274, -0.06435071657946266,
	0.6235485373547694, -0.06435071657946284, -0.0643507165794628, -0.06435071657946274,
	-0.06435071657946272, -0.06435071657946279, -0.06435071657946266, -0.06435071657946277,
	-0.06435071657946277, -0.06435071657946273, -0.06435071657946274, -0.0643507165794626,
	0.0, 0.0, -0.4517556589999482, 0.15854503551840063,
	0.0, -0.04038515160822202, 0.0074182263792423875, 0.39351034269210167,
	-0.45175565899994635, 0.007418226379244351, 0.1107416575309343, 0.08298163094882051,
	0.15854503551839705, 0.3935103426921022, 0.0829816309488214, -0.45175565899994796,
	0.0, 0.0, -0.304684750724869, 0.5112616136591823,
	0.0, 0.0, -0.290480129728998, -0.06578701549142804,
	0.304684750724884, 0.2904801297290076, 0.0, -0.23889773523344604,
	-0.5112616136592012, 0.06578701549142545, 0.23889773523345467, 0.0,
	0.0, 0.0, 0.3017929516615495, 0.25792362796341184,
	0.0, 0.16272340142866204, 0.09520022653475037, 0.0,
	0.3017929516615503, 0.09520022653475055, -0.16272340142866173, -0.35312385449816297,
	0.25792362796341295, 0.0, -0.3531238544981624, -0.6035859033230976,
	0.0, 0.0, 0.40824829046386274, 0.0,
	0.0, 0.0, 0.0, -0.4082482904638628,
	-0.4082482904638635, 0.0, 0.0, -0.40824829046386296,
	0.0, 0.4082482904638634, 0.408248290463863, 0.0,
	0.0, 0.0, 0.1747866975480809, 0.0812611176717539,
	0.0, 0.0, -0.3675398009862027, -0.307882213957909,
	-0.17478669754808135, 0.3675398009862011, 0.0, 0.4826689115059883,
	-0.08126111767175039, 0.30788221395790305, -0.48266891150598584, 0.0,
	0.0, 0.0, -0.21105601049335784, 0.18567180916109802,
	0.0, 0.0, 0.49215859013738733, -0.38525013709251915,
	0.21105601049335806, -0.49215859013738905, 0.0, 0.17419412659916217,
	-0.18567180916109904, 0.3852501370925211, -0.1741941265991621, 0.0,
	0.0, 0.0, -0.14266084808807264, -0.3416446842253372,
	0.0, 0.7367497537172237, 0.24627107722075148, -0.08574019035519306,
	-0.14266084808807344, 0.24627107722075137, 0.14883399227113567, -0.04768680350229251,
	-0.3416446842253373, -0.08574019035519267, -0.047686803502292804, -0.14266084808807242,
	0.0, 0.0, -0.13813540350758585, 0.3302282550303788,
	0.0, 0.08755115000587084, -0.07946706605909573, -0.4613374887461511,
	-0.13813540350758294, -0.07946706605910261, 0.49724647109535086, 0.12538059448563663,
	0.3302282550303805, -0.4613374887461554, 0.12538059448564315, -0.13813540350758452,
	0.0, 0.0, -0.17437602599651067, 0.0702790691196284,
	0.0, -0.2921026642334881, 0.3623817333531167, 0.0,
	-0.1743760259965108, 0.36238173335311646, 0.29210266423348785, -0.4326608024727445,
	0.07027906911962818, 0.0, -0.4326608024727457, 0.34875205199302267,
	0.0, 0.0, 0.11354987314994337, -0.07417504595810355,
	0.0, 0.19402893032594343, -0.435190496523228, 0.21918684838857466,
	0.11354987314994257, -0.4351904965232251, 0.5550443808910661, -0.25468277124066463,
	-0.07417504595810233, 0.2191868483885728, -0.25468277124066413, 0.1135498731499429,
}
