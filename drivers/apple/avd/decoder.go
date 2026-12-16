package avd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
	"godeep/pkg/h264"
	"godeep/pkg/h265"
	"godeep/pkg/h26x"
	"godeep/pkg/yuv"
)

// Image is a decoded picture, which the receiver may keep.
type Image = yuv.Image

// Decoder decodes one stream. One goroutine uses it.
type Decoder struct {
	c    *Codec
	show func(*Image) error
	ctx  context.Context // of the call in progress
	at   time.Duration   // its pictures' time
	now  bool            // pictures are shown by the call that shows them (VP9)

	feed         func([]byte) error
	flush, reset func() error

	params  any // the sequence's, as set up
	shape   shape
	scratch []*dma.Buffer
	data    *dma.Buffer
	pool    []*picture
}

// shape is what pictures that can share a buffer have in common.
type shape struct {
	l     layout
	crop  [4]int
	w, h  int // shown
	depth int
	color h26x.Color
}

// picture is a buffer and the picture in it.
type picture struct {
	target
	shape
	at  time.Duration
	buf *dma.Buffer
	pic interface{ Busy() bool }
}

// NewDecoder starts an H.264 stream; show gets its pictures in display
// order and may keep them.
func (c *Codec) NewDecoder(show func(*Image) error) *Decoder {
	d := &Decoder{c: c, show: show}
	var s scratch
	st := &h264.Stream{Show: func(p *h264.Picture) error { return d.show(d.image(p.Data)) }}
	at := func(p *h264.Picture) *target { return &p.Data.(*picture).target }
	st.Decode = func(f *h264.Frame) error {
		sps := f.SPS
		w, depth := sps.Width(), sps.DepthLuma
		mb := up(w, 64) / 16
		if err := d.setup(sps, sps.ChromaFormat, w, sps.Height(), depth, sps.DepthChroma, h264Motion(w, sps.Height()), sps.Crop, sps.Color, []area{
			{&s.aboveInfo, mb * 20}, {&s.ipAbove, depth * 4 * mb}, {&s.lfAbove, depth * 16 * mb},
			{&s.lfAboveInfo, 32 * mb}, {&s.mvAbove, 32 * mb}}); err != nil {
			return err
		}
		for _, r := range f.DPB {
			if r.Data == nil {
				return errors.New("avd: a reference picture is missing")
			}
		}
		x, err := d.room(f.Picture)
		if err != nil {
			return err
		}
		f.Picture.Data = x
		var nals [][]byte
		for _, s := range f.Slices {
			nals = append(nals, s.NAL)
		}
		bus, err := d.load(nals)
		if err != nil {
			return err
		}
		j := &job{queue: h264Queue, draws: 1, segments: [][]uint32{header(f, s, at)}}
		for i, s := range f.Slices {
			seg, err := slice(f, s, bus[i], at)
			if err != nil {
				return err
			}
			j.segments = append(j.segments, seg)
		}
		return c.submit(d.ctx, j)
	}
	d.feed, d.flush = st.Feed, st.Flush
	d.reset = func() error { st.Reset(); return nil }
	return d
}

// NewHEVCDecoder starts an H.265 stream.
func (c *Codec) NewHEVCDecoder(show func(*Image) error) *Decoder {
	d := &Decoder{c: c, show: show}
	var s hevcScratch
	st := &h265.Stream{Show: func(p *h265.Picture) error { return d.show(d.image(p.Data)) }}
	at := func(p *h265.Picture) *target { return &p.Data.(*picture).target }
	st.Decode = func(f *h265.Frame) error {
		sps := f.SPS
		w, h, depth := up(sps.Width, 64), up(sps.Height, 64), sps.DepthLuma
		// Room for any tiles: at most 20 columns.
		if err := d.setup(sps, sps.ChromaFormat, sps.Width, sps.Height, depth, sps.DepthChroma, hevcMotion(w, h), sps.Crop, sps.Color, []area{
			{&s.ipAbove, w / 4 * depth}, {&s.mvAbove, w / 16 * 20}, {&s.lfAbove, w/16*depth*16 + 19*256},
			{&s.lfAboveInfo, (w/16+1)*36 + 20*128}, {&s.lfLeft, h/4*36 + 144}, {&s.lfLeftInfo, h / 4 * 9},
			{&s.azAbove, max(w/64*144+19*128, (w/16+1)*4*depth)}, {&s.swLeft, h / 4 * 216}}); err != nil {
			return err
		}
		x, err := d.room(f.Picture)
		if err != nil {
			return err
		}
		f.Picture.Data = x
		var nals [][]byte
		for _, s := range f.Slices {
			nals = append(nals, s.NAL)
		}
		bus, err := d.load(nals)
		if err != nil {
			return err
		}
		segments, draws, err := hevcSlices(f, func(i int) uint64 { return bus[i] }, at)
		if err != nil {
			return err
		}
		return c.submit(d.ctx, &job{queue: hevcQueue, draws: draws, segments: append([][]uint32{hevcHeader(f, s, at)}, segments...)})
	}
	d.feed, d.flush = st.Feed, st.Flush
	d.reset = func() error { st.Reset(); return nil }
	return d
}

// Decode takes whole access units of an Annex B stream, or one packet of a
// VP9 stream.
func (d *Decoder) Decode(ctx context.Context, b []byte) error { return d.DecodeAt(ctx, b, 0) }

// DecodeAt is Decode for the pictures to be shown at that time: they have
// it when they come, in whichever order.
func (d *Decoder) DecodeAt(ctx context.Context, b []byte, at time.Duration) error {
	d.ctx, d.at = ctx, at
	return d.feed(b)
}

// Flush shows the pictures held back for reordering.
func (d *Decoder) Flush(ctx context.Context) error {
	d.ctx = ctx
	return d.flush()
}

// Close frees the stream's memory.
func (d *Decoder) Close() {
	d.reset()
	d.free()
	if d.data != nil && d.c.broken.Load() == nil {
		d.data.Free()
		d.data = nil
	}
}

func (d *Decoder) free() {
	var b []*dma.Buffer
	for _, p := range d.pool {
		b = append(b, p.buf)
	}
	d.c.release(b)
	d.pool, d.params = nil, nil
	d.freeScratch()
}

func (d *Decoder) freeScratch() {
	if d.c.broken.Load() == nil { // or it may still be writing
		for _, b := range d.scratch {
			b.Free()
		}
	}
	d.scratch = nil
}

// area is a scratch buffer to allocate.
type area struct {
	at *uint64
	n  int
}

// setup allocates what pictures of this size need. Earlier ones stay: they
// may still be shown, or referred to (VP9).
func (d *Decoder) setup(params any, chroma uint32, w, h, depth, depthChroma, motion int, crop [4]int, color h26x.Color, areas []area) error {
	if d.params == params {
		return nil
	}
	if chroma != 1 || depth != depthChroma || depth != 8 && depth != 10 {
		return fmt.Errorf("avd: chroma format %d with %d and %d bits isn't supported", chroma, depth, depthChroma)
	}
	if w < 64 || h < 64 || w > 4096 || h > 4096 {
		return fmt.Errorf("avd: %dx%d isn't supported", w, h)
	}
	d.freeScratch()
	d.params = nil
	d.shape = shape{newLayout(w, h, depth, motion), crop, w - crop[0] - crop[1], h - crop[2] - crop[3], depth, color}
	for _, a := range areas {
		b, err := d.c.alloc.Alloc(a.n, dart.PageSize)
		if err != nil {
			return err
		}
		d.scratch = append(d.scratch, b)
		*a.at = b.Bus
	}
	d.params = params
	return nil
}

// room returns a buffer for p that no wanted picture is in.
func (d *Decoder) room(p interface{ Busy() bool }) (*picture, error) {
	var free *picture
	var other []*dma.Buffer
	keep := d.pool[:0]
	for _, x := range d.pool {
		switch {
		case x.pic.Busy():
		case x.shape != d.shape:
			other = append(other, x.buf)
			continue
		default:
			free = x
		}
		keep = append(keep, x)
	}
	d.pool = keep
	d.c.release(other)
	if free != nil {
		free.pic, free.at = p, d.at
		return free, nil
	}
	l := d.shape.l
	b, err := d.c.cached(l.size)
	if err != nil {
		return nil, err
	}
	x := &picture{buf: b, pic: p, at: d.at, shape: d.shape, target: target{y: b.Bus, uv: b.Bus + uint64(l.uv), comp: b.Bus + uint64(l.comp),
		mv: b.Bus + uint64(l.mv), stride: l.stride, comps: l.comps}}
	d.pool = append(d.pool, x)
	return x, nil
}

// load puts the slices where the decoder reads them.
func (d *Decoder) load(nals [][]byte) (bus []uint64, err error) {
	n := 0
	for _, b := range nals {
		n += up(len(b), 64)
	}
	if d.data == nil || len(d.data.Bytes) < n {
		if d.data != nil {
			d.data.Free()
			d.data = nil
		}
		if d.data, err = d.c.alloc.Alloc(max(n*2, 256<<10), dart.PageSize); err != nil {
			return nil, err
		}
	}
	n = 0
	for _, b := range nals {
		copy(d.data.Bytes[n:], b)
		bus = append(bus, d.data.Bus+uint64(n))
		n += up(len(b), 64)
	}
	return bus, nil
}

// image copies a picture out, without what is cropped.
func (d *Decoder) image(data any) *Image {
	p := data.(*picture)
	b := p.buf.Bytes
	im := &Image{Width: p.w, Height: p.h, Depth: p.depth, Full: p.color.Full, Matrix: p.color.Matrix, At: p.at}
	if d.now {
		im.At = d.at
	}
	size := 1
	if im.Depth > 8 {
		size = 2
	}
	im.Stride = up(im.Width, 2) * size
	im.Y = make([]byte, im.Stride*im.Height)
	im.CbCr = make([]byte, im.Stride*((im.Height+1)/2))
	for y := 0; y < im.Height; y++ {
		copy(im.Y[y*im.Stride:(y+1)*im.Stride], b[(y+p.crop[2])*p.l.stride+p.crop[0]*size:])
	}
	for y := 0; y < (im.Height+1)/2; y++ {
		copy(im.CbCr[y*im.Stride:(y+1)*im.Stride], b[p.l.uv+(y+p.crop[2]/2)*p.l.stride+p.crop[0]*size:])
	}
	return im
}
