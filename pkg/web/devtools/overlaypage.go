package devtools

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"image"
	"io"
	"log"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// What is drawn over the page is drawn as in Chromium 162: by a page of its own, whose
// script (devtools-frontend/src/inspector_overlay, as Chromium's build makes it) is
// packed unchanged by tools/devtoolsfrontend. Its license is that of the frontend.
//
//go:embed overlay.js.br
var overlayPacked []byte

var overlayScript = sync.OnceValue(func() string {
	b, err := io.ReadAll(brotli.NewReader(bytes.NewReader(overlayPacked)))
	if err != nil {
		panic("devtools: overlay.js.br: " + err.Error()) // it is a part of the program
	}
	return string(b)
})

// overlayPage is that page.
type overlayPage struct {
	o      *Overlay
	p      *content.Page
	stop   context.CancelFunc
	script strings.Builder // what is to be done
	stale  bool            // what it shows is of before
	taken  bool            // its script took an event
	name   string          // of the drawing it is set to
	broken bool
}

func (d *overlayPage) close() {
	if d == nil || d.p == nil {
		return
	}
	d.stop()
	if err := d.p.Close(); err != nil {
		log.Printf("devtools: the overlay's page: %v", err)
	}
	d.p = nil
}

// do has the page's script do something with v.
func (d *overlayPage) do(what string, v any) {
	b, err := json.Marshal([]any{what, v})
	if err != nil {
		log.Printf("devtools: %s: %v", what, err)
		return
	}
	d.script.WriteString("dispatch(")
	d.script.Write(b)
	d.script.WriteString(");\n")
}

func (d *overlayPage) load(w, h float64) error {
	ctx, stop := context.WithCancel(context.Background())
	opt := content.Options{ViewportWidth: w, ViewportHeight: h, Fetcher: &fetch.Fetcher{Bundle: bundle, DisableCache: true}, WallClock: true}
	opt.Prepare = func(p *content.Page) error {
		err := p.Runtime.Register("__overlaySays", func(a []any) (any, error) {
			if len(a) > 0 {
				s, _ := a[0].(string)
				if d.taken = true; d.o.tool != nil && d.o.tool.heard != nil {
					d.o.tool.heard(json.RawMessage(s))
				}
			}
			return nil, nil
		})
		if err != nil {
			return err
		}
		return p.Runtime.Eval(`(() => { const say = __overlaySays; delete globalThis.__overlaySays;
globalThis.InspectorOverlayHost = {send(m) { say(JSON.stringify(m)); }}; })()`, "overlay-host")
	}
	p, err := content.LoadHTMLWithOptions(ctx, Address+"overlay.html", "<script>"+overlayScript()+"</script>", opt)
	if err != nil {
		stop()
		return err
	}
	d.p, d.stop = p, stop
	return nil
}

// Shows reports whether there is something to draw over the page.
func (o *Overlay) Shows() bool { return o.tool != nil || o.hinge != nil || o.cutout != nil || o.held || o.layers }

// Paint draws all of the overlay on dst, the picture of the window, at scale pixels for each of its
// own. zoom is how many of these the page has for one of its pixels. The page is laid out.
func (o *Overlay) Paint(dst *image.NRGBA, scale, zoom float64) {
	if !o.Shows() || dst.Bounds().Empty() {
		return
	}
	o.drawAreas(dst, scale, zoom)
	t := o.tool
	if t == nil {
		if o.hinge == nil && o.cutout == nil {
			return
		}
		t = &tool{page: "highlight", draw: func() {}}
	}
	w, h := float64(dst.Bounds().Dx())/scale, float64(dst.Bounds().Dy())/scale
	if o.draws == nil {
		o.draws = &overlayPage{o: o}
	}
	d := o.draws
	if d.broken {
		return
	}
	if d.p == nil {
		if err := d.load(w, h); err != nil {
			d.broken = true
			log.Printf("devtools: the overlay's page: %v", err)
			return
		}
		d.do("setPlatform", platform())
	}
	o.scale = zoom
	d.p.SetPixelRatio(scale)
	d.p.SetViewport(w, h)
	if d.name != t.page {
		d.do("setOverlay", t.page)
		d.name = t.page
	}
	size := obj{"width": int(w), "height": int(h)}
	d.do("reset", obj{"deviceScaleFactor": scale, "emulationScaleFactor": 1, "pageScaleFactor": 1, "viewportSize": size,
		"viewportSizeForMediaQueries": obj{"width": w / zoom, "height": h / zoom}, "pageZoomFactor": zoom, "scrollX": 0, "scrollY": 0})
	t.draw()
	if t.under && !o.stays.empty() {
		o.drawStaying()
	}
	if t.page == "highlight" {
		o.drawParts()
	}
	d.do("drawingFinished", "")
	script := d.script.String()
	d.script.Reset()
	if err := d.p.Runtime.Eval(script, "overlay"); err != nil {
		log.Printf("devtools: the overlay's page: %v", err)
	}
	d.stale = false
	d.p.RenderOver(dst, scale)
}

// paintStill draws the overlay on a picture that a client has asked for, at scale pixels for
// each of the page's. The window's own size stays.
func (o *Overlay) paintStill(dst *image.NRGBA, scale float64) {
	defer func(was float64) { o.scale = was }(o.scale)
	o.Paint(dst, scale, 1)
}
