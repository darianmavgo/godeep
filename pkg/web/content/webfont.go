package content

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
)

const (
	// maxWebFonts bounds the @font-face rules of one page.
	maxWebFonts = 2000
)

var errNoFont = errors.New("there is no file for it")

// webFontSrc is where a declared web font can be had.
type webFontSrc struct {
	css.FontFace
	script int       // the key of a FontFace that a script made, else 0
	news   *FontNews // once it is here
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
		fonts[i] = webFont(f)
		p.webFonts = append(p.webFonts, webFontSrc{FontFace: f})
	}
	p.fonts.AddWeb(fonts...)
	p.lastBox.Forget()
	p.boxDirty = true
	p.fontsAreOther(nil)
}

// loadWebFonts downloads the web fonts that the last layout needed. The page
// is laid out again as they come.
func (p *Page) loadWebFonts() {
	if !p.unshownFrame {
		p.loadWanted()
	}
}

// loadWanted does that also for a frame that isn't shown.
func (p *Page) loadWanted() {
	if p.fonts == nil || len(p.webFonts) == 0 {
		return
	}
	for _, n := range p.fonts.Wanted() {
		src := p.webFonts[n]
		if f := p.scriptFonts[src.script]; f != nil && f.asked {
			continue // on its way
		}
		p.getFont(src, n)
	}
}

// getFont downloads the font src, number n of webFonts unless it is a script's.
func (p *Page) getFont(src webFontSrc, n int) {
	rt, ctx, fonts := p.Runtime, p.ctxOrBG(), p.fonts
	if rt != nil {
		rt.Begin() // a page that settles waits for its fonts
	}
	p.fontsComing++
	from := p.from(nil)
	var sheets []cssReferrer
	for _, u := range src.URLs {
		sheets = append(sheets, p.cssReferrers[u])
	}
	off := p.emu.Emulation != nil && p.emu.NoLocalFonts
	p.spawn(func(context.Context) {
		var data []byte
		found := ""
		local := false
		err := errNoFont
		for i, u := range src.URLs {
			if name, ok := strings.CutPrefix(u, css.LocalFont); ok {
				if data = nil; !off {
					data = skia.LocalFont(name)
				}
				if err = errNoFont; data != nil {
					err, local = nil, true
					break
				}
				continue
			}
			if p.fetcher == nil {
				break
			}
			if data, err = p.sharedFont(ctx, u, from, sheets[i]); err == nil && len(data) > 0 {
				found = u
				break
			}
		}
		p.fontMu.Lock()
		p.fontsIn = append(p.fontsIn, func() {
			p.fontsComing--
			lerr := error(nil)
			if f := p.scriptFonts[src.script]; f == nil {
				lerr = fonts.LoadWeb(n, data)
				if local {
					fonts.MarkLocal(n)
				}
			} else {
				if lerr = skia.CheckFont(data); lerr == nil {
					f.data = data
				}
				if f.n >= 0 {
					_ = p.fonts.LoadWeb(f.n, data)
					if local {
						p.fonts.MarkLocal(f.n)
					}
				}
			}
			if err == nil {
				err = lerr
			}
			p.fontsAreOther(nil)
			if err == nil && !local {
				news := newsOf(&src.FontFace, cmp.Or(resolveImageCacheKey(p.Base, found), found), data)
				if src.script == 0 && n < len(p.webFonts) && fonts == p.fonts {
					p.webFonts[n].news = news
				}
				p.fontsAreOther(news)
			}
			p.fontsTold = append(p.fontsTold, fontNews{src.key(n), err == nil})
			if err != nil {
				p.Warnings = append(p.Warnings, "font "+src.Name+": "+err.Error())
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

// fontsPending reports whether what the page shows waits for a font.
func (p *Page) fontsPending() bool {
	p.settleStyles(nil)
	if len(p.webFonts) > 0 {
		p.ensureBox()
	}
	return p.fontsComing > 0
}

// tellFonts tells scripts of the fonts that have come or can't be had, and
// settles document.fonts.ready once every font has.
func (p *Page) tellFonts() {
	news := p.fontsTold
	p.fontsTold = nil
	for _, f := range news {
		_, _ = p.Runtime.Call("__fontDone", f.key, f.ok)
	}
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
	p.fontsChanged()
	return true
}

// fontsChanged has the page laid out again, for its fonts are others now.
func (p *Page) fontsChanged() {
	p.lastBox.Forget()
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

// fontFile is a font on its way, or here.
type fontFile struct {
	done chan struct{}
	data []byte
	err  error
}

// sharedFont is fetchFont for a file that several rules may name, one for each
// weight: it is asked for once, unless that failed before.
func (p *Page) sharedFont(ctx context.Context, ref string, from fetchFrom, sr cssReferrer) ([]byte, error) {
	p.fontMu.Lock()
	f := p.fontFiles[ref]
	first := f == nil
	if first {
		f = &fontFile{done: make(chan struct{})}
		if p.fontFiles == nil {
			p.fontFiles = map[string]*fontFile{}
		}
		p.fontFiles[ref] = f
	}
	p.fontMu.Unlock()
	if !first {
		select {
		case <-f.done:
			return f.data, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer close(f.done)
	if f.data, f.err = p.fetchFont(ctx, ref, from, sr); f.err != nil {
		p.fontMu.Lock()
		delete(p.fontFiles, ref)
		p.fontMu.Unlock()
	}
	return f.data, f.err
}

func (p *Page) fetchFont(ctx context.Context, ref string, from fetchFrom, sr cssReferrer) ([]byte, error) {
	start := time.Now()
	b, meta, err := p.fetchSubresourceWithMeta(ctx, ref, "font", from, "*/*", sr.url, sr.policy, true)
	if u, perr := url.Parse(meta.URL); perr == nil && strings.HasPrefix(u.Scheme, "http") {
		e := NetworkEntry{Kind: "font", Method: http.MethodGet, URL: meta.URL, Status: meta.Status, Request: meta.Request, DurationMS: time.Since(start).Milliseconds(),
			Bytes: len(b), Referer: meta.Referer, Origin: meta.Origin}
		if err != nil {
			e.Error = err.Error()
		}
		p.AddNetwork(e)
	}
	return b, err
}
