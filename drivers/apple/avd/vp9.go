package avd

import (
	"encoding/binary"

	"github.com/darianmavgo/puremedia/h26x"
	"github.com/darianmavgo/puremedia/vp9"
)

const (
	codecVP9 = 2 << 24
	featVP9  = 1 << 17

	vp9ProbBytes  = 1905
	vp9CountBytes = 12252
)

// vp9Scratch are the buffers the decoder keeps neighbouring blocks in, the
// last picture's segments and motion vectors, and what it counts.
type vp9Scratch struct {
	azLeft, aboveInfo, ipAbove, lfAbove, lfLeftInfo, lfLeft, motion, segments, counts, probs uint64
}

// vp9Motion is how much the last picture's motion vectors take. Linux calls
// them colour.
func vp9Motion(w, h int) int { return up(w, 16) / 16 * (up(h, 64) / 64) * 144 }

// vp9Header (after Linux's avd-vp9.c) is the picture's first segment.
func vp9Header(f *vp9.Frame, s vp9Scratch, at func(*vp9.Picture) *target) []uint32 {
	p := new(program)
	t := at(f.Picture)
	dims := uint32(f.Height-1)<<16 | uint32(f.Width-1)
	p.push(opHeader | hdrDecomp | bit(f.Intra(), 13))
	p.push(codecVP9)
	p.push(dims, 0, dims)
	depth := uint32(f.Depth - 8)
	p.push(1<<24 | depth<<19 | depth<<15 | 3<<11 | min(f.TXMode, 3)<<7 | bit(f.TXMode == vp9.TXSelect, 0))
	p.push(vp9Flags(f))
	for i := range f.Seg.On {
		on, v := &f.Seg.On[i], &f.Seg.Value[i]
		p.push(bit(on[0], 21) | field(v[0], 12, 9) | bit(on[1], 11) | field(v[1], 4, 7) | bit(on[2], 3) | field(v[2], 1, 2) | bit(on[3], 0))
	}
	p.push(featVP9, 0, 0)
	for _, a := range []uint64{s.counts, s.probs, s.aboveInfo, s.segments, s.segments, s.motion, s.motion} {
		p.addr(a)
	}
	p.push(f.QIndex<<15 | field(f.DeltaYDC, 10, 5) | field(f.DeltaUV, 5, 5) | field(f.DeltaUVAC, 0, 5))
	var ref [4]int32
	var mode [2]int32
	if f.Deltas {
		ref, mode = f.RefDeltas, f.ModeDeltas
	}
	p.push(f.Sharpness<<28 | field(ref[0], 21, 7) | field(ref[1], 14, 7) | field(ref[2], 7, 7) | field(ref[3], 0, 7))
	p.push(f.Level<<14 | field(mode[0], 7, 7) | field(mode[1], 0, 7))
	p.push(0, 0)
	for _, a := range []uint64{s.ipAbove, s.lfAbove, 0, s.lfLeft, s.lfLeftInfo, s.azLeft} {
		p.addr(a)
	}
	p.push(0)
	p.compressed(t)
	p.push(0)
	p.addr(t.y)
	p.push(uint32(t.stride) >> 4)
	p.addr(t.uv)
	p.push(uint32(t.stride) >> 4)
	p.push(0, dims)
	if f.Intra() {
		return p.w
	}
	p.push(0, 0, 0)
	for _, r := range f.Refs {
		p.push(refConst)
		p.push(uint32(r.Height-1)<<16 | uint32(r.Width-1))
		p.push(uint32(r.Width<<14/f.Width)<<16 | uint32(r.Height<<14/f.Height))
		p.compressed(at(r))
	}
	return p.w
}

func vp9Flags(f *vp9.Frame) uint32 {
	last, golden, alt := f.Refs[0], f.Refs[1], f.Refs[2]
	// The first reference that is the same picture, as Linux has it.
	selGolden, selAlt := uint32(2), uint32(3)
	if golden == last {
		selGolden = 1
	}
	if alt == golden {
		selAlt = 2
		if alt == last {
			selAlt = 1
		}
	}
	return 1 | selGolden<<4 | selAlt<<8 |
		bit(f.SignBias[0], 3) | bit(f.SignBias[1], 7) | bit(f.SignBias[2], 11) |
		f.ReferenceMode<<12 | bit(f.Parallel, 14) | bit(f.RefreshCtx, 15) | f.Filter<<16 |
		bit(f.HighPrecision, 19) | bit(f.Resilient, 20) | bit(f.PrevMotion, 21) |
		bit(f.Seg.Absolute, 22) |
		// Linux wants new feature data too for this one, which the standard
		// doesn't.
		bit(f.Seg.Temporal, 23) |
		bit(f.Seg.UpdateMap, 24) | bit(f.Seg.Enabled, 25) | bit(f.ResetSegments, 26)
}

// vp9Tiles gives a segment for each tile of the data at bus.
func vp9Tiles(f *vp9.Frame, bus uint64) (segments [][]uint32) {
	for _, t := range f.Tiles {
		a := bus + uint64(t.Offset)
		segments = append(segments, []uint32{
			opCoded | uint32(a>>32), uint32(a), uint32(t.Size),
			opSliceDim | uint32(t.Y0)<<12 | uint32(t.X0),
			uint32(t.Col&15)<<24 | uint32(t.Y1-1)<<12 | uint32(t.X1-1)})
	}
	return segments
}

// vp9Probs lays the probabilities out as the decoder reads them.
func vp9Probs(f *vp9.Frame) []byte {
	p := &f.Probs
	b := make([]byte, 0, vp9ProbBytes)
	add := func(v ...uint8) { b = append(b, v...) }
	add(f.Seg.TreeProbs[:]...)
	add(f.Seg.PredProbs[:]...)
	for i := range p.TX8 {
		add(p.TX8[i][:]...)
	}
	for i := range p.TX16 {
		add(p.TX16[i][:]...)
	}
	for i := range p.TX32 {
		add(p.TX32[i][:]...)
	}
	for t := range p.Coef {
		for i := range p.Coef[t] {
			for j := range p.Coef[t][i] {
				for k := range p.Coef[t][i][j] {
					for l := 0; l < vp9.Contexts(k); l++ {
						add(p.Coef[t][i][j][k][l][:]...)
					}
				}
			}
		}
	}
	add(p.Skip[:]...)
	for i := range p.InterMode {
		add(p.InterMode[i][:]...)
	}
	for i := range p.Filter {
		add(p.Filter[i][:]...)
	}
	add(p.IsInter[:]...)
	add(p.CompMode[:]...)
	for i := range p.SingleRef {
		add(p.SingleRef[i][:]...)
	}
	add(p.CompRef[:]...)
	for i := range p.YMode {
		add(p.YMode[i][:]...)
	}
	uv, partition := &p.UVMode, &p.Partition
	if f.Intra() {
		uv, partition = &vp9.KeyUVMode, &vp9.KeyPartition
	}
	for i := range uv {
		add(uv[i][:]...)
	}
	for i := range partition {
		add(partition[i][:]...)
	}
	add(p.Joint[:]...)
	for i := range p.Sign {
		add(p.Sign[i])
		add(p.Classes[i][:]...)
		add(p.Class0[i])
		add(p.Bits[i][:]...)
	}
	for i := range p.Fr {
		add(p.Class0Fr[i][0][:]...)
		add(p.Class0Fr[i][1][:]...)
		add(p.Fr[i][:]...)
	}
	for i := range p.HP {
		add(p.Class0HP[i], p.HP[i])
	}
	return b
}

// vp9Counts reads what the decoder counted.
func vp9Counts(b []byte, c *vp9.Counts) {
	n := 4 // padding
	get := func(v []uint32) {
		for i := range v {
			v[i] = binary.LittleEndian.Uint32(b[n:])
			n += 4
		}
	}
	for i := range c.TX8 {
		get(c.TX8[i][:])
	}
	for i := range c.TX16 {
		get(c.TX16[i][:])
	}
	for i := range c.TX32 {
		get(c.TX32[i][:])
	}
	coefs := func(each func(t, i, j, k, l int)) {
		for t := range c.Coef {
			for i := range c.Coef[t] {
				for j := range c.Coef[t][i] {
					for k := range c.Coef[t][i][j] {
						for l := 0; l < vp9.Contexts(k); l++ {
							each(t, i, j, k, l)
						}
					}
				}
			}
		}
	}
	coefs(func(t, i, j, k, l int) { get(c.More[t][i][j][k][l][:1]) })
	coefs(func(t, i, j, k, l int) {
		get(c.Coef[t][i][j][k][l][:])
		get(c.More[t][i][j][k][l][1:])
	})
	for i := range c.Skip {
		get(c.Skip[i][:])
	}
	for i := range c.InterMode {
		get(c.InterMode[i][:])
	}
	for i := range c.Filter {
		get(c.Filter[i][:])
	}
	for i := range c.IsInter {
		get(c.IsInter[i][:])
	}
	for i := range c.CompMode {
		get(c.CompMode[i][:])
	}
	for i := range c.SingleRef {
		get(c.SingleRef[i][0][:])
		get(c.SingleRef[i][1][:])
	}
	for i := range c.CompRef {
		get(c.CompRef[i][:])
	}
	for i := range c.YMode {
		get(c.YMode[i][:])
	}
	for i := range c.UVMode {
		get(c.UVMode[i][:])
	}
	for i := range c.Partition {
		get(c.Partition[i][:])
	}
	get(c.Joint[:])
	for i := range c.Sign {
		get(c.Sign[i][:])
		get(c.Classes[i][:])
		get(c.Class0[i][:])
		for j := range c.Bits[i] {
			get(c.Bits[i][j][:])
		}
	}
	for i := range c.Fr {
		get(c.Class0Fr[i][0][:])
		get(c.Class0Fr[i][1][:])
		get(c.Fr[i][:])
	}
	for i := range c.HP {
		get(c.Class0HP[i][:])
		get(c.HP[i][:])
	}
}

// NewVP9Decoder starts a VP9 stream; Decode takes a container's packets.
func (c *Codec) NewVP9Decoder(show func(*Image) error) *Decoder {
	d := &Decoder{c: c, show: show, now: true}
	var s vp9Scratch
	st := &vp9.Stream{Show: func(p *vp9.Picture) error { return d.show(d.image(p.Data)) }}
	at := func(p *vp9.Picture) *target { return &p.Data.(*picture).target }
	type size struct {
		w, h, depth int
		color       h26x.Color
	}
	st.Decode = func(f *vp9.Frame) error {
		w, h, depth := up(f.Width, 64), up(f.Height, 64), f.Depth
		if err := d.setup(size{f.Width, f.Height, depth, f.Color}, 1, f.Width, f.Height, depth, depth, 0, [4]int{}, f.Color, []area{
			{&s.probs, vp9ProbBytes}, {&s.counts, vp9CountBytes}, {&s.motion, vp9Motion(w, h)},
			// 16 columns of tiles at most. Linux's segments are w/8*24, too
			// little for a map; what the decoder needs isn't known.
			{&s.ipAbove, w/16*4*depth + 15*128}, {&s.lfAbove, w / 8 * 16 * depth}, {&s.segments, w/8*24 + w/8*h/8},
			{&s.lfLeft, h / 8 * 16 * depth}, {&s.lfLeftInfo, h / 64 * 16},
			{&s.azLeft, depth*36*h/8 + depth*18*h/16}, {&s.aboveInfo, w/64*288 + 15*128}}); err != nil {
			return err
		}
		probs, counts := d.scratch[0], d.scratch[1] // as listed above
		copy(probs.Bytes, vp9Probs(f))
		x, err := d.room(f.Picture)
		if err != nil {
			return err
		}
		f.Picture.Data = x
		bus, err := d.load([][]byte{f.Data})
		if err != nil {
			return err
		}
		tiles := vp9Tiles(f, bus[0])
		if err := c.submit(d.ctx, &job{queue: vp9Queue, draws: len(tiles), segments: append([][]uint32{vp9Header(f, s, at)}, tiles...)}); err != nil {
			return err
		}
		if f.Adapt {
			b := make([]byte, vp9CountBytes)
			copy(b, counts.Bytes)
			vp9Counts(b, &f.Counts)
		}
		return nil
	}
	d.feed, d.flush = st.Feed, func() error { return nil }
	d.reset = func() error { st.Reset(); return nil }
	return d
}
