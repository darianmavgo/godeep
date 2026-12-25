package vp9

// Probs are the probabilities a picture's symbols are coded with.
type Probs struct {
	TX8       [2][1]uint8
	TX16      [2][2]uint8
	TX32      [2][3]uint8
	Coef      [4][2][2][6][6][3]uint8 // band 0 has only 3 contexts
	Skip      [3]uint8
	InterMode [7][3]uint8
	Filter    [4][2]uint8
	IsInter   [4]uint8
	CompMode  [5]uint8
	SingleRef [5][2]uint8
	CompRef   [5]uint8
	YMode     [4][9]uint8
	UVMode    [10][9]uint8
	Partition [16][3]uint8

	// Motion vectors.
	Joint    [3]uint8
	Sign     [2]uint8
	Classes  [2][10]uint8
	Class0   [2]uint8
	Bits     [2][10]uint8
	Class0Fr [2][2][3]uint8
	Fr       [2][3]uint8
	Class0HP [2]uint8
	HP       [2]uint8
}

// Counts are how often each symbol came in a picture.
type Counts struct {
	TX8       [2][2]uint32
	TX16      [2][3]uint32
	TX32      [2][4]uint32
	Coef      [4][2][2][6][6][3]uint32 // zero, one, more
	More      [4][2][2][6][6][2]uint32 // whether more coefficients follow: checked, and yes
	Skip      [3][2]uint32
	InterMode [7][4]uint32
	Filter    [4][3]uint32
	IsInter   [4][2]uint32
	CompMode  [5][2]uint32
	SingleRef [5][2][2]uint32
	CompRef   [5][2]uint32
	YMode     [4][10]uint32
	UVMode    [10][10]uint32
	Partition [16][4]uint32

	Joint    [4]uint32
	Sign     [2][2]uint32
	Classes  [2][11]uint32
	Class0   [2][2]uint32
	Bits     [2][10][2]uint32
	Class0Fr [2][2][4]uint32
	Fr       [2][4]uint32
	Class0HP [2][2]uint32
	HP       [2][2]uint32
}

// Contexts is how many contexts a coefficient band has.
func Contexts(band int) int {
	if band == 0 {
		return 3
	}
	return 6
}

// boolDecoder is the arithmetic decoder (9.2) of the compressed header.
type boolDecoder struct {
	b     []byte
	pos   int // in bits
	value uint32
	rng   uint32
	over  bool
}

func newBoolDecoder(b []byte) *boolDecoder {
	d := &boolDecoder{b: b, rng: 255}
	for i := 0; i < 8; i++ {
		d.value = d.value<<1 | d.next()
	}
	if d.bool(128) != 0 { // the marker bit
		d.over = true
	}
	return d
}

func (d *boolDecoder) next() uint32 {
	if d.pos>>3 >= len(d.b) {
		d.over = true
		return 0
	}
	v := d.b[d.pos>>3] >> (7 - d.pos&7) & 1
	d.pos++
	return uint32(v)
}

func (d *boolDecoder) bool(p uint8) uint32 {
	split := 1 + (d.rng-1)*uint32(p)>>8
	v := uint32(0)
	if d.value < split {
		d.rng = split
	} else {
		d.rng -= split
		d.value -= split
		v = 1
	}
	// The encoder pads the data, so bits past its end don't matter until
	// they are needed; they are zeros.
	for d.rng < 128 {
		d.rng <<= 1
		d.value <<= 1
		if d.pos>>3 < len(d.b) {
			d.value |= d.next()
		}
	}
	return v
}

func (d *boolDecoder) literal(n int) int {
	v := 0
	for ; n > 0; n-- {
		v = v<<1 | int(d.bool(128))
	}
	return v
}

// remap is inv_map_table (6.3.5): a few coarse steps first, then the rest.
var remap = func() (t []int) {
	for v := 7; v <= 254; v += 13 {
		t = append(t, v)
	}
	for v := 1; v <= 253; v++ {
		if v%13 != 7 {
			t = append(t, v)
		}
	}
	return append(t, 253)
}()

// update is diff_update_prob (6.3.3).
func (d *boolDecoder) update(p *uint8) {
	if d.bool(252) == 0 {
		return
	}
	var v int
	switch {
	case d.literal(1) == 0:
		v = d.literal(4)
	case d.literal(1) == 0:
		v = d.literal(4) + 16
	case d.literal(1) == 0:
		v = d.literal(5) + 32
	default:
		if v = d.literal(7); v >= 65 {
			v = v<<1 - 65 + d.literal(1)
		}
		v += 64
	}
	*p = moved(*p, remap[min(v, len(remap)-1)])
}

// moved is p after a change by delta.
func moved(p uint8, delta int) uint8 {
	recenter := func(m int) int {
		switch {
		case delta > 2*m:
			return delta
		case delta&1 != 0:
			return m - (delta+1)>>1
		}
		return m + delta>>1
	}
	m := int(p) - 1
	if m<<1 <= 255 {
		return uint8(1 + recenter(m))
	}
	return uint8(255 - recenter(254-m))
}

func (d *boolDecoder) updates(p []uint8) {
	for i := range p {
		d.update(&p[i])
	}
}

// replace is update_mv_prob (6.3.17).
func (d *boolDecoder) replace(p []uint8) {
	for i := range p {
		if d.bool(252) != 0 {
			p[i] = uint8(d.literal(7)<<1 | 1)
		}
	}
}

// compressedHeader (6.3) changes p and completes h.
func compressedHeader(b []byte, h *Header, p *Probs) error {
	d := newBoolDecoder(b)
	h.TXMode = 0
	if !h.Lossless() {
		if h.TXMode = uint32(d.literal(2)); h.TXMode == 3 {
			h.TXMode += uint32(d.literal(1))
		}
	}
	if h.TXMode == TXSelect {
		for i := range p.TX8 {
			d.updates(p.TX8[i][:])
		}
		for i := range p.TX16 {
			d.updates(p.TX16[i][:])
		}
		for i := range p.TX32 {
			d.updates(p.TX32[i][:])
		}
	}
	for t := 0; t <= int(min(h.TXMode, 3)); t++ {
		if d.literal(1) == 0 {
			continue
		}
		for i := range p.Coef[t] {
			for j := range p.Coef[t][i] {
				for k := range p.Coef[t][i][j] {
					for l := 0; l < Contexts(k); l++ {
						d.updates(p.Coef[t][i][j][k][l][:])
					}
				}
			}
		}
	}
	d.updates(p.Skip[:])
	h.ReferenceMode = SingleReference
	if !h.Intra() {
		for i := range p.InterMode {
			d.updates(p.InterMode[i][:])
		}
		if h.Filter == FilterSwitchable {
			for i := range p.Filter {
				d.updates(p.Filter[i][:])
			}
		}
		d.updates(p.IsInter[:])
		if h.SignBias[1] != h.SignBias[0] || h.SignBias[2] != h.SignBias[0] {
			if d.literal(1) != 0 {
				h.ReferenceMode = CompoundReference + uint32(d.literal(1))
			}
		}
		if h.ReferenceMode == ReferenceSelect {
			d.updates(p.CompMode[:])
		}
		if h.ReferenceMode != CompoundReference {
			for i := range p.SingleRef {
				d.updates(p.SingleRef[i][:])
			}
		}
		if h.ReferenceMode != SingleReference {
			d.updates(p.CompRef[:])
		}
		for i := range p.YMode {
			d.updates(p.YMode[i][:])
		}
		for i := range p.Partition {
			d.updates(p.Partition[i][:])
		}
		d.replace(p.Joint[:])
		for i := range p.Sign {
			d.replace(p.Sign[i : i+1])
			d.replace(p.Classes[i][:])
			d.replace(p.Class0[i : i+1])
			d.replace(p.Bits[i][:])
		}
		for i := range p.Fr {
			d.replace(p.Class0Fr[i][0][:])
			d.replace(p.Class0Fr[i][1][:])
			d.replace(p.Fr[i][:])
		}
		if h.HighPrecision {
			for i := range p.HP {
				d.replace(p.Class0HP[i : i+1])
				d.replace(p.HP[i : i+1])
			}
		}
	}
	h.left = 8*len(b) - d.pos
	if d.over {
		return errShort
	}
	return nil
}

// merge is merge_prob (8.4.1): p moves towards how often the first of two
// things came.
func merge(p *uint8, first, second, saturation, factor uint32) {
	n := first + second
	if n == 0 {
		return
	}
	prob := min(max((uint64(first)<<8+uint64(n)>>1)/uint64(n), 1), 255)
	f := int(factor * min(n, saturation) / saturation)
	*p = uint8((int(*p)*(256-f) + int(prob)*f + 128) >> 8)
}

// tree merges the probabilities of a tree's branches (8.4.2). A node is
// two children: another node's index, or ^symbol.
func tree(nodes [][2]int, p []uint8, c []uint32) {
	var sum func(n int) uint32
	sum = func(n int) uint32 {
		if n < 0 {
			return c[^n]
		}
		return sum(nodes[n][0]) + sum(nodes[n][1])
	}
	for i, n := range nodes {
		merge(&p[i], sum(n[0]), sum(n[1]), 20, 128)
	}
}

// The trees (9.3.1). Intra prediction: DC 0, V 1, H 2, D45 3, D135 4,
// D117 5, D153 6, D207 7, D63 8, TM 9. Inter: nearest 0, near 1, zero 2,
// new 3, as the decoder counts them.
var (
	treePair   = [][2]int{{^0, ^1}}
	treeThree  = [][2]int{{^0, 1}, {^1, ^2}}
	treeFour   = [][2]int{{^0, 1}, {^1, 2}, {^2, ^3}}
	treeInter  = [][2]int{{^2, 1}, {^0, 2}, {^1, ^3}}
	treeIntra  = [][2]int{{^0, 1}, {^9, 2}, {^1, 3}, {4, 6}, {^2, 5}, {^4, ^5}, {^3, 7}, {^8, 8}, {^6, ^7}}
	treeClass  = [][2]int{{^0, 1}, {^1, 2}, {3, 4}, {^2, ^3}, {5, 6}, {^4, ^5}, {^6, 7}, {8, 9}, {^7, ^8}, {^9, ^10}}
	saturation = uint32(24) // of coefficients
)

// adapt is the end of a picture (8.4.3, 8.4.4): p are the probabilities
// the context had before it, moved by what was counted in it.
func (p *Probs) adapt(c *Counts, h *Header, afterKey bool) {
	factor := uint32(112)
	if !h.Intra() && afterKey {
		factor = 128
	}
	for t := range p.Coef {
		for i := range p.Coef[t] {
			for j := range p.Coef[t][i] {
				for k := range p.Coef[t][i][j] {
					for l := 0; l < Contexts(k); l++ {
						q, n, m := &p.Coef[t][i][j][k][l], &c.Coef[t][i][j][k][l], &c.More[t][i][j][k][l]
						merge(&q[0], m[1], m[0]-m[1], saturation, factor)
						merge(&q[1], n[0], n[1]+n[2], saturation, factor)
						merge(&q[2], n[1], n[2], saturation, factor)
					}
				}
			}
		}
	}
	if h.Intra() {
		return
	}
	pairs := func(p []uint8, c [][2]uint32) {
		for i := range p {
			tree(treePair, p[i:i+1], c[i][:])
		}
	}
	pairs(p.IsInter[:], c.IsInter[:])
	pairs(p.CompMode[:], c.CompMode[:])
	pairs(p.CompRef[:], c.CompRef[:])
	for i := range p.SingleRef {
		pairs(p.SingleRef[i][:], c.SingleRef[i][:])
	}
	for i := range p.InterMode {
		tree(treeInter, p.InterMode[i][:], c.InterMode[i][:])
	}
	for i := range p.YMode {
		tree(treeIntra, p.YMode[i][:], c.YMode[i][:])
	}
	for i := range p.UVMode {
		tree(treeIntra, p.UVMode[i][:], c.UVMode[i][:])
	}
	for i := range p.Partition {
		tree(treeFour, p.Partition[i][:], c.Partition[i][:])
	}
	pairs(p.Skip[:], c.Skip[:])
	if h.Filter == FilterSwitchable {
		for i := range p.Filter {
			tree(treeThree, p.Filter[i][:], c.Filter[i][:])
		}
	}
	if h.TXMode == TXSelect {
		for i := range p.TX8 {
			tree(treePair, p.TX8[i][:], c.TX8[i][:])
			tree(treeThree, p.TX16[i][:], c.TX16[i][:])
			tree(treeFour, p.TX32[i][:], c.TX32[i][:])
		}
	}
	tree(treeFour, p.Joint[:], c.Joint[:])
	pairs(p.Sign[:], c.Sign[:])
	pairs(p.Class0[:], c.Class0[:])
	for i := range p.Classes {
		tree(treeClass, p.Classes[i][:], c.Classes[i][:])
		pairs(p.Bits[i][:], c.Bits[i][:])
		tree(treeFour, p.Class0Fr[i][0][:], c.Class0Fr[i][0][:])
		tree(treeFour, p.Class0Fr[i][1][:], c.Class0Fr[i][1][:])
		tree(treeFour, p.Fr[i][:], c.Fr[i][:])
	}
	if h.HighPrecision {
		pairs(p.Class0HP[:], c.Class0HP[:])
		pairs(p.HP[:], c.HP[:])
	}
}

// Add adds what another part of the picture counted.
func (c *Counts) Add(o *Counts) {
	sum(c.TX8[:], o.TX8[:])
	sum(c.TX16[:], o.TX16[:])
	sum(c.TX32[:], o.TX32[:])
	for t := range c.Coef {
		for i := range c.Coef[t] {
			for j := range c.Coef[t][i] {
				for k := range c.Coef[t][i][j] {
					sum(c.Coef[t][i][j][k][:], o.Coef[t][i][j][k][:])
					sum(c.More[t][i][j][k][:], o.More[t][i][j][k][:])
				}
			}
		}
	}
	sum(c.Skip[:], o.Skip[:])
	sum(c.InterMode[:], o.InterMode[:])
	sum(c.Filter[:], o.Filter[:])
	sum(c.IsInter[:], o.IsInter[:])
	sum(c.CompMode[:], o.CompMode[:])
	for i := range c.SingleRef {
		sum(c.SingleRef[i][:], o.SingleRef[i][:])
	}
	sum(c.CompRef[:], o.CompRef[:])
	sum(c.YMode[:], o.YMode[:])
	sum(c.UVMode[:], o.UVMode[:])
	sum(c.Partition[:], o.Partition[:])
	for i, n := range o.Joint {
		c.Joint[i] += n
	}
	sum(c.Sign[:], o.Sign[:])
	sum(c.Classes[:], o.Classes[:])
	sum(c.Class0[:], o.Class0[:])
	for i := range c.Bits {
		sum(c.Bits[i][:], o.Bits[i][:])
		sum(c.Class0Fr[i][:], o.Class0Fr[i][:])
	}
	sum(c.Fr[:], o.Fr[:])
	sum(c.Class0HP[:], o.Class0HP[:])
	sum(c.HP[:], o.HP[:])
}

func sum[R [2]uint32 | [3]uint32 | [4]uint32 | [10]uint32 | [11]uint32](to, from []R) {
	for i := range from {
		for j := range len(from[i]) {
			to[i][j] += from[i][j]
		}
	}
}
