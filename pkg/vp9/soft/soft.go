// Package soft decodes VP9 in software. It follows the
// VP9 bitstream specification; where that and libvpx differ, libvpx.
//
// A picture's columns of tiles are independent, and its loop filter can
// run on several rows at a time, so Decoder.Run may use several cores.
package soft

import (
	"encoding/binary"
	"fmt"
	"sync/atomic"

	"godeep/pkg/h26x"
	"godeep/pkg/vp9"
	"godeep/pkg/yuv"
)

// The largest pictures: level 6.2's.
const (
	mostSamples = 35651584
	mostWide    = 16384
)

// Decoder decodes one stream. Damaged data gives an error, after which it
// can go on with a key picture.
type Decoder struct {
	// Show takes pictures in display order; they are only valid until it
	// returns.
	Show func(*Picture) error
	// Run calls f for 0 to n, on several goroutines if it can, and returns
	// when all are done. It has to begin them in order. Nil runs them here.
	Run func(n int, f func(i int))

	stream vp9.Stream
	low    engine[uint8]
	high   engine[uint16]
}

// Picture is a decoded picture.
type Picture struct {
	Width, Height, Depth int
	Color                h26x.Color
	SubX, SubY           int  // vp9.Header's
	RGB                  bool // the same

	low  *planes[uint8]
	high *planes[uint16]
}

// Decode takes one packet of a container.
func (d *Decoder) Decode(b []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = failure(r)
		}
		if err != nil {
			d.Reset()
		}
	}()
	d.stream.AllChroma = true
	d.stream.Decode = d.picture
	d.stream.Show = d.show
	return d.stream.Feed(b)
}

// Reset forgets everything. The stream goes on with a key picture.
func (d *Decoder) Reset() { d.stream.Reset() }

func failure(r any) error {
	if err, ok := r.(damaged); ok {
		return err
	}
	return fmt.Errorf("vp9: damaged: %v", r)
}

func (d *Decoder) picture(f *vp9.Frame) error {
	if f.Width > mostWide || f.Height > mostWide || f.Width*f.Height > mostSamples {
		return fmt.Errorf("vp9: a picture of %dx%d is too large", f.Width, f.Height)
	}
	run := d.Run
	if run == nil {
		run = func(n int, f func(int)) {
			for i := range n {
				f(i)
			}
		}
	}
	if f.Depth == 8 {
		if d.low.filter == nil {
			d.low.filter, d.low.copy = filterBytes, copyBytes
		}
		return d.low.decode(f, run)
	}
	d.high.filter, d.high.copy = filterWords(1<<f.Depth-1), copyWords
	return d.high.decode(f, run)
}

func (d *Decoder) show(p *vp9.Picture) error {
	out := &Picture{Width: p.Width, Height: p.Height, Depth: p.Depth, SubX: p.SubX, SubY: p.SubY}
	switch data := p.Data.(type) {
	case *planes[uint8]:
		out.low, out.Color, out.RGB = data, data.color, data.rgb
	case *planes[uint16]:
		out.high, out.Color, out.RGB = data, data.color, data.rgb
	default:
		return damaged("a picture was never decoded")
	}
	return d.Show(out)
}

// Fill makes im of the picture: 8 bits a sample, the chroma interleaved.
func (p *Picture) Fill(im *yuv.Image) { p.fill(im, 8) }

// FillAll is Fill with all bits of the samples.
func (p *Picture) FillAll(im *yuv.Image) { p.fill(im, p.Depth) }

func (p *Picture) fill(im *yuv.Image, depth int) {
	im.Make(p.Width, p.Height, depth, p.SubX == 0, p.SubY == 0)
	im.Full, im.Matrix, im.RGB = p.Color.Full, p.Color.Matrix, p.RGB
	if p.low != nil {
		fill(im, p.low, 0)
	} else {
		fill(im, p.high, p.Depth-8)
	}
}

func fill[T sample](im *yuv.Image, p *planes[T], shift int) {
	put := func(out []byte, x int, v T) { out[x] = uint8(v >> shift) }
	if im.Depth > 8 {
		put = func(out []byte, x int, v T) { binary.LittleEndian.PutUint16(out[2*x:], uint16(v)<<(8-shift)) }
	}
	for y := range im.Height {
		in, out := p.p[0][y*p.stride[0]:][:im.Width], im.Y[y*im.Stride:][:im.Stride]
		if b, ok := any(in).([]uint8); ok {
			copy(out, b)
			continue
		}
		for x, v := range in {
			put(out, x, v)
		}
	}
	stride, w := im.ChromaStride(), im.ChromaColumns()
	for y := range im.ChromaRows() {
		cb, cr := p.p[1][y*p.stride[1]:][:w], p.p[2][y*p.stride[2]:][:w]
		out := im.CbCr[y*stride:][:stride]
		if im.Depth > 8 {
			for x, v := range cb {
				put(out, 2*x, v)
				put(out, 2*x+1, cr[x])
			}
			continue
		}
		for x, v := range cb {
			out[2*x], out[2*x+1] = uint8(v>>shift), uint8(cr[x]>>shift)
		}
	}
}

// planes are a picture's samples. Their rows have room for whole blocks of
// 64x64, and the last a little more.
type planes[T sample] struct {
	p      [3][]T
	stride [3]int
	w, h   [3]int
	subX   int
	subY   int
	color  h26x.Color
	rgb    bool
	of     *vp9.Picture
}

// engine decodes pictures of samples of type T.
type engine[T sample] struct {
	filter func(dst []T, ds int, src []T, ss, step int, k *kernel, w, h int, avg bool)
	copy   func(dst []T, ds int, src []T, ss, w, h int, avg bool)

	made []*planes[T] // those in use, and those to use again

	width, height  int
	miCols, miRows int // in 8x8 blocks
	superCols      int // in 64x64 blocks
	superRows      int
	wide, high     [3]int // samples of whole 8x8 blocks
	subX, subY     [3]int // 1 for planes of half the columns, rows

	infos, oldInfos       []info
	smalls                [][2][2]vector // of blocks below 8x8: the vectors of the second and third 4x4
	segments, oldSegments []uint8

	aboveParts []uint8
	aboveSome  [3][]uint8
	aboveModes []uint8

	// Of the picture:
	pic      *planes[T]
	refs     [3]*planes[T]
	scales   [3]scale
	fixed    int8 // the reference all pairs have
	varied   [2]int8
	quants   [8][2][2]int32
	levels   [8][4][2]uint8
	limits   [64]limits
	marks    []marks
	shift    uint
	lossless bool
	tiles    []*tile[T]
}

func (e *engine[T]) decode(f *vp9.Frame, run func(int, func(int))) error {
	resized := e.width != f.Width || e.height != f.Height || e.subX[1] != f.SubX || e.subY[1] != f.SubY
	if resized {
		e.resize(f.Width, f.Height, f.SubX, f.SubY)
	}
	if resized || f.Intra() || f.Resilient {
		clear(e.oldSegments)
	}
	clear(e.aboveParts)
	clear(e.aboveModes)
	for i := range e.aboveSome {
		clear(e.aboveSome[i])
	}
	e.pic = e.picture(f)
	f.Picture.Data = e.pic
	for i, r := range f.Refs {
		if r == nil {
			continue
		}
		p, ok := r.Data.(*planes[T])
		if !ok {
			return damaged("a reference was never decoded")
		}
		e.refs[i], e.scales[i] = p, scaleOf(p.w[0], p.h[0], f.Width, f.Height)
	}
	switch s := f.SignBias; {
	case s[0] == s[1]:
		e.fixed, e.varied = 3, [2]int8{1, 2}
	case s[0] == s[2]:
		e.fixed, e.varied = 2, [2]int8{1, 3}
	default:
		e.fixed, e.varied = 1, [2]int8{2, 3}
	}
	e.shift = uint(f.Depth - 8)
	e.lossless = f.Lossless()
	e.tables(f)

	cols := 1 << f.TileCols
	for len(e.tiles) < cols {
		e.tiles = append(e.tiles, &tile[T]{e: e})
	}
	var failed atomic.Pointer[error]
	guard := func() {
		if r := recover(); r != nil {
			err := failure(r)
			failed.CompareAndSwap(nil, &err)
		}
	}
	run(cols, func(i int) {
		defer guard()
		t := e.tiles[i]
		t.f, t.depth, t.top = f, f.Depth, 1<<f.Depth-1
		if t.counts = &t.own; f.Adapt {
			t.own = vp9.Counts{}
		}
		for row := range 1 << f.TileRows {
			t.decode(&f.Tiles[row*cols+i])
		}
	})
	if err := failed.Load(); err != nil {
		return *err
	}
	if f.Adapt {
		for _, t := range e.tiles[:cols] {
			f.Counts.Add(&t.own)
		}
	}

	if f.Level > 0 {
		e.smoothAll(run, guard)
		if err := failed.Load(); err != nil {
			return *err
		}
	}
	e.infos, e.oldInfos = e.oldInfos, e.infos
	if f.Seg.Enabled {
		e.segments, e.oldSegments = e.oldSegments, e.segments
	}
	return nil
}

// smoothAll filters the picture. guard is deferred where run calls.
func (e *engine[T]) smoothAll(run func(int, func(int)), guard func()) {
	// A row can go on when the one above is a block further.
	done := make([]chan struct{}, e.superRows)
	for i := range done {
		done[i] = make(chan struct{}, e.superCols)
	}
	run(e.superRows, func(row int) {
		defer close(done[row])
		defer guard()
		for col := range e.superCols {
			if row > 0 && col+1 < e.superCols {
				if col == 0 {
					<-done[row-1]
				}
				<-done[row-1]
			} else if row > 0 && col == 0 {
				<-done[row-1]
			}
			e.smooth(row*8, col*8)
			done[row] <- struct{}{}
		}
	})
}

func (e *engine[T]) resize(w, h, subX, subY int) {
	e.subX, e.subY = [3]int{0, subX, subX}, [3]int{0, subY, subY}
	e.width, e.height = w, h
	e.miCols, e.miRows = (w+7)/8, (h+7)/8
	e.superCols, e.superRows = (w+63)/64, (h+63)/64
	e.wide = [3]int{e.miCols * 8, e.miCols * 8 >> subX, e.miCols * 8 >> subX}
	e.high = [3]int{e.miRows * 8, e.miRows * 8 >> subY, e.miRows * 8 >> subY}
	n := e.miCols * e.miRows
	e.infos, e.oldInfos = make([]info, n), make([]info, n)
	e.smalls = make([][2][2]vector, n)
	e.segments, e.oldSegments = make([]uint8, n), make([]uint8, n)
	e.aboveParts = make([]uint8, e.superCols*8)
	e.aboveModes = make([]uint8, e.superCols*16)
	for i := range e.aboveSome {
		e.aboveSome[i] = make([]uint8, e.superCols*16)
	}
	e.marks = make([]marks, e.superCols*e.superRows)
}

// picture finds the samples for f, or makes them.
func (e *engine[T]) picture(f *vp9.Frame) *planes[T] {
	var p *planes[T]
	kept := e.made[:0]
	for _, m := range e.made {
		switch {
		case m.of.Busy():
			kept = append(kept, m)
		case p == nil && m.w[0] == f.Width && m.h[0] == f.Height && m.subX == f.SubX && m.subY == f.SubY:
			p = m
			kept = append(kept, m)
		}
	}
	clear(e.made[len(kept):])
	e.made = kept
	if p == nil {
		p = &planes[T]{subX: f.SubX, subY: f.SubY}
		for i := range p.p {
			x, y := e.subX[i], e.subY[i]
			p.stride[i] = e.superCols * 64 >> x
			p.w[i], p.h[i] = (f.Width+x)>>x, (f.Height+y)>>y
			p.p[i] = make([]T, p.stride[i]*(e.superRows*64>>y)+64)
		}
		e.made = append(e.made, p)
	}
	p.of, p.color, p.rgb = f.Picture, f.Color, f.RGB
	return p
}

// tables works out what depends on the segment: the quantizers (8.6.1) and
// the loop filter's levels (8.8.1).
func (e *engine[T]) tables(f *vp9.Frame) {
	dc, ac := &dc8Bits, &ac8Bits
	switch f.Depth {
	case 10:
		dc, ac = &dc10Bits, &ac10Bits
	case 12:
		dc, ac = &dc12Bits, &ac12Bits
	}
	clear(e.marks)
	e.limits = limitsOf(f.Sharpness)
	between := func(v, most int32) int32 { return min(max(v, 0), most) }
	for i := range e.quants {
		q, level := int32(f.QIndex), int32(f.Level)
		if s := &f.Seg; s.Enabled {
			value := func(feature int, v, most int32) int32 {
				if !s.On[i][feature] {
					return v
				}
				if s.Absolute {
					return between(s.Value[i][feature], most)
				}
				return between(v+s.Value[i][feature], most)
			}
			q, level = value(0, q, 255), value(1, level, 63)
		}
		at := func(t *[256]uint16, delta int32) int32 { return int32(t[between(q+delta, 255)]) }
		e.quants[i] = [2][2]int32{{at(dc, f.DeltaYDC), at(ac, 0)}, {at(dc, f.DeltaUV), at(ac, f.DeltaUVAC)}}
		for ref := range e.levels[i] {
			for mode := range e.levels[i][ref] {
				v := level
				if f.Deltas {
					v += f.RefDeltas[ref] << (level >> 5)
					if ref > 0 {
						v += f.ModeDeltas[mode] << (level >> 5)
					}
					v = between(v, 63)
				}
				e.levels[i][ref][mode] = uint8(v)
			}
		}
	}
}

func (t *tile[T]) decode(at *vp9.Tile) {
	e := t.e
	if at.Y0 >= at.Y1 || at.X0 >= at.X1 {
		return
	}
	if !t.r.start(t.f.Data[at.Offset:][:at.Size]) {
		panic(damaged("a tile's beginning"))
	}
	t.colStart, t.colEnd = at.X0*8, min(at.X1*8, e.miCols)
	for row := at.Y0 * 8; row < min(at.Y1*8, e.miRows); row += 8 {
		t.leftParts, t.leftSome, t.leftModes = [8]uint8{}, [3][16]uint8{}, [16]uint8{}
		for col := t.colStart; col < t.colEnd; col += 8 {
			t.partition(row, col, 3)
		}
	}
}
