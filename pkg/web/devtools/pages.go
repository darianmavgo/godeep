package devtools

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"mime"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/puremedia/pic"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The commands of Page that aren't about where the tab is (InspectorPageAgent and
// PageHandler).

func init() { Join("Page", newPageMore) }

type pageMore struct {
	s     *Session
	next  int
	first map[string]func() // ends a script for new documents, by its identifier
	lax   func()            // ends setBypassCSP
}

func newPageMore(s *Session) Part {
	p := &pageMore{s: s, first: map[string]func(){}}
	return Part{Close: func() {
		p.strict()
		for id, stop := range p.first {
			stop()
			delete(p.first, id)
		}
	}, Commands: Commands{
		"getResourceTree":                     p.tree,
		"getResourceContent":                  p.content,
		"searchInResource":                    p.search,
		"getLayoutMetrics":                    p.metrics,
		"captureScreenshot":                   p.picture,
		"captureSnapshot":                     p.archive,
		"addScriptToEvaluateOnNewDocument":    p.add,
		"removeScriptToEvaluateOnNewDocument": p.remove,
		"addScriptToEvaluateOnLoad":           p.add, // both are the old names, and take only source
		"removeScriptToEvaluateOnLoad":        p.remove,
		"getAdScriptAncestry":                 func(*Call) (any, error) { return map[string]any{}, nil }, // no script is known as an ad's
		"bringToFront":                        p.front,
		"disable":                             func(*Call) (any, error) { p.strict(); return nil, nil },
		"setBypassCSP":                        p.bypassCSP,
		"stopLoading":                         p.stopLoad,
		"createIsolatedWorld":                 func(c *Call) (any, error) { return p.s.run.isolated(c) },
	}}
}

// kinds are the protocol's types of what content.NetworkEntry has, and what such a
// file is if its address doesn't say.
var kinds = map[string][2]string{
	"document": {"Document", "text/html"}, "script": {"Script", "text/javascript"}, "stylesheet": {"Stylesheet", "text/css"},
	"image": {"Image", "image/png"}, "font": {"Font", "font/woff2"},
}

// strict has the pages keep to their policies again.
func (p *pageMore) strict() {
	if p.lax != nil {
		p.lax()
		p.lax = nil
	}
}

func (p *pageMore) bypassCSP(c *Call) (any, error) {
	var in struct{ Enabled bool }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if p.strict(); in.Enabled {
		p.lax = p.s.target.Watch().Lax()
	}
	return nil, nil
}

func (p *pageMore) stopLoad(*Call) (any, error) {
	if t, ok := p.s.target.(Stopper); ok {
		t.StopLoading()
	}
	return nil, nil
}

func (p *pageMore) archive(c *Call) (any, error) {
	var in struct{ Format *string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Format != nil && *in.Format != "mhtml" {
		return nil, errors.New("Unsupported snapshot format")
	}
	if c.Page == nil {
		return nil, errNoPage
	}
	answer := c.Later()
	c.Page.Archive(p.s.FrameID(), func(file []byte) { answer(map[string]any{"data": string(file)}, nil) })
	return nil, nil
}

func (p *pageMore) front(c *Call) (any, error) {
	if f, ok := p.s.target.(ShownFocuser); ok {
		answer := c.Later()
		f.FocusThen(func() { answer(nil, nil) })
		return nil, nil
	}
	if f, ok := p.s.target.(Focuser); ok {
		f.Focus()
	}
	return nil, nil
}

func (p *pageMore) tree(*Call) (any, error) {
	return map[string]any{"frameTree": p.s.frameTree(func(page *content.Page, of map[string]any) { of["resources"] = filesOf(page) })}, nil
}

// filesOf is what the page has loaded, but for the frames in it.
func filesOf(page *content.Page) []any {
	files, seen := []any{}, map[string]bool{}
	if page != nil {
		for _, e := range page.NetworkSnapshot() {
			kind, ok := kinds[e.Kind]
			address, _, _ := strings.Cut(e.URL, "#")
			if !ok || e.Kind == "document" || seen[address] {
				continue
			}
			seen[address] = true
			f := map[string]any{"url": address, "type": kind[0], "mimeType": kind[1], "contentSize": e.Bytes}
			if u, err := url.Parse(address); err == nil && (e.Kind == "image" || e.Kind == "font") {
				t, _, _ := mime.ParseMediaType(mime.TypeByExtension(path.Ext(u.Path)))
				f["mimeType"] = cmp.Or(t, kind[1])
			}
			if e.Error != "" && e.Status == 0 {
				f["failed"] = true
			}
			files = append(files, f)
		}
	}
	return files
}

// load gives done the text of a file of the page: the kept one, as the page has it.
func (p *pageMore) load(c *Call, frame, address string, done func(text string, plain bool) (any, error)) (any, error) {
	page := p.s.pageOf(frame)
	if page == nil {
		return nil, &Error{Code: serverError, Message: "No frame for given id found"}
	}
	if u, err := url.Parse(address); err == nil && u.Opaque == "" && u.Host != "" { // without dots, as files are asked for
		address = fetch.Resolve(u, u).String()
	}
	resource := "Other"
	switch u, _, _ := strings.Cut(page.URL, "#"); {
	case u == address:
		resource = "Document"
	default:
		for _, e := range page.NetworkSnapshot() {
			if at, _, _ := strings.Cut(e.URL, "#"); at == address && kinds[e.Kind][0] != "" {
				resource = kinds[e.Kind][0]
			}
		}
	}
	u, err := url.Parse(address)
	if err != nil || resource == "Other" {
		return nil, &Error{Code: serverError, Message: "No resource with given URL found"}
	}
	answer := c.Later()
	give := func(res *fetch.Response, _ error) {
		if res == nil {
			answer(nil, errors.New("Content unavailable. Resource was not cached"))
			return
		}
		kind := res.Header.Get("Content-Type")
		if !textual(resource, kind) {
			answer(done(base64.StdEncoding.EncodeToString(res.Body), false))
			return
		}
		answer(done(page.Decoded(kind, res.Body), true))
	}
	// What a service worker made is nowhere else.
	if res := page.Came(); resource == "Document" && res != nil && len(res.Body) > 0 {
		give(res, nil)
		return nil, nil
	}
	if n := p.s.lends.Load(); n != nil {
		if res := n.has(address); res != nil {
			give(res, nil)
			return nil, nil
		}
	}
	if err := page.LoadForTools(u, "force-cache", "include", true, give); err != nil {
		answer(nil, errors.New("Content unavailable. Resource was not cached"))
	}
	return nil, nil
}

func (p *pageMore) content(c *Call) (any, error) {
	var in struct {
		FrameID string `json:"frameId"`
		URL     string `json:"url"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return p.load(c, in.FrameID, in.URL, func(text string, plain bool) (any, error) {
		return map[string]any{"content": text, "base64Encoded": !plain}, nil
	})
}

func (p *pageMore) search(c *Call) (any, error) {
	var in struct {
		FrameID string `json:"frameId"`
		URL     string `json:"url"`
		searchFor
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return p.load(c, in.FrameID, in.URL, func(text string, plain bool) (any, error) { return in.in(text) })
}

func (p *pageMore) metrics(c *Call) (any, error) {
	if c.Page == nil {
		return nil, errNoPage
	}
	w, h, x, y := c.Page.Viewport()
	all, tall := c.Page.Extent()
	ratio := c.Page.PixelRatio()
	layout := func(k float64) map[string]any {
		return map[string]any{"pageX": math.Floor(x * k), "pageY": math.Floor(y * k), "clientWidth": math.Ceil(w * k), "clientHeight": math.Ceil(h * k)}
	}
	vx, vy, vw, vh, scale := c.Page.Visual()
	visual := func(k float64) map[string]any {
		return map[string]any{"offsetX": vx, "offsetY": vy, "pageX": x + vx, "pageY": y + vy, "clientWidth": vw * k, "clientHeight": vh * k, "scale": scale, "zoom": 1}
	}
	size := func(k float64) map[string]any {
		return map[string]any{"x": 0, "y": 0, "width": math.Floor(all * k), "height": math.Floor(tall * k)}
	}
	return map[string]any{
		"layoutViewport": layout(ratio), "visualViewport": visual(ratio), "contentSize": size(ratio),
		"cssLayoutViewport": layout(1), "cssVisualViewport": visual(1), "cssContentSize": size(1),
	}, nil
}

var errNoPage = &Error{Code: -32603, Message: "Internal error"}

// The longest side of a picture and how many pixels it may have.
const (
	pictureSide = 128<<10 - 1
	pictureArea = 16384 * 16384
)

func (p *pageMore) picture(c *Call) (any, error) {
	in := struct {
		Format  string                                        `json:"format"`
		Quality *int                                          `json:"quality"`
		Clip    *struct{ X, Y, Width, Height, Scale float64 } `json:"clip"`
		Fast    bool                                          `json:"optimizeForSpeed"`
		Beyond  bool                                          `json:"captureBeyondViewport"`
	}{Format: "png"}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if c.Page == nil {
		return nil, errNoPage
	}
	w, h, x, y := c.Page.Viewport()
	scale, tooLarge := c.Page.PixelRatio(), error(invalid("Screenshot clip dimensions are too large"))
	finite := func(v ...float64) bool {
		return !slices.ContainsFunc(v, func(v float64) bool { f := float64(float32(v)); return math.IsInf(f, 0) || math.IsNaN(f) })
	}
	switch {
	case in.Clip != nil && !finite(in.Clip.X, in.Clip.Y, in.Clip.Scale):
		return nil, invalid("Clip parameters must be finite")
	case in.Clip != nil && in.Clip.Width == 0:
		return nil, errors.New("Cannot take screenshot with 0 width.")
	case in.Clip != nil && in.Clip.Height == 0:
		return nil, errors.New("Cannot take screenshot with 0 height.")
	case in.Clip != nil && (in.Clip.Width < 0 || in.Clip.Height < 0 || in.Clip.Scale <= 0):
		return nil, invalid("Clip width, height, and scale must be positive")
	case in.Clip != nil:
		if !in.Beyond { // the clip is of what is in view
			in.Clip.X, in.Clip.Y = in.Clip.X+x, in.Clip.Y+y
		}
		x, y, w, h, scale = in.Clip.X, in.Clip.Y, in.Clip.Width, in.Clip.Height, scale*in.Clip.Scale
	case in.Beyond:
		x, y = 0, 0
		w, h = c.Page.Extent()
		tooLarge = errors.New("Page is too large.")
	}
	if a, b := w*scale, h*scale; !(a > 0 && b > 0 && a <= pictureSide && b <= pictureSide && a*b <= pictureArea) {
		return nil, tooLarge
	}
	quality := 80
	if in.Quality != nil {
		quality = *in.Quality
	}
	if quality < 0 || quality > 100 {
		return nil, invalid("Quality must be in range 0..100")
	}
	answer := c.Later()
	cut := image.Rectangle{}
	over := p.s.Overlay()
	if over != nil && (in.Beyond || !over.Shows()) {
		over = nil // it covers what is in view
	}
	if over != nil && in.Clip != nil {
		wide, high, left, top := c.Page.Viewport()
		if wide*scale > pictureSide || high*scale > pictureSide || wide*high*scale*scale > pictureArea {
			over = nil
		} else {
			at := func(v float64) int { return int(math.Round(v * scale)) }
			cut = image.Rect(at(x-left), at(y-top), at(x-left)+at(w), at(y-top)+at(h))
			if cut.In(image.Rect(0, 0, at(wide), at(high))) {
				x, y, w, h = left, top, wide, high
			} else {
				over = nil
			}
		}
	}
	c.Page.Picture(x, y, w, h, scale, func(img *image.NRGBA) {
		if over != nil {
			over.paintStill(img, scale)
			if !cut.Empty() {
				img = img.SubImage(cut).(*image.NRGBA)
			}
		}
		answer(encoded(img, in.Format, quality, in.Fast))
	})
	return nil, nil
}

func encoded(img *image.NRGBA, format string, quality int, fast bool) (any, error) {
	var b bytes.Buffer
	var err error
	switch format {
	case "png":
		e := png.Encoder{}
		if fast {
			e.CompressionLevel = png.BestSpeed
		} else if img.Rect.Dx()*img.Rect.Dy() <= 4<<20 { // of larger ones it takes too long
			e.CompressionLevel = png.BestCompression
		}
		err = e.Encode(&b, img)
	case "jpeg":
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: max(1, quality)})
	case "webp": // without a loss, whatever the quality
		err = pic.EncodeWebP(&b, img, fast)
	default:
		return nil, invalid("Invalid image format")
	}
	if err != nil {
		return nil, errors.New("Unable to encode screenshot")
	}
	return map[string]any{"data": base64.StdEncoding.EncodeToString(b.Bytes())}, nil
}

func (p *pageMore) add(c *Call) (any, error) {
	var in struct {
		Source string `json:"source"`
		World  string `json:"worldName"`
		Now    bool   `json:"runImmediately"`
		API    bool   `json:"includeCommandLineAPI"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	// The empty document of a new window is there already (IsPausedForNewWindow).
	in.Now = in.Now || p.s.seat != nil && p.s.seat.Awaited()
	p.next++
	id := strconv.Itoa(p.next)
	if in.World != "" {
		stop, err := p.s.run.addApart(apart{in.Source, in.World, in.API}, in.Now)
		if p.first[id] = stop; err != nil {
			return nil, err
		}
	} else {
		f := fetch.FirstScript{Source: in.Source}
		if in.API {
			f.Run = func(rt any) bool { return p.s.run.runMain(in.Source, rt) }
		}
		if p.first[id] = p.s.target.Watch().First(f); in.Now && p.s.page != nil {
			if err := p.s.run.runNow(apart{in.Source, "", in.API}); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"identifier": id}, nil
}

func (p *pageMore) remove(c *Call) (any, error) {
	var in struct {
		Identifier string `json:"identifier"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	stop := p.first[in.Identifier]
	if stop == nil {
		return nil, errors.New("Script not found")
	}
	stop()
	delete(p.first, in.Identifier)
	return nil, nil
}
