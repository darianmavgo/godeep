package pic

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"time"

	"github.com/gen2brain/gav1d/avif"

	"godeep/pkg/jxl"
)

// Forever is the Repeat of a picture that moves without an end.
const Forever = -1

// What becomes of a part once the next one is due.
const (
	dropNone  = iota // it stays
	dropClear        // its place is clear again
	dropBack         // its place is as it was before
)

const (
	mostPixels = 1 << 26 // that a picture may have
	mostParts  = 1 << 16 // that a file may have
	mostAVIF   = 48 << 20
)

var errMoving = errors.New("pic: damaged moving picture")

// Moving is a file with several pictures that are shown one after the other.
// It holds them as they are in the file: a Player decodes them.
type Moving struct {
	Size   image.Point
	Repeat int             // how often it plays after the first time, or Forever
	Delays []time.Duration // how long each is shown, as the file says
	parts  []part
	bytes  int
}

// part is what a file has for one of the pictures.
type part struct {
	at     image.Rectangle
	over   bool // it is laid over what is there, else it takes its place
	drop   uint8
	decode func() (image.Image, error) // a picture as large as at
}

// Bytes is about how much memory m takes.
func (m *Moving) Bytes() int { return m.bytes }

// DecodeMoving reads the pictures of a GIF, WebP, PNG, AVIF or JPEG XL file. It is nil
// if there are less than two, and for all other files.
func DecodeMoving(b []byte) (m *Moving) {
	defer func() {
		if recover() != nil {
			m = nil
		}
	}()
	switch {
	case bytes.HasPrefix(b, []byte("GIF8")):
		m = movingGIF(b)
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		m = movingWebP(b)
	case bytes.HasPrefix(b, []byte(pngStart)):
		m = movingPNG(b)
	case len(b) > 12 && string(b[4:12]) == "ftypavis":
		m = movingAVIF(b)
	case jxl.Is(b):
		m = movingJXL(b)
	}
	if m == nil || len(m.parts) < 2 || !fits(m.Size) {
		return nil
	}
	if m.bytes == 0 {
		m.bytes = len(b)
	}
	return m
}

func fits(s image.Point) bool { return s.X > 0 && s.Y > 0 && s.X <= mostPixels/s.Y }

// movingAVIF decodes all pictures at once: they build on each other. A file
// for which that takes too much memory stands still.
func movingAVIF(b []byte) *Moving {
	c, err := avif.DecodeConfig(bytes.NewReader(b))
	if err != nil || !fits(image.Pt(c.Width, c.Height)) {
		return nil
	}
	size := image.Pt(c.Width, c.Height)
	all, err := avif.DecodeAll(bytes.NewReader(b), avif.Options{MaxFrames: max(1, mostAVIF/(4*size.X*size.Y))})
	if err != nil || len(all.Image) < 2 {
		return nil
	}
	m := &Moving{Size: all.Image[0].Bounds().Size(), Repeat: all.LoopCount}
	switch all.LoopCount { // it counts like image/gif
	case 0:
		m.Repeat = Forever
	case -1:
		m.Repeat = 0
	}
	for i, img := range all.Image {
		if img.Bounds().Size() != m.Size {
			return nil
		}
		m.bytes += 4 * m.Size.X * m.Size.Y
		m.add(part{at: image.Rectangle{Max: m.Size}, decode: func() (image.Image, error) { return img, nil }},
			time.Duration(math.Round(min(all.Delay[i], 1e6)*1e6))*time.Microsecond)
	}
	return m
}

// movingJXL is like movingAVIF.
func movingJXL(b []byte) *Moving {
	c, err := jxl.Read(b)
	if err != nil || !c.Moves || !fits(image.Pt(c.Width, c.Height)) {
		return nil
	}
	m := &Moving{Size: image.Pt(c.Width, c.Height), Repeat: c.Loops - 1}
	if c.Loops == 0 {
		m.Repeat = Forever
	}
	_, err = jxl.Each(b, func(f jxl.Frame) bool {
		if m.bytes += len(f.Image.Pix); m.bytes > mostAVIF {
			return false
		}
		return m.add(part{at: image.Rectangle{Max: m.Size}, decode: func() (image.Image, error) { return f.Image, nil }}, f.Time)
	})
	if err != nil || m.bytes > mostAVIF {
		return nil
	}
	return m
}

func (m *Moving) add(p part, d time.Duration) bool {
	if len(m.parts) >= mostParts {
		return false
	}
	m.parts, m.Delays = append(m.parts, p), append(m.Delays, d)
	return true
}

// from is the last picture up to i that needs none before it.
func (m *Moving) from(i int) int {
	whole := image.Rectangle{Max: m.Size}
	for ; i > 0; i-- {
		if p := &m.parts[i]; !p.over && whole.In(p.at) {
			return i
		}
		if p := &m.parts[i-1]; p.drop == dropClear && whole.In(p.at) {
			return i
		}
	}
	return 0
}

// Solid reports whether picture i covers everything, going by what the file says
// of its parts.
func (m *Moving) Solid(i int) bool {
	whole := image.Rectangle{Max: m.Size}
	for ; i >= 0 && i < len(m.parts); i-- {
		if p := &m.parts[i]; !p.over && whole.In(p.at) {
			return true
		}
		if i > 0 && m.parts[i-1].drop != dropNone {
			return false
		}
	}
	return false
}

// Player makes the pictures of a Moving. It keeps the last one, on which the
// next one builds.
type Player struct {
	m    *Moving
	pix  *image.NRGBA
	last int          // the picture in pix, if that isn't nil
	back *image.NRGBA // what was in the place of that picture, if it will be again
}

// Player returns a new one for m.
func (m *Moving) Player() *Player { return &Player{m: m} }

// Show returns picture i. It is good until the next call. A part that is
// damaged leaves out what can't be read.
func (p *Player) Show(i int) *image.NRGBA {
	m := p.m
	i = min(max(i, 0), len(m.parts)-1)
	if p.pix != nil && p.last == i {
		return p.pix
	}
	at := m.from(i)
	if p.pix != nil && p.last < i && p.last >= at {
		at = p.last + 1
	} else {
		if p.pix == nil {
			p.pix = image.NewNRGBA(image.Rectangle{Max: m.Size})
		} else {
			clear(p.pix.Pix)
		}
		p.back = nil
		p.last = -1
	}
	for ; at <= i; at++ {
		p.lay(at)
	}
	return p.pix
}

// lay puts picture i in the place of the one before it.
func (p *Player) lay(i int) {
	whole := p.pix.Rect
	if p.last >= 0 {
		switch was := &p.m.parts[p.last]; was.drop {
		case dropClear:
			draw.Draw(p.pix, was.at.Intersect(whole), image.Transparent, image.Point{}, draw.Src)
		case dropBack:
			if p.back != nil {
				draw.Draw(p.pix, p.back.Rect, p.back, p.back.Rect.Min, draw.Src)
			}
		}
	}
	p.back = nil
	now := &p.m.parts[i]
	r := now.at.Intersect(whole)
	if now.drop == dropBack && !r.Empty() {
		p.back = image.NewNRGBA(r)
		draw.Draw(p.back, r, p.pix, r.Min, draw.Src)
	}
	p.last = i
	img := now.picture()
	if img == nil || r.Empty() {
		return
	}
	from := img.Bounds().Min.Add(r.Min.Sub(now.at.Min))
	if now.over {
		overlay(p.pix, r, img, from)
	} else {
		draw.Draw(p.pix, r, img, from, draw.Src)
	}
}

func (p *part) picture() (img image.Image) {
	defer func() {
		if recover() != nil {
			img = nil
		}
	}()
	img, err := p.decode()
	if err != nil {
		return nil
	}
	return img
}

// overlay lays src over r of dst. The colors of neither are multiplied by how
// solid they are, and draw.Draw would lose some of them on the way.
func overlay(dst *image.NRGBA, r image.Rectangle, src image.Image, from image.Point) {
	n, _ := src.(*image.NRGBA)
	for y := range r.Dy() {
		row := dst.Pix[dst.PixOffset(r.Min.X, r.Min.Y+y):]
		for x := range r.Dx() {
			var c color.NRGBA
			if n != nil {
				c = n.NRGBAAt(from.X+x, from.Y+y)
			} else {
				c = color.NRGBAModel.Convert(src.At(from.X+x, from.Y+y)).(color.NRGBA)
			}
			d := row[4*x:][:4:4]
			switch {
			case c.A == 0:
			case c.A == 255 || d[3] == 0:
				d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
			default:
				a := uint32(c.A) * 255
				under := uint32(d[3]) * (255 - uint32(c.A))
				all := a + under
				mix := func(s, d uint8) uint8 { return uint8((uint32(s)*a + uint32(d)*under + all/2) / all) }
				d[0], d[1], d[2], d[3] = mix(c.R, d[0]), mix(c.G, d[1]), mix(c.B, d[2]), uint8((all+127)/255)
			}
		}
	}
}
