package content

import (
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// visions are the SVG filters through which someone with a weakness of the eyes
// sees a page, from vision_deficiency.cc of Chromium, which names the papers that
// they are from.
var visions = map[string]string{
	"blurredVision":   `<feGaussianBlur stdDeviation="2"/>`,
	"reducedContrast": `<feComponentTransfer><feFuncR type="gamma" offset="0.5"/><feFuncG type="gamma" offset="0.5"/><feFuncB type="gamma" offset="0.5"/></feComponentTransfer>`,
	"achromatopsia":   `<feColorMatrix values="0.213 0.715 0.072 0 0 0.213 0.715 0.072 0 0 0.213 0.715 0.072 0 0 0 0 0 1 0"/>`,
	"deuteranopia":    `<feColorMatrix values="0.367 0.861 -0.228 0 0 0.280 0.673 0.047 0 0 -0.012 0.043 0.969 0 0 0 0 0 1 0"/>`,
	"protanopia":      `<feColorMatrix values="0.152 1.053 -0.205 0 0 0.115 0.786 0.099 0 0 -0.004 -0.048 1.052 0 0 0 0 0 1 0"/>`,
	"tritanopia":      `<feColorMatrix values="1.256 -0.077 -0.179 0 0 -0.078 0.931 0.148 0 0 0.005 0.691 0.304 0 0 0 0 0 1 0"/>`,
}

// Vision reports whether name is one that Emulation.Vision can have.
func Vision(name string) bool { return visions[name] != "" }

var visionFilters = sync.OnceValue(func() map[string]*skia.SVGFilter {
	m := make(map[string]*skia.SVGFilter, len(visions))
	for name, steps := range visions {
		doc, err := dom.ParseString(`<svg><filter id="f">` + steps + `</filter></svg>`)
		if err != nil {
			continue
		}
		if n := doc.ByID("f"); n != nil {
			m[name] = skia.NewSVGFilter(n)
		}
	}
	return m
})

// eyes reports whether the page is shown as someone with weak eyes sees it. All of
// the window is then painted at once, as what has gone through a filter can't be moved
// or painted on.
func (p *Page) eyes() bool {
	return p.emu.Emulation != nil && p.emu.Vision != "" && p.iframeDepth == 0
}

// see changes the painted window to what those eyes see.
func (p *Page) see(dst *image.NRGBA, scale float64) {
	if !p.eyes() || dst.Rect.Empty() {
		return
	}
	f := visionFilters()[p.emu.Vision]
	if f == nil {
		return
	}
	// A blur goes on beyond the window, with what is at its edges.
	pad := 0
	if out := f.Reach(0, 0); out > 0 {
		pad = min(int(math.Ceil(out*scale)), 1000)
	}
	r := dst.Rect
	from := dst
	if pad > 0 {
		from = image.NewNRGBA(r.Inset(-pad))
		for y := from.Rect.Min.Y; y < from.Rect.Max.Y; y++ {
			row := from.Pix[from.PixOffset(from.Rect.Min.X, y):][:4*from.Rect.Dx()]
			at := min(max(y, r.Min.Y), r.Max.Y-1)
			line := dst.Pix[dst.PixOffset(r.Min.X, at):][:4*r.Dx()]
			copy(row[4*pad:], line)
			for x := range pad {
				copy(row[4*x:], line[:4])
				copy(row[4*(pad+r.Dx()+x):], line[len(line)-4:])
			}
		}
	}
	s := skia.Copy(from, from.Rect)
	b := s.Rect
	f.Apply(s, css.Matrix{A: scale, D: scale},
		[4]float64{float64(b.Min.X) / scale, float64(b.Min.Y) / scale, float64(b.Max.X) / scale, float64(b.Max.Y) / scale},
		float64(b.Dx())/scale, float64(b.Dy())/scale, color.NRGBA{A: 255})
	s.Draw(dst, 1, 1)
}

// noCookies reports whether document.cookie is switched off.
func (p *Page) driven() bool { return p.emu.Emulation != nil && p.emu.Driven }

func (p *Page) noCookies() bool { return p.emu.Emulation != nil && p.emu.NoCookies }
