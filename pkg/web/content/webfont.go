package content

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

const (
	// maxWebFonts bounds the @font-face rules of one page.
	maxWebFonts = 2000
)

// webFontSrc is where a declared web font can be had.
type webFontSrc struct {
	family string
	urls   []string
}

// declareWebFonts registers the @font-face rules of a stylesheet.
func (p *Page) declareWebFonts(sheet string) {
	w, h := p.viewportW, p.viewportH
	if w <= 0 {
		w = DefaultViewport
	}
	if h <= 0 {
		h = 600
	}
	faces := css.FontFaces(sheet, css.Screen{W: w, H: h, Ratio: p.PixelRatio(), Dark: p.DarkMode()}.Matches)
	if room := maxWebFonts - len(p.webFonts); len(faces) > room {
		faces = faces[:room]
	}
	if len(faces) == 0 || p.fonts == nil {
		return
	}
	fonts := make([]skia.WebFont, len(faces))
	for i, f := range faces {
		fonts[i] = skia.WebFont{Family: f.Family, MinWeight: f.MinWeight, MaxWeight: f.MaxWeight, Italic: f.Italic, Ranges: f.Ranges}
		p.webFonts = append(p.webFonts, webFontSrc{family: f.Family, urls: f.URLs})
	}
	p.fonts.AddWeb(fonts...)
	p.boxDirty = true
}

// loadWebFonts downloads the web fonts that the last layout needed. The page
// is laid out again as they come.
func (p *Page) loadWebFonts() {
	if p.fonts == nil || len(p.webFonts) == 0 {
		return
	}
	for _, n := range p.fonts.Wanted() {
		src := p.webFonts[n]
		if p.fetcher == nil {
			_ = p.fonts.LoadWeb(n, nil)
			continue
		}
		rt, ctx, fonts := p.Runtime, p.ctxOrBG(), p.fonts
		if rt != nil {
			rt.Begin() // a page that settles waits for its fonts
		}
		p.fontsComing++
		from := p.from(nil)
		var sheets []cssReferrer
		for _, u := range src.urls {
			sheets = append(sheets, p.cssReferrers[u])
		}
		p.spawn(func(context.Context) {
			var data []byte
			var err error
			for i, u := range src.urls {
				if data, err = p.fetchFont(ctx, u, from, sheets[i]); err == nil && len(data) > 0 {
					break
				}
			}
			p.fontMu.Lock()
			p.fontsIn = append(p.fontsIn, func() {
				p.fontsComing--
				if lerr := fonts.LoadWeb(n, data); err == nil {
					err = lerr
				}
				if err != nil {
					p.Warnings = append(p.Warnings, "font "+src.family+": "+err.Error())
				}
			})
			p.fontMu.Unlock()
			if rt != nil {
				rt.Post(func() {
					p.applyWebFonts()
					p.tellFonts()
					rt.Done()
				})
			}
			if p.onUpdate != nil && ctx.Err() == nil {
				p.onUpdate()
			}
		})
	}
}

// fontsPending reports whether what the page shows waits for a font.
func (p *Page) fontsPending() bool {
	p.settleStyles(nil)
	if len(p.webFonts) > 0 {
		p.ensureBox()
	}
	return p.fontsComing > 0
}

// tellFonts settles document.fonts.ready once every font has come.
func (p *Page) tellFonts() {
	if p.fontsAsked && !p.fontsPending() {
		p.fontsAsked = false
		_, _ = p.Runtime.Call("__fontsReady")
	}
}

// applyWebFonts takes the fonts that have come and reports whether there were
// any.
func (p *Page) applyWebFonts() bool {
	p.fontMu.Lock()
	in := p.fontsIn
	p.fontsIn = nil
	p.fontMu.Unlock()
	for _, f := range in {
		f()
	}
	if len(in) == 0 {
		return false
	}
	p.boxDirty, p.frameDirty = true, true
	for n := range p.svgCache { // drawn again if it has text
		written := false
		n.Walk(func(c *dom.Node) { written = written || c.Type == dom.TypeElement && c.Tag == "text" })
		if written {
			delete(p.svgCache, n)
			p.svgsDirty = true
		}
	}
	if p.styler != nil && p.styler.FontsChanged() {
		p.stylesDirty = true
	}
	return true
}

// fontMetrics tells styles about a font, for lengths such as 2ch.
func (p *Page) fontMetrics(family string, size float64, weight int, italic bool) css.FontMetrics {
	f := p.fonts.Face(family, size, weight, italic)
	if f == nil || f.Face == nil {
		return css.FontMetrics{}
	}
	m := f.Face.Metrics()
	return css.FontMetrics{
		Zero: f.Measure("0"),
		X:    float64(m.XHeight) / 64,
		Cap:  float64(m.CapHeight) / 64,
		Line: f.Ascent + f.Descent + f.LineGap,
	}
}

func (p *Page) fetchFont(ctx context.Context, ref string, from fetchFrom, sr cssReferrer) ([]byte, error) {
	start := time.Now()
	b, meta, err := p.fetchSubresourceWithMeta(ctx, ref, "font", from, "*/*", sr.url, sr.policy, true)
	if u, perr := url.Parse(meta.URL); perr == nil && strings.HasPrefix(u.Scheme, "http") {
		e := NetworkEntry{Kind: "font", Method: http.MethodGet, URL: meta.URL, Status: meta.Status, DurationMS: time.Since(start).Milliseconds(),
			Bytes: len(b), Referer: meta.Referer, Origin: meta.Origin}
		if err != nil {
			e.Error = err.Error()
		}
		p.AddNetwork(e)
	}
	return b, err
}
