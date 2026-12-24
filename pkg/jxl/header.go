package jxl

import "math"

// kinds of extra channels.
const (
	kindAlpha = 0
	kindSpot  = 2
	kindBlack = 4
	kindCFA   = 5
)

type depth struct {
	float bool
	bits  uint
	exp   uint
}

type extraChannel struct {
	kind       uint32
	depth      depth
	shift      uint
	associated bool // colours are multiplied by this alpha
	spot       [4]float32
}

// colour spaces, white points, primaries and transfer functions.
const (
	spaceRGB  = 0
	spaceGray = 1
	spaceXYB  = 2

	whiteD65    = 1
	whiteCustom = 2
	whiteE      = 10
	whiteDCI    = 11

	primSRGB   = 1
	primCustom = 2
	prim2100   = 9
	primP3     = 11

	tf709    = 1
	tfLinear = 8
	tfSRGB   = 13
	tfPQ     = 16
	tfDCI    = 17
	tfHLG    = 18
)

type colour struct {
	icc    bool
	space  uint32
	white  uint32
	prim   uint32
	tf     uint32
	gamma  float64       // when not 0, in place of tf
	xy     [4][2]float64 // white, red, green, blue
	intent uint32
}

// fileHeader is what a file says about the picture as a whole.
type fileHeader struct {
	width, height int
	orientation   int
	preview       [2]int
	animated      bool
	ticks         [2]uint32 // per second: numerator, denominator
	loops         uint32
	timecodes     bool
	depth         depth
	short         bool // 16 bits are enough for the samples
	extra         []extraChannel
	xyb           bool
	colour        colour
	intensity     float32
	minNits       float32
	matrix        [9]float32
	biases        [3]float32
	quantBias     [4]float32
	up            [3][]float32 // the weights for making a picture 2, 4, 8 times larger
	icc           []byte
}

func readSize(b *bitReader) (w, h int) {
	small := b.bool()
	side := func() int {
		if small {
			return int(b.read(5)+1) * 8
		}
		return int(b.u32(nbits(9), nbits(13), nbits(18), nbits(30))) + 1
	}
	h = side()
	w = ratio(b, h, side)
	check(w > 0 && h > 0 && w <= 1<<30 && h <= 1<<30 && w*h <= 1<<40, "the picture is too large")
	return
}

func ratio(b *bitReader, h int, side func() int) int {
	switch b.read(3) {
	case 1:
		return h
	case 2:
		return h * 12 / 10
	case 3:
		return h * 4 / 3
	case 4:
		return h * 3 / 2
	case 5:
		return h * 16 / 9
	case 6:
		return h * 5 / 4
	case 7:
		return h * 2
	}
	return side()
}

func readDepth(b *bitReader) depth {
	if b.bool() {
		d := depth{float: true, bits: uint(b.u32(val(32), val(16), val(24), plus(6, 1)))}
		d.exp = uint(b.read(4)) + 1
		m := int(d.bits) - int(d.exp) - 1
		check(d.exp >= 2 && d.exp <= 8 && m >= 2 && m <= 23, "the number format isn't known")
		return d
	}
	d := depth{bits: uint(b.u32(val(8), val(10), val(12), plus(6, 1)))}
	check(d.bits <= 31, "samples have too many bits")
	return d
}

func skipName(b *bitReader) {
	n := int(b.u32(val(0), nbits(4), plus(5, 16), plus(10, 48)))
	b.jump(8 * n)
}

func readExtra(b *bitReader) extraChannel {
	c := extraChannel{depth: depth{bits: 8}}
	if b.bool() {
		return c
	}
	c.kind = b.enum()
	check(c.kind <= 16, "an extra channel's kind isn't known")
	c.depth = readDepth(b)
	c.shift = uint(b.u32(val(0), val(3), val(4), plus(3, 1)))
	check(c.shift <= 3, "an extra channel is too small")
	skipName(b)
	switch c.kind {
	case kindAlpha:
		c.associated = b.bool()
	case kindSpot:
		for i := range c.spot {
			c.spot[i] = b.f16()
		}
	case kindCFA:
		b.u32(val(1), nbits(2), plus(4, 3), plus(8, 19))
	}
	return c
}

func readXY(b *bitReader) (xy [2]float64) {
	for i := range xy {
		v := b.u32(nbits(19), plus(19, 524288), plus(20, 1048576), plus(21, 2097152))
		xy[i] = float64(unsign(v)) / 1e6
	}
	return
}

func readColour(b *bitReader) colour {
	c := colour{white: whiteD65, prim: primSRGB, tf: tfSRGB, intent: 1}
	if b.bool() {
		c.points()
		return c
	}
	c.icc = b.bool()
	c.space = b.enum()
	check(c.space <= spaceGray, "the colour space isn't known")
	if !c.icc {
		c.white = b.enum()
		switch c.white {
		case whiteCustom:
			c.xy[0] = readXY(b)
		case whiteD65, whiteE, whiteDCI:
		default:
			fail("the white point isn't known")
		}
		if c.space != spaceGray {
			c.prim = b.enum()
			switch c.prim {
			case primCustom:
				for i := 1; i < 4; i++ {
					c.xy[i] = readXY(b)
				}
			case primSRGB, prim2100, primP3:
			default:
				fail("the primary colours aren't known")
			}
		}
		if b.bool() {
			c.gamma = float64(b.read(24)) * 1e-7
			check(c.gamma <= 1 && c.gamma*8192 >= 1, "the gamma value is out of range")
		} else {
			c.tf = b.enum()
			switch c.tf {
			case tf709, tfLinear, tfSRGB, tfPQ, tfDCI, tfHLG:
			default:
				fail("the transfer function isn't known")
			}
		}
		c.intent = b.enum()
		check(c.intent <= 3, "the rendering intent isn't known")
	}
	c.points()
	return c
}

// points fills in the chromaticities of the well-known white points and
// primary colours.
func (c *colour) points() {
	switch c.white {
	case whiteD65:
		c.xy[0] = [2]float64{0.3127, 0.3290}
	case whiteE:
		c.xy[0] = [2]float64{1.0 / 3, 1.0 / 3}
	case whiteDCI:
		c.xy[0] = [2]float64{0.314, 0.351}
	}
	switch c.prim {
	case primSRGB:
		c.xy[1], c.xy[2], c.xy[3] = [2]float64{0.639998686, 0.330010138}, [2]float64{0.300003784, 0.600003357}, [2]float64{0.150002046, 0.059997204}
	case prim2100:
		c.xy[1], c.xy[2], c.xy[3] = [2]float64{0.708, 0.292}, [2]float64{0.170, 0.797}, [2]float64{0.131, 0.046}
	case primP3:
		c.xy[1], c.xy[2], c.xy[3] = [2]float64{0.680, 0.320}, [2]float64{0.265, 0.690}, [2]float64{0.150, 0.060}
	}
}

func readFile(b *bitReader) *fileHeader {
	check(b.read(16) == 0x0aff, "this isn't a JPEG XL picture")
	f := &fileHeader{orientation: 1, depth: depth{bits: 8}, short: true, xyb: true, intensity: 255}
	f.width, f.height = readSize(b)
	if b.bool() { // everything as usual
		f.colour = colour{white: whiteD65, prim: primSRGB, tf: tfSRGB, intent: 1}
		f.colour.points()
	} else {
		more := b.bool()
		if more {
			f.orientation = int(b.read(3)) + 1
			if b.bool() {
				readSize(b)
			}
			if b.bool() {
				eighth := b.bool()
				side := func() int {
					if eighth {
						return 8 * int(b.u32(val(16), val(32), plus(5, 1), plus(9, 33)))
					}
					return 1 + int(b.u32(nbits(6), plus(8, 64), plus(10, 320), plus(12, 1344)))
				}
				h := side()
				w := ratio(b, h, side)
				check(w > 0 && w <= 4096 && h <= 4096, "the preview is too large")
				f.preview = [2]int{w, h}
			}
			if f.animated = b.bool(); f.animated {
				f.ticks[0] = b.u32(val(100), val(1000), plus(10, 1), plus(30, 1))
				f.ticks[1] = b.u32(val(1), val(1001), plus(8, 1), plus(10, 1))
				f.loops = b.u32(val(0), nbits(3), nbits(16), nbits(32))
				f.timecodes = b.bool()
			}
		}
		f.depth = readDepth(b)
		f.short = b.bool()
		n := b.u32(val(0), val(1), plus(4, 2), plus(12, 1))
		check(n <= 256, "the picture has too many channels")
		for range n {
			f.extra = append(f.extra, readExtra(b))
			b.done()
		}
		f.xyb = b.bool()
		f.colour = readColour(b)
		if more && !b.bool() {
			f.intensity, f.minNits = b.f16(), b.f16()
			relative, below := b.bool(), b.f16()
			check(f.intensity > 0 && f.minNits >= 0 && f.minNits <= f.intensity && below >= 0 && (!relative || below <= 1), "the brightness is out of range")
		}
		b.extensions()
	}
	f.matrix = [9]float32{
		11.031566901960783, -9.866943921568629, -0.16462299647058826,
		-3.254147380392157, 4.418770392156863, -0.16462299647058826,
		-3.6588512862745097, 2.7129230470588235, 1.9459282392156863,
	}
	for i := range f.biases {
		f.biases[i] = -0.0037930732552754493
	}
	f.quantBias = [4]float32{1 - 0.05465007330715401, 1 - 0.07005449891748593, 1 - 0.049935103337343655, 0.145}
	f.up = [3][]float32{upWeights2[:], upWeights4[:], upWeights8[:]}
	if !b.bool() {
		if f.xyb && !b.bool() {
			for i := range f.matrix {
				f.matrix[i] = b.f16()
			}
			for i := range f.biases {
				f.biases[i] = b.f16()
			}
			for i := range f.quantBias {
				f.quantBias[i] = b.f16()
			}
		}
		which := b.read(3)
		for i, n := range [3]int{15, 55, 210} {
			if which>>i&1 != 0 {
				f.up[i] = make([]float32, n)
				for j := range f.up[i] {
					f.up[i][j] = b.f16()
				}
			}
		}
	}
	b.done()
	if f.colour.icc {
		f.icc = readICC(b)
	}
	b.align()
	return f
}

// kinds of frames.
const (
	frameRegular   = 0
	frameLF        = 1
	frameReference = 2
	frameSkip      = 3
)

const (
	flagNoise    = 1
	flagPatches  = 2
	flagSplines  = 0x10
	flagLFFrame  = 0x20
	flagNoSmooth = 0x80
)

const (
	blendReplace = 0
	blendAdd     = 1
	blendBlend   = 2
	blendMulAdd  = 3
	blendMul     = 4
)

type blending struct {
	mode   uint32
	alpha  int
	clamp  bool
	source uint32
}

type filters struct {
	gab        bool
	gabWeights [3][2]float32
	iters      uint32
	sharp      [8]float32
	scale      [3]float32
	quantMul   float32
	sigma0     float32
	sigma2     float32
	border     float32
	sigma      float32
}

type frameHeader struct {
	kind       uint32
	modular    bool
	flags      uint64
	ycbcr      bool
	jpegUp     [3]uint32
	upsampling int
	extraUp    []int // with the channel's own shift
	groupShift uint
	xScale     uint32
	bScale     uint32
	passes     int
	shift      []uint // of each pass
	down       []uint32
	lastPass   []uint32
	lfLevel    uint
	crop       bool
	x0, y0     int
	width      int // of the whole frame, before lfLevel
	height     int
	blend      blending
	extraBlend []blending
	duration   uint32
	last       bool
	save       uint32
	before     bool // is kept before its colours are converted
	filter     filters
	hs, vs     [3]uint // how much smaller each channel is

	w, h     int // coded size
	uw, uh   int // after upsampling
	bw, bh   int // in blocks of 8
	dim      int // of a group
	gw, gh   int // in groups
	lgw, lgh int // in LF groups
}

func (f *frameHeader) regular() bool { return f.kind == frameRegular || f.kind == frameSkip }

// kept reports whether later frames can use this one.
func (f *frameHeader) kept() bool {
	return !f.last && f.kind != frameLF && (f.duration == 0 || f.save != 0)
}

func readBlending(b *bitReader, extra int, full bool) blending {
	var l blending
	l.mode = b.u32(val(0), val(1), val(2), plus(2, 3))
	check(l.mode <= blendMul, "a blend mode isn't known")
	alpha := extra > 0 && (l.mode == blendBlend || l.mode == blendMulAdd)
	if alpha {
		l.alpha = int(b.u32(val(0), val(1), val(2), plus(3, 3)))
		check(l.alpha < extra, "a blend mode has no alpha channel")
	}
	if alpha || l.mode == blendMul {
		l.clamp = b.bool()
	}
	if !full || l.mode != blendReplace {
		l.source = b.read(2)
	}
	return l
}

func readFrame(b *bitReader, file *fileHeader, w, h int) *frameHeader {
	f := &frameHeader{upsampling: 1, groupShift: 1, xScale: 3, bScale: 2, passes: 1, width: w, height: h, last: true}
	extra := len(file.extra)
	f.extraUp = make([]int, extra)
	for i := range f.extraUp {
		f.extraUp[i] = 1
	}
	f.extraBlend = make([]blending, extra)
	f.filter = filters{
		gab: true, iters: 2, scale: [3]float32{40, 5, 3.5}, quantMul: 0.46, sigma0: 0.9, sigma2: 6.5,
		border: 2.0 / 3, sigma: 1, gabWeights: [3][2]float32{{0.115169525, 0.061248592}, {0.115169525, 0.061248592}, {0.115169525, 0.061248592}},
	}
	for i := range f.filter.sharp {
		f.filter.sharp[i] = float32(i) / 7
	}
	if !b.bool() {
		f.read(b, file)
	}
	b.done()
	f.sizes(file)
	return f
}

func (f *frameHeader) read(b *bitReader, file *fileHeader) {
	extra := len(file.extra)
	f.kind = b.read(2)
	f.modular = b.bool()
	f.flags = b.u64()
	if !file.xyb {
		f.ycbcr = b.bool()
	}
	lf := f.flags&flagLFFrame != 0
	if f.ycbcr && !lf {
		for i := range f.jpegUp {
			f.jpegUp[i] = b.read(2)
		}
	}
	if !lf {
		f.upsampling = 1 << b.read(2)
		for i := range f.extraUp {
			f.extraUp[i] = 1 << b.read(2)
		}
	}
	if f.modular {
		f.groupShift = uint(b.read(2))
	}
	if !f.modular && file.xyb {
		f.xScale, f.bScale = b.read(3), b.read(3)
	}
	if f.kind != frameReference {
		f.passes = int(b.u32(val(1), val(2), val(3), plus(3, 4)))
		if f.passes != 1 {
			n := int(b.u32(val(0), val(1), val(2), plus(1, 3)))
			for range f.passes - 1 {
				f.shift = append(f.shift, uint(b.read(2)))
			}
			for range n {
				f.down = append(f.down, b.read(2))
			}
			for range n {
				f.lastPass = append(f.lastPass, b.u32(val(0), val(1), val(2), nbits(3)))
			}
			for i, v := range f.lastPass {
				check(int(v) < f.passes, "the passes are out of order")
				check(i == 0 || v > f.lastPass[i-1] && f.down[i] < f.down[i-1], "the passes are out of order")
			}
		}
	}
	if f.kind == frameLF {
		f.lfLevel = uint(b.read(2)) + 1
	} else {
		f.crop = b.bool()
	}
	full := true
	if f.crop {
		side := func() uint32 { return b.u32(nbits(8), plus(11, 256), plus(14, 2304), plus(30, 18688)) }
		if f.kind != frameReference {
			f.x0 = int(unsign(side()))
			f.y0 = int(unsign(side()))
		}
		w, h := int(side()), int(side())
		full = f.x0 <= 0 && f.y0 <= 0 && w+f.x0 >= f.width && h+f.y0 >= f.height
		if w != 0 {
			f.width = w
		}
		if h != 0 {
			f.height = h
		}
	}
	f.last = f.kind == frameRegular
	if f.regular() {
		f.blend = readBlending(b, extra, full)
		for i := range f.extraBlend {
			f.extraBlend[i] = readBlending(b, extra, full)
		}
		if file.animated {
			f.duration = b.u32(val(0), val(1), nbits(8), nbits(32))
		}
		if file.timecodes {
			b.read(32)
		}
		f.last = b.bool()
	}
	if f.kind != frameLF && !f.last {
		f.save = b.read(2)
	}
	f.before = f.kind == frameLF
	if f.kind == frameReference || f.kept() && f.blend.mode == blendReplace && full && f.regular() {
		f.before = b.bool()
	}
	check(f.before || !f.crop || full || f.kind != frameReference, "a picture for later frames is cropped")
	skipName(b)
	if !b.bool() {
		f.filter.read(b, f.modular)
	}
	b.extensions()
}

func (r *filters) read(b *bitReader, modular bool) {
	if r.gab = b.bool(); r.gab && b.bool() {
		for c := range r.gabWeights {
			for i := range r.gabWeights[c] {
				r.gabWeights[c][i] = b.f16()
			}
			w := r.gabWeights[c]
			check(math.Abs(float64(1+(w[0]+w[1])*4)) >= 1e-6, "a filter is broken")
		}
	}
	r.iters = b.read(2)
	if r.iters > 0 {
		if !modular && b.bool() {
			for i := range r.sharp {
				r.sharp[i] = b.f16()
			}
		}
		if b.bool() {
			for i := range r.scale {
				r.scale[i] = b.f16()
			}
			b.read(32)
		}
		if b.bool() {
			if !modular {
				r.quantMul = b.f16()
			}
			r.sigma0, r.sigma2, r.border = b.f16(), b.f16(), b.f16()
		}
		if modular {
			r.sigma = b.f16()
			check(r.sigma > 0, "a filter is broken")
		}
	}
	b.extensions()
}

// sizes works out the frame's measures.
func (f *frameHeader) sizes(file *fileHeader) {
	if f.modular || !file.xyb {
		f.xScale = 2
	}
	for i, c := range file.extra {
		f.extraUp[i] <<= c.shift
		check(f.extraUp[i] >= f.upsampling && f.extraUp[i] <= 8, "an extra channel's size is out of range")
		check(f.flags&flagPatches == 0 || f.upsampling == 1 || f.extraUp[i] == f.upsampling, "patches and channels have different sizes")
	}
	check(f.flags&flagLFFrame == 0 || f.lfLevel < 4, "a frame's level is out of range")
	h := [4]uint{0, 1, 1, 0}
	v := [4]uint{0, 1, 0, 1}
	var mh, mv uint
	for _, u := range f.jpegUp {
		mh, mv = max(mh, h[u]), max(mv, v[u])
	}
	for c, u := range f.jpegUp {
		f.hs[c], f.vs[c] = mh-h[u], mv-v[u]
	}
	check(f.width > 0 && f.height > 0 && f.width <= 1<<30 && f.height <= 1<<30 && f.width*f.height <= 1<<40, "a frame is too large")
	f.uw, f.uh = ceilDiv(f.width, 1<<(3*f.lfLevel)), ceilDiv(f.height, 1<<(3*f.lfLevel))
	f.w, f.h = ceilDiv(f.uw, f.upsampling), ceilDiv(f.uh, f.upsampling)
	f.bw, f.bh = ceilDiv(f.w, 8<<mh)<<mh, ceilDiv(f.h, 8<<mv)<<mv
	f.dim = 128 << f.groupShift
	f.gw, f.gh = ceilDiv(f.w, f.dim), ceilDiv(f.h, f.dim)
	f.lgw, f.lgh = ceilDiv(f.bw, f.dim), ceilDiv(f.bh, f.dim)
}

func (f *frameHeader) entries() int {
	if f.gw*f.gh == 1 && f.passes == 1 {
		return 1
	}
	return 2 + f.lgw*f.lgh + f.gw*f.gh*f.passes
}

// bracket says which channel sizes a pass holds: shifts from low to high.
func (f *frameHeader) bracket(pass int) (low, high int) {
	top, bottom := 3, 3
	for i := 0; i <= pass; i++ {
		top = bottom
		for j := range f.lastPass {
			if int(f.lastPass[j]) == i {
				bottom = int(f.down[j])
			}
		}
		if i+1 == f.passes {
			bottom = 0
		}
	}
	return bottom, top - 1
}

// readTOC returns where each section is, from the end of the table on.
func readTOC(b *bitReader, n int) (at, size []int) {
	check(n <= 1<<22 && n*12 <= b.left()+64, "the table of contents is too long")
	var order []int
	if b.bool() {
		c := readCodes(b, 8, true)
		r := newReader(c, b, 0)
		order = permutation(b, r, n, 0)
		r.end(b)
	}
	b.align()
	stored := make([]int, n)
	for i := range stored {
		stored[i] = int(b.u32(nbits(10), plus(14, 1024), plus(22, 17408), plus(30, 4211712)))
		b.done()
	}
	b.align()
	at, size = make([]int, n), make([]int, n)
	start := make([]int, n)
	for i, pos := 0, 0; i < n; i++ {
		start[i] = pos
		pos += stored[i]
	}
	for i := range at {
		j := i
		if order != nil {
			j = order[i]
		}
		at[i], size[i] = start[j], stored[j]
	}
	return
}
