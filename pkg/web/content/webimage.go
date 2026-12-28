package content

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"time"

	"github.com/gen2brain/gav1d/avif"
	"golang.org/x/image/webp"

	"github.com/darianmavgo/puremedia/jxl"
	"github.com/darianmavgo/puremedia/pic"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// The pictures of files for WebCodecs' ImageDecoder, as Chromium's
// image_decoder_core.cc has them. webimage.js is what scripts see.

//go:embed webimage.js
var webimageJS string

// pictureKind is which decoder is for files of a type, "" if there is none.
func pictureKind(typ string) string {
	switch typ = strings.ToLower(typ); typ {
	case "image/jpeg", "image/jpg", "image/pjpeg":
		return "jpeg"
	case "image/png", "image/x-png", "image/apng":
		return "png"
	case "image/gif", "image/webp", "image/avif", "image/bmp", "image/jxl":
		return typ[len("image/"):]
	}
	return ""
}

// pictureKind is that for a decoder of the page.
func (p *Page) pictureKind(typ string) string {
	k := pictureKind(typ)
	if k == "jxl" && !p.hasJXL() {
		return ""
	}
	return k
}

// looksLike reports whether b begins like a file of that kind.
func looksLike(kind string, b []byte) bool {
	begins := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch kind {
	case "jpeg":
		return begins("\xff\xd8\xff")
	case "png":
		return begins("\x89PNG\r\n\x1a\n")
	case "gif":
		return begins("GIF87a") || begins("GIF89a")
	case "webp":
		return len(b) >= 14 && begins("RIFF") && string(b[8:14]) == "WEBPVP"
	case "avif":
		return len(b) >= 12 && string(b[4:8]) == "ftyp"
	case "bmp":
		return begins("BM")
	case "jxl":
		return jxl.Is(b)
	}
	return false
}

const noRepeat = -2 // of a file that doesn't move (kAnimationNone)

// pictureFile is a file that an ImageDecoder reads. One goroutine has it.
type pictureFile struct {
	kind  string
	how   int  // -1: as the file has it; 0: the picture that stands still; 1: the moving one
	plain bool // the colors stay as they are in the file

	b    []byte
	done bool

	read   bool // the rest is known
	failed bool
	frames int
	repeat int
	both   bool // it has a picture that stands still and one that moves
	m      *pic.Moving
	player *pic.Player
}

// look reads what b says of the pictures.
func (f *pictureFile) look() {
	if f.read {
		return
	}
	f.read, f.failed, f.frames, f.repeat, f.both, f.m, f.player = true, false, 0, noRepeat, false, nil, nil
	if len(f.b) < 14 && !f.done {
		return
	}
	defer func() {
		if recover() != nil {
			f.failed = true
		}
	}()
	if !looksLike(f.kind, f.b) {
		f.failed = true
		return
	}
	if f.kind == "gif" {
		m, loops := pic.PartOfGIF(f.b, f.done)
		if m == nil {
			f.failed = f.done
			return
		}
		f.m, f.frames = m, len(m.Delays)
		if loops || f.frames > 1 {
			f.repeat = m.Repeat
		}
		return
	}
	if !f.done { // what the others have is known only at the end
		return
	}
	f.m = pic.DecodeMoving(f.b)
	f.both = f.m != nil && f.kind == "avif" && bytes.Contains(f.b[:min(len(f.b), 4096)], []byte("pitm"))
	if f.both && f.how == 0 {
		f.m = nil
	}
	if f.m != nil {
		f.frames, f.repeat = len(f.m.Delays), f.m.Repeat
		return
	}
	var c image.Config
	var err error
	switch f.kind {
	case "bmp":
		var size image.Point
		size, err = pic.SizeOfBMP(f.b)
		c.Width, c.Height = size.X, size.Y
	case "avif":
		c, err = avif.DecodeConfig(bytes.NewReader(f.b))
	case "webp":
		if len(f.b) > 20 && string(f.b[12:16]) == "VP8X" && f.b[20]&2 != 0 { // it should move
			f.failed = true
			return
		}
		fallthrough
	default:
		c, _, err = image.DecodeConfig(bytes.NewReader(f.b))
	}
	f.failed = err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > 1<<26/c.Height
	f.frames = 1
}

// filePicture is one picture of a file, for a VideoFrame.
type filePicture struct {
	format string
	size   image.Point
	data   []byte
	matrix string // of YUV
	full   bool
	colors [2]uint16 // primaries and transfer as in ISO/IEC 23091-2, 0 if a profile says them
}

var (
	errPicture = errors.New("the picture can't be decoded")
	errCut     = errors.New("the picture isn't whole")
)

// show decodes picture i.
func (f *pictureFile) show(i int) (out *filePicture, err error) {
	defer func() {
		if recover() != nil {
			out, err = nil, errPicture
		}
	}()
	if f.m != nil {
		if f.player == nil {
			f.player = f.m.Player()
		}
		var img image.Image = f.player.Show(i)
		if !f.plain {
			img, _ = skia.InSRGB(img, f.b)
		}
		o, ok := img.(interface{ Opaque() bool })
		clear := !f.m.Solid(i) || !ok || !o.Opaque()
		if f.kind == "jxl" { // its frames are whole, and it says once whether they can be seen through
			c, _ := jxl.Read(f.b)
			clear = c.Alpha
		}
		return rgbPicture(img, clear), nil
	}
	return f.still()
}

func (f *pictureFile) still() (*filePicture, error) {
	out := &filePicture{matrix: "smpte170m", colors: [2]uint16{1, 13}}
	switch f.kind {
	case "jpeg":
		b := f.b
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			img, err = jpeg.Decode(bytes.NewReader(append(b[:len(b):len(b)], 0xff, 0xd9)))
		}
		if err != nil {
			return nil, err
		}
		out.full = true
		if y, ok := img.(*image.YCbCr); ok {
			// Those of other colors are YUV in Chromium too, and turned into sRGB
			// when they are drawn, which a VideoFrame here can't.
			if _, other := skia.InSRGB(image.NewNRGBA(image.Rect(0, 0, 1, 1)), b); (f.plain || !other) && out.yuv(y) {
				return out, nil
			}
		}
	case "webp":
		img, err := webp.Decode(bytes.NewReader(f.b))
		if err != nil {
			return nil, err
		}
		if y, ok := img.(*image.YCbCr); ok {
			if profile := len(f.b) > 20 && string(f.b[12:16]) == "VP8X" && f.b[20]&0x20 != 0; !profile && out.yuv(y) {
				return out, nil
			}
		}
	case "avif":
		img, c, err := avif.DecodeColor(bytes.NewReader(f.b), avif.Options{ToYCbCr: true})
		if err != nil {
			return nil, err
		}
		if y, ok := img.(*image.YCbCr); ok && c.Matrix != 0 && len(c.ICCP) == 0 && out.yuv(y) {
			switch c.Matrix {
			case 1:
				out.matrix = "bt709"
			case 9:
				out.matrix = "bt2020-ncl"
			}
			if out.full = c.FullRange; c.Primaries != 2 && c.Transfer != 2 {
				out.colors = [2]uint16{c.Primaries, c.Transfer}
			}
			return out, nil
		}
	}
	if f.kind == "jxl" {
		img, c, err := jxl.Decode(f.b)
		if err != nil {
			return nil, err
		}
		if c.Cut {
			return nil, errCut
		}
		return f.colored(img, c.Alpha), nil
	}
	img, _, err := pic.DecodeStored(f.b)
	if err != nil {
		return nil, err
	}
	if !f.plain {
		img, _ = skia.InSRGB(img, f.b)
	}
	o, ok := img.(interface{ Opaque() bool })
	return rgbPicture(img, !ok || !o.Opaque()), nil
}

func (f *pictureFile) colored(img image.Image, clear bool) *filePicture {
	if !f.plain {
		img, _ = skia.InSRGB(img, f.b)
	}
	return rgbPicture(img, clear)
}

// yuv takes the samples of y as they are, if Chromium would.
func (o *filePicture) yuv(y *image.YCbCr) bool {
	x2, y2 := 1, 1
	switch y.SubsampleRatio {
	case image.YCbCrSubsampleRatio420:
		o.format, x2, y2 = "I420", 2, 2
	case image.YCbCrSubsampleRatio422:
		o.format, x2 = "I422", 2
	case image.YCbCrSubsampleRatio444:
		o.format = "I444"
	default:
		return false
	}
	r := y.Rect
	o.size = r.Size()
	w, h := o.size.X, o.size.Y
	cw, ch := (w+x2-1)/x2, (h+y2-1)/y2
	o.data = make([]byte, 0, w*h+2*cw*ch)
	for line := range h {
		o.data = append(o.data, y.Y[y.YOffset(r.Min.X, r.Min.Y+line):][:w]...)
	}
	for _, c := range [][]byte{y.Cb, y.Cr} {
		for line := range ch {
			o.data = append(o.data, c[y.COffset(r.Min.X, r.Min.Y)+line*y.CStride:][:cw]...)
		}
	}
	return true
}

func rgbPicture(img image.Image, clear bool) *filePicture {
	r := img.Bounds()
	o := &filePicture{format: "BGRX", size: r.Size(), matrix: "rgb", full: true, colors: [2]uint16{1, 13}}
	if clear {
		o.format = "BGRA"
	}
	o.data = make([]byte, 0, 4*o.size.X*o.size.Y)
	n, _ := img.(*image.NRGBA)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			var c color.NRGBA
			if n != nil {
				c = n.NRGBAAt(x, y)
			} else {
				c = color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			}
			o.data = append(o.data, c.B, c.G, c.R, c.A)
		}
	}
	return o
}

// workPictures does the jobs of q until ctx ends.
func (p *Page) workPictures(ctx context.Context, h *codecHost, id int, q *codecQueue, f *pictureFile) {
	say := p.codecSay(ctx, h, id, q)
	yes := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	for {
		j, ok := q.next(ctx)
		if !ok {
			return
		}
		switch j.what {
		case "more":
			f.b, f.done, f.read = append(f.b, j.data...), j.at != 0, false
		case "again":
			f.how, f.read = j.at, false
		case "look":
			f.look()
			say("look", j.n, yes(f.done), yes(f.failed), f.frames, f.repeat, yes(f.both))
		case "show":
			f.look()
			switch {
			case f.failed:
				say("show", j.n, "error")
			case f.frames == 0 || !f.done && j.at >= f.frames:
				say("show", j.n, "nothing")
			case j.at >= f.frames:
				say("show", j.n, "index")
			default:
				o, err := f.show(j.at)
				if err == errCut {
					say("show", j.n, "cut")
					continue
				}
				if err != nil {
					f.failed = true
					say("show", j.n, "error")
					continue
				}
				var at time.Duration
				long := -1 // only those that move have a duration
				if f.m != nil && (f.frames > 1 || f.repeat != noRepeat) {
					for _, d := range f.m.Delays[:j.at] {
						at += d
					}
					long = int(f.m.Delays[j.at] / time.Microsecond)
				}
				say("show", j.n, "picture", o.format, o.size.X, o.size.Y, o.data, o.matrix, yes(o.full), int(o.colors[0]), int(o.colors[1]), pic.Turned(f.b), int(at/time.Microsecond), long)
			}
		}
	}
}
