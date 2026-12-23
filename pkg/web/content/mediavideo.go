package content

import (
	"context"
	"errors"
	"image"
	"time"

	"github.com/gen2brain/gav1d/av1"

	"godeep/pkg/yuv"
)

// av1Decoder decodes AV1 in software. It runs on its caller's goroutine
// only, so that a panic on a damaged stream stays there.
type av1Decoder struct {
	d    av1.Decoder
	show func(*yuv.Image) error
	im   yuv.Image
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

// convert makes d.im of p: 8 bits a sample, 4:2:0, the chroma interleaved.
func (d *av1Decoder) convert(p *av1.Picture) {
	bytes := 1
	if p.BitDepth > 8 {
		bytes = 2
	}
	w, h := p.Width, p.Height
	stride := (w + 1) &^ 1
	im := &d.im
	im.Width, im.Height, im.Depth, im.Stride = w, h, 8, stride
	im.Full, im.Matrix = p.FullRange, uint8(p.MatrixCoeffs)
	if n := stride * h; len(im.Y) != n {
		im.Y, im.CbCr = make([]byte, n), make([]byte, stride*((h+1)/2))
	}
	sample := func(row []byte, x int) byte {
		if bytes == 1 {
			return row[x]
		}
		return byte((uint(row[2*x]) | uint(row[2*x+1])<<8) >> (p.BitDepth - 8))
	}
	for y := range h {
		row := p.Data[0][y*p.Stride[0]:]
		out := im.Y[y*stride:][:w]
		if bytes == 1 {
			copy(out, row[:w])
			continue
		}
		for x := range out {
			out[x] = sample(row, x)
		}
	}
	if len(p.Data[1]) == 0 || len(p.Data[2]) == 0 { // grey
		for i := range im.CbCr {
			im.CbCr[i] = 128
		}
		return
	}
	for y := range (h + 1) / 2 {
		cb, cr := p.Data[1][y*p.Stride[1]:], p.Data[2][y*p.Stride[2]:]
		out := im.CbCr[y*stride:][:stride]
		if bytes == 1 {
			for x := 0; x < stride/2; x++ {
				out[2*x], out[2*x+1] = cb[x], cr[x]
			}
			continue
		}
		for x := 0; x < stride/2; x++ {
			out[2*x], out[2*x+1] = sample(cb, x), sample(cr, x)
		}
	}
}

// drawVideo fills dst with im, in its proportions, on black.
func drawVideo(dst *image.NRGBA, im *yuv.Image, t *yuv.Table) {
	r := yuv.Fit(image.Pt(im.Width, im.Height), dst.Rect)
	// An element made for the video is a pixel off by rounding, not barred.
	if d := dst.Rect.Size().Sub(r.Size()); d.X <= 2 && d.Y <= 2 {
		r = dst.Rect
	} else {
		for i := 0; i < len(dst.Pix); i += 4 {
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 0, 0, 0, 255
		}
	}
	t.For(im)
	t.Draw(dst.Pix, dst.Stride, r, im, 0, 0, r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ { // Draw writes BGRA
		row := dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()]
		for x := 0; x+3 < len(row); x += 4 {
			row[x], row[x+2] = row[x+2], row[x]
		}
	}
}
