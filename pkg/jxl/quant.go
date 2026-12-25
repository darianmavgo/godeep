package jxl

import "math"

// bands says how weights fall with the distance from the lowest frequency.
type bands [3][]float64

// quantiser is one of the ways to give the weights of a kind of block.
type quantiser struct {
	mode  int
	bands bands
	four  bands         // for the blocks of 4×4 in AFV
	by    [3][9]float64 // single numbers
	table []float32
}

const (
	quantUsual = iota
	quantIdentity
	quant2
	quant4
	quant4x8
	quantAFV
	quantDCT
	quantRaw
)

// The size of each table, in blocks: the shorter side and the longer one.
var (
	tableShort = [quantTables]int{1, 1, 1, 1, 2, 4, 1, 1, 2, 1, 1, 8, 4, 16, 8, 32, 16}
	tableLong  = [quantTables]int{1, 1, 1, 1, 2, 4, 2, 4, 4, 1, 1, 8, 8, 16, 16, 32, 32}
)

func large(by, x, y, b float64) quantiser {
	return quantiser{mode: quantDCT, bands: bands{
		{by * x, -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		{by * y, -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		{by * b, -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	}}
}

func square(by float64) quantiser {
	return large(by, 26629.073922049845, 9311.3238710010046, 4992.2486445538634)
}
func oblong(by float64) quantiser {
	return large(by, 23629.073922049845, 8611.3238710010046, 4492.2486445538634)
}

var bands4 = bands{{2200, 0, 0, 0}, {392, 0, 0, 0}, {112, -0.25, -0.25, -0.5}}
var bands4x8 = bands{
	{2198.050556016380522, -0.96269623020744692, -0.76194253026666783, -0.6551140670773547},
	{764.3655248643528689, -0.92630200888366945, -0.9675229603596517, -0.27845290869168118},
	{527.107573587542228, -1.4594385811273854, -1.450082094097871593, -1.5843722511996204},
}

var usual = [quantTables]quantiser{
	{mode: quantDCT, bands: bands{{3150, 0, -0.4, -0.4, -0.4, -2}, {560, 0, -0.3, -0.3, -0.3, -0.3}, {512, -2, -1, 0, -1, -2}}},
	{mode: quantIdentity, by: [3][9]float64{{280, 3160, 3160}, {60, 864, 864}, {18, 200, 200}}},
	{mode: quant2, by: [3][9]float64{{3840, 2560, 1280, 640, 480, 300}, {960, 640, 320, 180, 140, 120}, {640, 320, 128, 64, 32, 16}}},
	{mode: quant4, bands: bands4, by: [3][9]float64{{1, 1}, {1, 1}, {1, 1}}},
	{mode: quantDCT, bands: bands{
		{8996.8725711814115328, -1.3000777393353804, -0.49424529824571225, -0.439093774457103443, -0.6350101832695744, -0.90177264050827612, -1.6162099239887414},
		{3191.48366296844234752, -0.67424582104194355, -0.80745813428471001, -0.44925837484843441, -0.35865440981033403, -0.31322389111877305, -0.37615025315725483},
		{1157.50408145487200256, -2.0531423165804414, -1.4, -0.50687130033378396, -0.42708730624733904, -1.4856834539296244, -4.9209142884401604},
	}},
	{mode: quantDCT, bands: bands{
		{15718.40830982518931456, -1.025, -0.98, -0.9012, -0.4, -0.48819395464, -0.421064, -0.27},
		{7305.7636810695983104, -0.8041958212306401, -0.7633036457487539, -0.55660379990111464, -0.49785304658857626, -0.43699592683512467, -0.40180866526242109, -0.27321683125358037},
		{3803.53173721215041536, -3.060733579805728, -2.0413270132490346, -2.0235650159727417, -0.5495389509954993, -0.4, -0.4, -0.3},
	}},
	{mode: quantDCT, bands: bands{
		{7240.7734393502, -0.7, -0.7, -0.2, -0.2, -0.2, -0.5},
		{1448.15468787004, -0.5, -0.5, -0.5, -0.2, -0.2, -0.2},
		{506.854140754517, -1.4, -0.2, -0.5, -0.5, -1.5, -3.6},
	}},
	{mode: quantDCT, bands: bands{
		{16283.2494710648897, -1.7812845336559429, -1.6309059012653515, -1.0382179034313539, -0.85, -0.7, -0.9, -1.2360638576849587},
		{5089.15750884921511936, -0.320049391452786891, -0.35362849922161446, -0.3034, -0.61, -0.5, -0.5, -0.6},
		{3397.77603275308720128, -0.321327362693153371, -0.34507619223117997, -0.7034, -0.9, -1, -1, -1.1754605576265209},
	}},
	{mode: quantDCT, bands: bands{
		{13844.97076442300573, -0.971138, -0.658, -0.42026, -0.22712, -0.2206, -0.226, -0.6},
		{4798.964084220744293, -0.61125308982767057, -0.83770786552491361, -0.79014862079498627, -0.2692727459704829, -0.38272769465388551, -0.22924222653091453, -0.20719098826199578},
		{1807.236946760964614, -1.2, -1.2, -0.7, -0.7, -0.7, -0.4, -0.5},
	}},
	{mode: quant4x8, bands: bands4x8, by: [3][9]float64{{1}, {1}, {1}}},
	{mode: quantAFV, bands: bands4x8, four: bands4, by: [3][9]float64{
		{3072, 3072, 256, 256, 256, 414, 0, 0, 0},
		{1024, 1024, 50, 50, 50, 58, 0, 0, 0},
		{384, 384, 12, 12, 12, 22, -0.25, -0.25, -0.25},
	}},
	square(0.9), oblong(0.65), square(1.8), oblong(1.3), square(3.6), oblong(2.6),
}

const nearZero = 1e-8

func readBands(b *bitReader) (l bands) {
	n := int(b.read(4)) + 1
	for c := range l {
		l[c] = make([]float64, n)
		for i := range l[c] {
			l[c][i] = float64(b.f16())
		}
		check(l[c][0] >= nearZero, "a weight is too small")
		l[c][0] *= 64
	}
	return
}

func readQuantiser(b *bitReader, f *frame, which, stream int) quantiser {
	q := quantiser{mode: int(b.read(3))}
	one := tableShort[which]*tableLong[which] == 1
	check(one || q.mode >= quantDCT, "a table is of the wrong kind")
	get := func(n int, by float64) {
		for c := range q.by {
			for i := range n {
				v := float64(b.f16())
				check(math.Abs(v) >= nearZero, "a weight is too small")
				q.by[c][i] = v * by
			}
		}
	}
	switch q.mode {
	case quantIdentity:
		get(3, 64)
	case quant2:
		get(6, 64)
	case quant4:
		get(2, 1)
		q.bands = readBands(b)
	case quant4x8:
		get(1, 1)
		q.bands = readBands(b)
	case quantAFV:
		for c := range q.by {
			for i := range 9 {
				q.by[c][i] = float64(b.f16())
				if i < 6 {
					q.by[c][i] *= 64
				}
			}
		}
		q.bands = readBands(b)
		q.four = readBands(b)
	case quantDCT:
		q.bands = readBands(b)
	case quantRaw:
		by := b.f16()
		check(by >= nearZero, "a weight is too small")
		w, h := 8*tableShort[which], 8*tableLong[which]
		list := []*channel{{w: w, h: h}, {w: w, h: h}, {w: w, h: h}}
		decodeImage(b, list, stream, f.tree, 8)
		for _, c := range list {
			for _, v := range c.pix {
				check(v > 0, "a weight is too small")
				q.table = append(q.table, by*float32(v))
			}
		}
	}
	return q
}

func bandStep(v float64) float64 {
	if v > 0 {
		return 1 + v
	}
	return 1 / (1 - v)
}

func (l bands) steps(c int) []float64 {
	out := make([]float64, len(l[c]), len(l[c])+1)
	for i, v := range l[c] {
		if i > 0 {
			v = out[i-1] * bandStep(v)
		}
		check(v >= nearZero, "a weight is too small")
		out[i] = v
	}
	return out
}

func between(at float64, s []float64) float64 {
	i := int(at)
	if i+1 >= len(s) {
		return s[len(s)-1]
	}
	return s[i] * math.Pow(s[i+1]/s[i], at-float64(i))
}

func (l bands) weights(rows, cols int) []float64 {
	out := make([]float64, 0, 3*rows*cols)
	for c := range l {
		s := l.steps(c)
		scale := float64(len(s)-1) / (math.Sqrt2 + 1e-6)
		for y := range rows {
			dy := float64(y) * scale / float64(rows-1)
			for x := range cols {
				dx := float64(x) * scale / float64(cols-1)
				out = append(out, between(math.Hypot(dx, dy), s))
			}
		}
	}
	return out
}

// weights makes the table for blocks of the given size: what a number in the
// file is to be multiplied by.
func (q *quantiser) weights(which int) []float32 {
	if q.mode == quantRaw {
		return q.table
	}
	rows, cols := 8*tableShort[which], 8*tableLong[which]
	n := rows * cols
	w := make([]float64, 3*n)
	var four, eight []float64
	switch q.mode {
	case quantDCT:
		w = q.bands.weights(rows, cols)
	case quant4:
		four = q.bands.weights(4, 4)
	case quant4x8:
		eight = q.bands.weights(4, 8)
	case quantAFV:
		four, eight = q.four.weights(4, 4), q.bands.weights(4, 8)
	}
	for c := range 3 {
		v, by := w[c*n:][:n], &q.by[c]
		switch q.mode {
		case quantIdentity:
			for i := range v {
				v[i] = by[0]
			}
			v[1], v[8], v[9] = by[1], by[1], by[2]
		case quant2:
			for i := range v {
				x, y := i%8, i/8
				k := 0
				for s := 4; s > 0; s /= 2 {
					if x >= s || y >= s {
						k = map[int]int{4: 4, 2: 2, 1: 0}[s]
						if x >= s && y >= s {
							k++
						}
						break
					}
				}
				v[i] = by[k]
			}
			v[0] = 1
		case quant4:
			for i := range v {
				v[i] = four[c*16+i/16*4+i%8/2]
			}
			v[1] /= by[0]
			v[8] /= by[0]
			v[9] /= by[1]
		case quant4x8:
			for i := range v {
				v[i] = eight[c*32+i/16*8+i%8]
			}
			v[8] /= by[0]
		case quantAFV:
			const low, high = 0.8517778890324296, 12.97166202570235 - 0.8517778890324296 + 1e-6
			far := [16]float64{
				0, 0, low, 5.37778436506804,
				0, 0, 4.734747904497923, 5.449245381693219,
				1.6598270267479331, 4, 7.275749096817861, 10.423227632456525,
				2.662932286148962, 7.630657783650829, 8.962388608184032, 12.97166202570235,
			}
			s := bands{by[5:9]}.steps(0)
			v[0], v[8], v[1], v[16], v[2], v[18] = 1, by[0], by[1], by[2], by[3], by[4]
			for i, d := range far {
				if d > 0 {
					v[i/4*16+i%4*2] = between((d-low)*3/high, s)
				}
			}
			for i := 1; i < 32; i++ {
				v[(2*(i/8)+1)*8+i%8] = eight[c*32+i]
			}
			for i := 1; i < 16; i++ {
				v[i/4*16+i%4*2+1] = four[c*16+i]
			}
		}
	}
	out := make([]float32, len(w))
	for i, v := range w {
		check(v >= nearZero && v <= 1/nearZero, "a weight is out of range")
		out[i] = float32(1 / v)
	}
	return out
}
