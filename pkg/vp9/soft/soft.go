// Package soft decodes VP9 (profiles 0 and 2) in software. It follows the
// VP9 bitstream specification; where that and libvpx differ, libvpx.
//
// A picture's columns of tiles are independent, and its loop filter can
// run on several rows at a time, so Decoder.Run may use several cores.
package soft

import (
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
	out := &Picture{Width: p.Width, Height: p.Height, Depth: p.Depth}
	switch data := p.Data.(type) {
	case *planes[uint8]:
		out.low, out.Color = data, data.color
	case *planes[uint16]:
		out.high, out.Color = data, data.color
	default:
		return damaged("a picture was never decoded")
	}
	return d.Show(out)
}

// Fill makes im of the picture: 8 bits a sample, the chroma interleaved.
func (p *Picture) Fill(im *yuv.Image) {
	stride := (p.Width + 1) &^ 1
	im.Width, im.Height, im.Depth, im.Stride = p.Width, p.Height, 8, stride
	im.Full, im.Matrix = p.Color.Full, p.Color.Matrix
	if n := stride * p.Height; len(im.Y) != n {
		im.Y, im.CbCr = make([]byte, n), make([]byte, stride*((p.Height+1)/2))
	}
	if p.low != nil {
		fill(im, p.low, 0)
	} else {
		fill(im, p.high, p.Depth-8)
	}
}

func fill[T sample](im *yuv.Image, p *planes[T], shift int) {
	for y := range im.Height {
		in, out := p.p[0][y*p.stride[0]:][:im.Width], im.Y[y*im.Stride:][:im.Width]
		if b, ok := any(in).([]uint8); ok {
			copy(out, b)
			continue
		}
		for x, v := range in {
			out[x] = uint8(v >> shift)
		}
	}
	w := im.Stride / 2
	for y := range (im.Height + 1) / 2 {
		cb, cr := p.p[1][y*p.stride[1]:][:w], p.p[2][y*p.stride[2]:][:w]
		out := im.CbCr[y*im.Stride:][:2*w]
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
	color  h26x.Color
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
	resized := e.width != f.Width || e.height != f.Height
	if resized {
		e.resize(f.Width, f.Height)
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

func (e *engine[T]) resize(w, h int) {
	e.width, e.height = w, h
	e.miCols, e.miRows = (w+7)/8, (h+7)/8
	e.superCols, e.superRows = (w+63)/64, (h+63)/64
	e.wide = [3]int{e.miCols * 8, e.miCols * 4, e.miCols * 4}
	e.high = [3]int{e.miRows * 8, e.miRows * 4, e.miRows * 4}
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
		case p == nil && m.w[0] == f.Width && m.h[0] == f.Height:
			p = m
			kept = append(kept, m)
		}
	}
	clear(e.made[len(kept):])
	e.made = kept
	if p == nil {
		p = &planes[T]{}
		stride, rows := e.superCols*64, e.superRows*64
		p.stride = [3]int{stride, stride / 2, stride / 2}
		p.w = [3]int{f.Width, (f.Width + 1) / 2, (f.Width + 1) / 2}
		p.h = [3]int{f.Height, (f.Height + 1) / 2, (f.Height + 1) / 2}
		p.p = [3][]T{make([]T, stride*rows+64), make([]T, stride*rows/4+64), make([]T, stride*rows/4+64)}
		e.made = append(e.made, p)
	}
	p.of, p.color = f.Picture, f.Color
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
