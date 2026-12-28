package content

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gen2brain/gav1d/av1"

	"github.com/darianmavgo/puremedia/vp8"
	"github.com/darianmavgo/puremedia/vp9/soft"
	"github.com/darianmavgo/puremedia/yuv"
)

// av1Decoder decodes AV1 in software. It runs on its caller's goroutine
// only, so that a panic on a damaged stream stays there.
type av1Decoder struct {
	d    av1.Decoder
	show func(*yuv.Image) error
	im   yuv.Image
	deep bool // pictures keep all bits of their samples

	primaries, transfer int // the last picture's (ISO/IEC 23091-2)
}

func newAV1Decoder(show func(*yuv.Image) error) *av1Decoder {
	d := &av1Decoder{show: show}
	d.d.Threads, d.d.FrameThreads = 1, 1
	return d
}

func (d *av1Decoder) Flush(context.Context) error { return nil }
func (d *av1Decoder) Close()                      {}

func (d *av1Decoder) DecodeAt(ctx context.Context, b []byte, at time.Duration) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("av1: a damaged picture")
		}
	}()
	pics, err := d.d.DecodeOBUs(b)
	if err != nil {
		return err
	}
	for _, p := range pics {
		if err == nil && ctx.Err() == nil {
			d.im.At = at
			d.convert(p)
			err = d.show(&d.im)
		}
		p.Release()
	}
	return err
}

// convert makes d.im of p: 8 bits a sample unless deep, the chroma interleaved.
func (d *av1Decoder) convert(p *av1.Picture) {
	bytes := 1
	if p.BitDepth > 8 {
		bytes = 2
	}
	w, h, im, depth := p.Width, p.Height, &d.im, 8
	if d.deep {
		depth = p.BitDepth
	}
	im.Make(w, h, depth, p.Layout == 3, p.Layout >= 2) // 0 is grey, then 4:2:0, 4:2:2 and 4:4:4
	im.Full, im.Matrix = p.FullRange, uint8(p.MatrixCoeffs)
	im.RGB = p.MatrixCoeffs == 0 && p.Layout == 3
	d.primaries, d.transfer = p.ColorPrimaries, p.Transfer
	grey := len(p.Data[1]) == 0 || len(p.Data[2]) == 0
	stride, columns := im.ChromaStride(), im.ChromaColumns()
	if depth > 8 {
		up := 16 - depth
		word := func(out []byte, x int, row []byte, at int) {
			binary.LittleEndian.PutUint16(out[2*x:], binary.LittleEndian.Uint16(row[2*at:])<<up)
		}
		for y := range h {
			row, out := p.Data[0][y*p.Stride[0]:], im.Y[y*im.Stride:]
			for x := range w {
				word(out, x, row, x)
			}
		}
		for y := range im.ChromaRows() {
			out := im.CbCr[y*stride:][:stride]
			if grey {
				for x := 0; x < stride; x += 2 {
					out[x], out[x+1] = 0, 128
				}
				continue
			}
			cb, cr := p.Data[1][y*p.Stride[1]:], p.Data[2][y*p.Stride[2]:]
			for x := range columns {
				word(out, 2*x, cb, x)
				word(out, 2*x+1, cr, x)
			}
		}
		return
	}
	sample := func(row []byte, x int) byte {
		if bytes == 1 {
			return row[x]
		}
		return byte((uint(row[2*x]) | uint(row[2*x+1])<<8) >> (p.BitDepth - 8))
	}
	for y := range h {
		row := p.Data[0][y*p.Stride[0]:]
		out := im.Y[y*im.Stride:][:w]
		if bytes == 1 {
			copy(out, row[:w])
			continue
		}
		for x := range out {
			out[x] = sample(row, x)
		}
	}
	if grey {
		for i := range im.CbCr {
			im.CbCr[i] = 128
		}
		return
	}
	for y := range im.ChromaRows() {
		cb, cr := p.Data[1][y*p.Stride[1]:], p.Data[2][y*p.Stride[2]:]
		out := im.CbCr[y*stride:][:stride]
		if bytes == 1 {
			for x := 0; x < columns; x++ {
				out[2*x], out[2*x+1] = cb[x], cr[x]
			}
			continue
		}
		for x := 0; x < columns; x++ {
			out[2*x], out[2*x+1] = sample(cb, x), sample(cr, x)
		}
	}
}

// vp8Decoder decodes VP8 in software. It runs on its caller's goroutine.
type vp8Decoder struct {
	d    vp8.Decoder
	show func(*yuv.Image) error
	im   yuv.Image
}

func (d *vp8Decoder) Flush(context.Context) error { return nil }
func (d *vp8Decoder) Close()                      {}

func (d *vp8Decoder) DecodeAt(ctx context.Context, b []byte, at time.Duration) error {
	p, err := d.d.Decode(b)
	if err != nil || p == nil || ctx.Err() != nil {
		return err
	}
	im := &d.im
	im.At, im.Width, im.Height, im.Depth, im.Matrix = at, p.Rect.Dx(), p.Rect.Dy(), 8, 6 // always BT.601
	im.Y, im.Stride = p.Y, p.YStride
	if len(im.CbCr) != 2*len(p.Cb) {
		im.CbCr = make([]byte, 2*len(p.Cb))
	}
	for i, cb := range p.Cb {
		im.CbCr[2*i], im.CbCr[2*i+1] = cb, p.Cr[i]
	}
	return d.show(im)
}

// vp9Decoder decodes VP9 in software, on several cores if run uses them.
type vp9Decoder struct {
	d    soft.Decoder
	deep bool // pictures keep all bits of their samples
	show func(*yuv.Image) error
	im   yuv.Image
}

func newVP9Decoder(run func(n int, f func(i int)), show func(*yuv.Image) error) *vp9Decoder {
	return &vp9Decoder{d: soft.Decoder{Run: run}, show: show}
}

func (d *vp9Decoder) Flush(context.Context) error { return nil }
func (d *vp9Decoder) Close()                      {}

func (d *vp9Decoder) DecodeAt(ctx context.Context, b []byte, at time.Duration) error {
	d.d.Show = func(p *soft.Picture) error {
		if ctx.Err() != nil {
			return nil
		}
		if d.deep {
			p.FillAll(&d.im)
		} else {
			p.Fill(&d.im)
		}
		d.im.At = at
		return d.show(&d.im)
	}
	return d.d.Decode(b)
}

// drawVideo fills dst with im, in its proportions, on black. strips calls a
// function for 0 to n, on several cores if it can.
func drawVideo(dst *image.NRGBA, im *yuv.Image, t *yuv.Table, strips func(n int, draw func(i int))) {
	r := yuv.Fit(image.Pt(im.Width, im.Height), dst.Rect)
	// An element made for the video is a pixel off by rounding, not barred.
	if d := dst.Rect.Size().Sub(r.Size()); d.X <= 2 && d.Y <= 2 {
		r = dst.Rect
	}
	t.RGBA = true
	t.For(im)
	all := dst.Rect
	n := max(1, all.Dy()/32) // small, so that a slow core holds up little
	strips(n, func(i int) {
		y0, y1 := i*all.Dy()/n, (i+1)*all.Dy()/n
		for y := y0; y < y1; y++ {
			row := dst.Pix[y*dst.Stride:][:4*all.Dx()]
			if y < r.Min.Y || y >= r.Max.Y {
				blacken(row)
				continue
			}
			blacken(row[:4*r.Min.X])
			blacken(row[4*r.Max.X:])
		}
		if y0, y1 = max(y0, r.Min.Y), min(y1, r.Max.Y); y0 < y1 {
			t.Draw(dst.Pix, dst.Stride, r, im, 0, y0-r.Min.Y, y1-r.Min.Y)
		}
	})
}

func blacken(row []byte) {
	for i := 0; i+3 < len(row); i += 4 {
		row[i], row[i+1], row[i+2], row[i+3] = 0, 0, 0, 255
	}
}

// drawers are goroutines that draw strips of pictures along with the one that
// decodes them. They end with their channel.
type drawers struct {
	jobs chan *drawJob
}

type drawJob struct {
	draw func(i int)
	next atomic.Int32
	n    int32
	left sync.WaitGroup
}

func (j *drawJob) run() {
	for i := j.next.Add(1) - 1; i < j.n; i = j.next.Add(1) - 1 {
		j.draw(int(i))
		j.left.Done()
	}
}

// mostDrawers leaves cores for the page, the window and the sound.
const mostDrawers = 5

func startDrawers(spawn func(func(context.Context))) *drawers {
	d := &drawers{jobs: make(chan *drawJob)}
	for range min(mostDrawers, runtime.GOMAXPROCS(0)/2) {
		spawn(func(context.Context) {
			for j := range d.jobs {
				j.run()
			}
		})
	}
	return d
}

func (d *drawers) stop() { close(d.jobs) }

// strips draws the strips 0 to n, and returns when all are.
func (d *drawers) strips(n int, draw func(i int)) {
	j := &drawJob{draw: draw, n: int32(n)}
	j.left.Add(n)
	for more := true; more; { // whoever is free
		select {
		case d.jobs <- j:
		default:
			more = false
		}
	}
	j.run()
	j.left.Wait()
}
