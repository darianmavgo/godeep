package avd

import (
	"context"
	"errors"
	"fmt"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
	"godeep/pkg/h264"
)

// Image is a decoded picture: rows of luma, then rows of Cb and Cr pairs
// (NV12), each 8 bits, or 16 little-endian with the value in the upper 10
// (P010).
type Image struct {
	Width, Height int
	Depth         int
	Stride        int // both planes'
	Y, CbCr       []byte
}

// Decoder decodes one stream. One goroutine uses it.
type Decoder struct {
	c      *Codec
	show   func(*Image) error
	stream h264.Stream
	ctx    context.Context // of the call in progress

	sps     *h264.SPS
	l       layout
	scratch []*dma.Buffer
	s       scratch
	data    *dma.Buffer
	pool    []*picture
}

// picture is a buffer and the picture in it.
type picture struct {
	target
	buf *dma.Buffer
	pic *h264.Picture
}

// NewDecoder starts a stream; show gets its pictures in display order and
// may keep them.
func (c *Codec) NewDecoder(show func(*Image) error) *Decoder {
	d := &Decoder{c: c, show: show}
	d.stream.Decode = d.decode
	d.stream.Show = func(p *h264.Picture) error { return d.show(d.image(p)) }
	return d
}

// Decode takes whole access units of an Annex B stream.
func (d *Decoder) Decode(ctx context.Context, b []byte) error {
	d.ctx = ctx
	return d.stream.Feed(b)
}

// Flush shows the pictures held back for reordering.
func (d *Decoder) Flush(ctx context.Context) error {
	d.ctx = ctx
	return d.stream.Flush()
}

// Close frees the stream's memory.
func (d *Decoder) Close() {
	d.stream.Reset()
	if d.c.broken.Load() != nil {
		return // the decoder may still be writing
	}
	for _, p := range d.pool {
		p.buf.Free()
	}
	for _, b := range d.scratch {
		b.Free()
	}
	if d.data != nil {
		d.data.Free()
	}
	d.pool, d.scratch, d.data, d.sps = nil, nil, nil, nil
}

// setup allocates what a stream of s's size needs.
func (d *Decoder) setup(s *h264.SPS) error {
	if s.ChromaFormat != 1 || s.DepthLuma != s.DepthChroma || s.DepthLuma != 8 && s.DepthLuma != 10 {
		return fmt.Errorf("avd: chroma format %d with %d and %d bits isn't supported", s.ChromaFormat, s.DepthLuma, s.DepthChroma)
	}
	if w, h := s.Width(), s.Height(); w < 64 || h < 64 || w > 4096 || h > 4096 {
		return fmt.Errorf("avd: %dx%d isn't supported", w, h)
	}
	for _, b := range d.scratch {
		b.Free()
	}
	for _, p := range d.pool {
		p.buf.Free()
	}
	d.scratch, d.pool, d.sps = nil, nil, nil
	d.l = newLayout(s.Width(), s.Height(), s.DepthLuma)
	mb := up(s.Width(), 64) / 16
	for _, x := range []struct {
		at *uint64
		n  int
	}{{&d.s.aboveInfo, mb * 20}, {&d.s.ipAbove, s.DepthLuma * 4 * mb}, {&d.s.lfAbove, s.DepthLuma * 16 * mb},
		{&d.s.lfAboveInfo, 32 * mb}, {&d.s.mvAbove, 32 * mb}} {
		b, err := d.c.alloc.Alloc(x.n, dart.PageSize)
		if err != nil {
			return err
		}
		d.scratch = append(d.scratch, b)
		*x.at = b.Bus
	}
	d.sps = s
	return nil
}

// room returns a buffer for p that no wanted picture is in.
func (d *Decoder) room(p *h264.Picture) (*picture, error) {
	for _, x := range d.pool {
		if !x.pic.Busy() {
			x.pic = p
			return x, nil
		}
	}
	b, err := d.c.alloc.Alloc(d.l.size, dart.PageSize)
	if err != nil {
		return nil, err
	}
	x := &picture{buf: b, pic: p, target: target{y: b.Bus, uv: b.Bus + uint64(d.l.uv), comp: b.Bus + uint64(d.l.comp),
		mv: b.Bus + uint64(d.l.mv), stride: d.l.stride, comps: d.l.comps}}
	d.pool = append(d.pool, x)
	return x, nil
}

func at(p *h264.Picture) *target { return &p.Data.(*picture).target }

func (d *Decoder) decode(f *h264.Frame) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if d.sps != f.SPS {
		if err := d.setup(f.SPS); err != nil { // an IDR: no picture is wanted any more
			return err
		}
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
	n := 0
	for _, s := range f.Slices {
		n += up(len(s.NAL), 64)
	}
	if d.data == nil || len(d.data.Bytes) < n {
		if d.data != nil {
			d.data.Free()
			d.data = nil
		}
		if d.data, err = d.c.alloc.Alloc(max(n*2, 256<<10), dart.PageSize); err != nil {
			return err
		}
	}
	segments := [][]uint32{header(f, d.s, at)}
	n = 0
	for _, s := range f.Slices {
		copy(d.data.Bytes[n:], s.NAL)
		seg, err := slice(f, s, d.data.Bus+uint64(n), at)
		if err != nil {
			return err
		}
		segments = append(segments, seg)
		n += up(len(s.NAL), 64)
	}
	return d.c.submit(d.ctx, segments)
}

// image copies a picture out, without what is cropped.
func (d *Decoder) image(p *h264.Picture) *Image {
	b := p.Data.(*picture).buf.Bytes
	s := d.sps
	im := &Image{Depth: s.DepthLuma}
	im.Width, im.Height = s.Size()
	size := 1
	if im.Depth > 8 {
		size = 2
	}
	im.Stride = up(im.Width, 2) * size
	im.Y = make([]byte, im.Stride*im.Height)
	im.CbCr = make([]byte, im.Stride*((im.Height+1)/2))
	for y := 0; y < im.Height; y++ {
		copy(im.Y[y*im.Stride:(y+1)*im.Stride], b[(y+s.Crop[2])*d.l.stride+s.Crop[0]*size:])
	}
	for y := 0; y < (im.Height+1)/2; y++ {
		copy(im.CbCr[y*im.Stride:(y+1)*im.Stride], b[d.l.uv+(y+s.Crop[2]/2)*d.l.stride+s.Crop[0]*size:])
	}
	return im
}
