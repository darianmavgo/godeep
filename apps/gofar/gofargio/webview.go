package gofargio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"godeep/apps/gofar"
	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	weblayout "godeep/pkg/web/layout"
	webpaint "godeep/pkg/web/paint"
)

// webState holds the live Blink DOM/CSS/layout/paint + QuickJS viewport state
// for an HTML/web tab.
type webState struct {
	page     *content.Page
	rawBytes int

	box      *weblayout.Box
	docW     float64
	docH     float64
	layoutW  float64
	viewW    float64
	viewH    float64
	scrollY  float64
	scrollMx float64
	focused  *dom.Node

	// Cached painted viewport slice (paint.ImageOp).
	cacheImg     *image.NRGBA
	cacheOp      paint.ImageOp
	cacheValid   bool
	cacheScrollY int
	cacheSize    image.Point
	cacheScale   float64
	cacheFocused *dom.Node
	dirtyLayout  bool
	dirtyPaint   bool

	// Hover & input routing tags.
	hoverPtr  bool
	hoverText bool
	viewTag   int
}

func (ws *webState) reset() {
	if ws.page != nil {
		_ = ws.page.Close()
		ws.page = nil
	}
	ws.rawBytes = 0
	ws.box = nil
	ws.docW, ws.docH = 0, 0
	ws.layoutW = 0
	ws.scrollY, ws.scrollMx = 0, 0
	ws.focused = nil
	ws.cacheValid = false
	ws.cacheFocused = nil
	ws.dirtyLayout = false
	ws.dirtyPaint = false
	ws.hoverPtr = false
	ws.hoverText = false
}

// loadTarget resolves and loads target for a tab.
// HTML/web targets (`http://`, `https://`, `godeep://`, `.html`/`.htm`, or HTML responses)
// load through pkg/web/content (Blink DOM/CSS + QuickJS).
// Banquet/SQLite targets and non-HTML files fall back to opt.Open / gofar.DetectAndParse.
func (w *Tab) loadTarget(ctx context.Context, target string, vw, vh float64) (doc *gofar.Document, page *content.Page, rawSize int, finalTarget string, err error) {
	if vw <= 0 {
		vw = content.DefaultViewport
	}
	if vh <= 0 {
		vh = 640
	}
	f := w.win.ensureFetcher()
	st := w.opt.Store

	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		trimmed = HomeURL
	}

	// 1. Built-in godeep:// pages.
	if isBuiltInURL(trimmed) {
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "godeep://banquet/") {
			trimmed = strings.TrimPrefix(trimmed, trimmed[:len("godeep://banquet/")])
		} else {
			p, n, lerr := loadBuiltInPage(ctx, trimmed, vw, vh, f, st)
			return nil, p, n, trimmed, lerr
		}
	}

	// 2. Banquet / SQLite database targets always use the Banquet grid path.
	if _, isBanquet := gofar.ParseBanquet(trimmed); isBanquet && !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		if w.opt.Open != nil {
			d, oerr := w.opt.Open(ctx, trimmed)
			return d, nil, 0, trimmed, oerr
		}
		d, oerr := gofar.OpenPage(ctx, trimmed, os.ReadFile, nil)
		return d, nil, 0, trimmed, oerr
	}

	// Helper to read a local file via opt.ReadFile or host os.ReadFile.
	readLocal := func(p string) ([]byte, error) {
		if w.opt.ReadFile != nil {
			return w.opt.ReadFile(ctx, p)
		}
		return os.ReadFile(p)
	}
	existsLocal := func(p string) bool {
		if w.opt.ReadFile != nil {
			_, rerr := w.opt.ReadFile(ctx, p)
			return rerr == nil
		}
		st, serr := os.Stat(p)
		return serr == nil && !st.IsDir()
	}

	norm := gofar.NormalizeTarget(trimmed, existsLocal)

	// 3. HTTP / HTTPS web pages.
	if strings.HasPrefix(norm, "http://") || strings.HasPrefix(norm, "https://") {
		start := time.Now()
		res, ferr := f.Get(ctx, norm)
		dur := time.Since(start)
		var se *fetch.StatusError
		if ferr != nil && !(errors.As(ferr, &se) && res != nil && len(res.Body) > 0) {
			return nil, nil, 0, norm, ferr
		}
		finalURL := norm
		if res.URL != "" {
			finalURL = res.URL
		}
		ct := ""
		if res.Header != nil {
			ct = res.Header.Get("Content-Type")
		}
		if isHTMLContent(ct, finalURL, res.Body) {
			p, lerr := content.LoadHTMLWithOptions(ctx, finalURL, string(res.Body), content.Options{
				ViewportWidth:  vw,
				ViewportHeight: vh,
				Fetcher:        f,
				Store:          st,
				WallClock:      true,
			})
			if p != nil {
				status := res.StatusCode
				if status == 0 {
					status = http.StatusOK
				}
				errMsg := ""
				if ferr != nil {
					errMsg = ferr.Error()
				}
				p.PrependNetwork(content.NetworkEntry{
					Kind:       "document",
					Method:     http.MethodGet,
					URL:        finalURL,
					Status:     status,
					DurationMS: dur.Milliseconds(),
					Bytes:      len(res.Body),
					Error:      errMsg,
				})
			}
			return nil, p, len(res.Body), finalURL, lerr
		}
		// Non-HTML HTTP response (image, PDF, SQLite, JSON, plain text).
		d, perr := gofar.DetectAndParse(finalURL, res.Body)
		return d, nil, len(res.Body), finalURL, perr
	}

	// 4. Local file or file:// URL.
	localPath := strings.TrimPrefix(norm, "file://")
	ext := strings.ToLower(filepath.Ext(localPath))
	raw, rerr := readLocal(localPath)
	if rerr == nil && (ext == ".html" || ext == ".htm" || looksLikeHTMLBytes(raw)) {
		pageURL := localFileURL(localPath)
		p, lerr := content.LoadHTMLWithOptions(ctx, pageURL, string(raw), content.Options{
			ViewportWidth:  vw,
			ViewportHeight: vh,
			Fetcher:        f,
			Store:          st,
			WallClock:      true,
		})
		if p != nil {
			p.PrependNetwork(content.NetworkEntry{
				Kind:   "document",
				Method: http.MethodGet,
				URL:    pageURL,
				Status: http.StatusOK,
				Bytes:  len(raw),
			})
		}
		return nil, p, len(raw), norm, lerr
	}

	// 5. Fallback to opt.Open (handles Banquet paths, images, PDFs, Markdown, plain text, custom openers).
	if w.opt.Open != nil {
		d, oerr := w.opt.Open(ctx, norm)
		return d, nil, 0, norm, oerr
	}
	if rerr != nil {
		return nil, nil, 0, norm, rerr
	}
	d, perr := gofar.DetectAndParse(norm, raw)
	return d, nil, len(raw), norm, perr
}

func localFileURL(p string) string {
	if strings.HasPrefix(p, "file://") {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
		return u.String()
	}
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimLeft(filepath.ToSlash(p), "/")}
	return u.String()
}

func isHTMLContent(contentType, rawURL string, body []byte) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = strings.TrimSpace(ct[:semi])
	}
	switch ct {
	case "text/html", "application/xhtml+xml":
		return true
	}
	if strings.HasPrefix(ct, "image/") || ct == "application/pdf" || ct == "application/json" || ct == "text/plain" {
		return false
	}
	// Check SQLite magic.
	if len(body) >= 16 && string(body[:16]) == "SQLite format 3\x00" {
		return false
	}
	// Check PDF magic.
	if len(body) >= 5 && bytes.HasPrefix(body, []byte("%PDF-")) {
		return false
	}
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(pathpkg.Ext(u.Path))
		if ext == ".html" || ext == ".htm" {
			return true
		}
	}
	return looksLikeHTMLBytes(body)
}

func looksLikeHTMLBytes(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	n := min(len(data), 1024)
	s := strings.ToLower(strings.TrimSpace(string(data[:n])))
	return strings.HasPrefix(s, "<!doctype html") ||
		strings.HasPrefix(s, "<html") ||
		strings.Contains(s, "<head") ||
		strings.Contains(s, "<body") ||
		strings.Contains(s, "<title") ||
		strings.HasPrefix(s, "<div") ||
		strings.HasPrefix(s, "<h1")
}

// ---- Web viewport layout, caching, painting, and events

// EnsureWebLayout guarantees the Blink layout tree is up to date for the given
// viewport CSS width and height, returning the root layout box.
func (w *Tab) EnsureWebLayout(viewCSSW, viewCSSH float64) *weblayout.Box {
	ws := &w.web
	if ws.page == nil {
		return nil
	}
	if viewCSSW <= 0 {
		viewCSSW = content.DefaultViewport
	}
	if viewCSSH <= 0 {
		viewCSSH = 600
	}
	ws.viewW, ws.viewH = viewCSSW, viewCSSH

	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
	if ws.box == nil || ws.dirtyLayout || math.Abs(ws.layoutW-viewCSSW) > 0.5 || ws.cacheFocused != ws.focused {
		ws.page.ScrollTo(0, ws.scrollY)
		ws.box = ws.page.LayoutFocused(viewCSSW, ws.focused)
		ws.docW, ws.docH = ws.box.Extent()
		ws.layoutW = viewCSSW
		ws.dirtyLayout = false
		ws.dirtyPaint = true
	}
	ws.scrollMx = math.Max(0, ws.docH-viewCSSH)
	if ws.scrollY < 0 {
		ws.scrollY = 0
	}
	if ws.scrollY > ws.scrollMx {
		ws.scrollY = ws.scrollMx
	}
	return ws.box
}

// PaintWebViewport rasterizes (or reuses the cached NRGBA slice of) the visible
// web viewport at device size viewPx and DPI scale.
func (w *Tab) PaintWebViewport(viewPx image.Point, scale float64) *image.NRGBA {
	ws := &w.web
	if ws.page == nil || viewPx.X <= 0 || viewPx.Y <= 0 {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	w.EnsureWebLayout(float64(viewPx.X)/scale, float64(viewPx.Y)/scale)
	if ws.box == nil {
		return nil
	}
	scrollPx := int(math.Round(ws.scrollY * scale))
	if ws.cacheValid && !ws.dirtyPaint &&
		ws.cacheSize == viewPx &&
		ws.cacheScrollY == scrollPx &&
		math.Abs(ws.cacheScale-scale) < 0.001 &&
		ws.cacheFocused == ws.focused {
		return ws.cacheImg
	}
	if ws.cacheImg == nil || ws.cacheImg.Bounds().Size() != viewPx {
		ws.cacheImg = image.NewNRGBA(image.Rect(0, 0, viewPx.X, viewPx.Y))
	}
	ws.cacheImg.Rect = image.Rect(0, scrollPx, viewPx.X, scrollPx+viewPx.Y)
	webpaint.PaintScaled(ws.cacheImg, ws.box, scale)
	ws.cacheImg.Rect = image.Rect(0, 0, viewPx.X, viewPx.Y)

	ws.cacheOp = paint.NewImageOp(ws.cacheImg)
	ws.cacheValid = true
	ws.dirtyPaint = false
	ws.cacheSize = viewPx
	ws.cacheScrollY = scrollPx
	ws.cacheScale = scale
	ws.cacheFocused = ws.focused
	return ws.cacheImg
}

// webView renders the active content.Page inside gtx, handling scroll, pointer
// hover/click hit-testing, DOM focus/typing, and cached paint.ImageOp blitting.
func (w *Tab) webView(gtx layout.Context) {
	ws := &w.web
	if ws.page == nil {
		return
	}
	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	scale := float64(gtx.Metric.PxPerDp)
	if scale <= 0 {
		scale = 1
	}
	viewCSSW := float64(size.X) / scale
	viewCSSH := float64(size.Y) / scale

	w.EnsureWebLayout(viewCSSW, viewCSSH)
	w.drainPageSignals()

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	w.handleWebEvents(gtx, scale, viewCSSH)

	// Re-check signals & DOM mutations triggered by click/key/input events.
	w.drainPageSignals()
	if ws.page == nil {
		return
	}
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}

	// Set appropriate pointer cursor.
	switch {
	case ws.hoverPtr:
		pointer.CursorPointer.Add(gtx.Ops)
	case ws.hoverText:
		pointer.CursorText.Add(gtx.Ops)
	}

	if w.PaintWebViewport(size, scale) != nil {
		ws.cacheOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}

	// Draw a subtle vertical scrollbar indicator when the page overflows.
	if ws.scrollMx > 0 && ws.docH > 0 {
		barW := max(4, gtx.Dp(6))
		margin := max(2, gtx.Dp(3))
		trackH := max(1, size.Y-2*margin)
		thumbH := max(gtx.Dp(24), int(float64(trackH)*(viewCSSH/ws.docH)))
		if thumbH > trackH {
			thumbH = trackH
		}
		frac := ws.scrollY / ws.scrollMx
		thumbY := margin + int(math.Round(frac*float64(trackH-thumbH)))
		thumbRect := image.Rect(size.X-barW-margin, thumbY, size.X-margin, thumbY+thumbH)
		st := op.Offset(thumbRect.Min).Push(gtx.Ops)
		rrect(gtx, thumbRect.Size(), barW/2, withAlpha(w.pal.dim, 0x80))
		st.Pop()
	}
}

func (w *Tab) drainPageSignals() {
	ws := &w.web
	if ws.page == nil {
		return
	}
	if ws.page.URLDirty {
		ws.page.URLDirty = false
		if ws.page.URL != "" {
			w.bar.SetText(ws.page.URL)
			if w.at >= 0 && w.at < len(w.history) {
				w.history[w.at] = ws.page.URL
			}
		}
	}
	if ws.page.PendingReload {
		ws.page.PendingReload = false
		w.reload()
		return
	}
	if next := strings.TrimSpace(ws.page.PendingNav); next != "" {
		ws.page.PendingNav = ""
		w.navigate(next, true)
	}
}

func (w *Tab) handleWebEvents(gtx layout.Context, scale, viewCSSH float64) {
	ws := &w.web
	tag := &ws.viewTag
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: tag},
			key.Filter{Focus: tag, Name: key.NamePageUp},
			key.Filter{Focus: tag, Name: key.NamePageDown},
			key.Filter{Focus: tag, Name: key.NameUpArrow},
			key.Filter{Focus: tag, Name: key.NameDownArrow},
			key.Filter{Focus: tag, Name: key.NameHome},
			key.Filter{Focus: tag, Name: key.NameEnd},
			key.Filter{Focus: tag, Name: key.NameSpace, Optional: key.ModShift},
			key.Filter{Focus: tag, Name: key.NameReturn},
			key.Filter{Focus: tag, Name: key.NameEnter},
			key.Filter{Focus: tag, Name: key.NameDeleteBackward},
			key.Filter{Focus: tag, Name: key.NameDeleteForward},
			key.Filter{Focus: tag, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: tag, Name: key.NameEscape},
			pointer.Filter{
				Target:  tag,
				Kinds:   pointer.Press | pointer.Move | pointer.Scroll,
				ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			},
		)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case key.EditEvent:
			if ws.focused != nil && isTextInput(ws.focused) && e.Text != "" {
				w.TypeWebText(e.Text)
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			w.handleWebKey(gtx, e, viewCSSH)
		case pointer.Event:
			switch e.Kind {
			case pointer.Scroll:
				w.scrollWebBy(float64(e.Scroll.Y) / scale)
			case pointer.Move:
				docX := float64(e.Position.X) / scale
				docY := float64(e.Position.Y)/scale + ws.scrollY
				w.updateWebHover(docX, docY)
			case pointer.Press:
				if e.Buttons.Contain(pointer.ButtonPrimary) || e.Buttons == 0 {
					gtx.Execute(key.FocusCmd{Tag: tag})
					docX := float64(e.Position.X) / scale
					docY := float64(e.Position.Y)/scale + ws.scrollY
					w.ClickWeb(docX, docY, e.Modifiers)
				}
			}
		}
	}
}

func (w *Tab) scrollWebBy(deltaCSS float64) {
	ws := &w.web
	if ws.page == nil || deltaCSS == 0 {
		return
	}
	next := ws.scrollY + deltaCSS
	if next < 0 {
		next = 0
	}
	if next > ws.scrollMx {
		next = ws.scrollMx
	}
	if math.Abs(next-ws.scrollY) > 0.01 {
		ws.scrollY = next
		ws.page.ScrollTo(0, ws.scrollY)
		ws.dirtyPaint = true
	}
}

func (w *Tab) handleWebKey(gtx layout.Context, e key.Event, viewCSSH float64) {
	ws := &w.web
	inText := ws.focused != nil && isTextInput(ws.focused)
	if inText {
		switch e.Name {
		case key.NameDeleteBackward, key.NameDeleteForward:
			w.BackspaceWebText()
			return
		case key.NameReturn, key.NameEnter:
			if ws.focused.Tag == "textarea" {
				w.TypeWebText("\n")
			} else {
				w.pressEnterInFocused()
			}
			return
		case key.NameEscape:
			w.blurWebFocused()
			return
		case key.NameTab:
			w.focusNextInput(e.Modifiers.Contain(key.ModShift))
			return
		}
		return
	}
	switch e.Name {
	case key.NameDownArrow:
		w.scrollWebBy(56)
	case key.NameUpArrow:
		w.scrollWebBy(-56)
	case key.NamePageDown:
		w.scrollWebBy(math.Max(120, viewCSSH*0.85))
	case key.NamePageUp:
		w.scrollWebBy(-math.Max(120, viewCSSH*0.85))
	case key.NameSpace:
		if e.Modifiers.Contain(key.ModShift) {
			w.scrollWebBy(-math.Max(120, viewCSSH*0.85))
		} else {
			w.scrollWebBy(math.Max(120, viewCSSH*0.85))
		}
	case key.NameHome:
		w.scrollWebBy(-ws.scrollY)
	case key.NameEnd:
		w.scrollWebBy(ws.scrollMx - ws.scrollY)
	case key.NameTab:
		w.focusNextInput(e.Modifiers.Contain(key.ModShift))
	case key.NameReturn, key.NameEnter:
		if ws.focused != nil {
			w.activateFocusedElement()
		}
	}
}

// HitTestWeb returns the deepest DOM node under document coordinates (docX, docY).
func (w *Tab) HitTestWeb(docX, docY float64) *dom.Node {
	if w.web.box == nil {
		w.EnsureWebLayout(w.web.viewW, w.web.viewH)
	}
	if w.web.box == nil {
		return nil
	}
	return w.web.box.HitTest(docX, docY)
}

func (w *Tab) updateWebHover(docX, docY float64) {
	ws := &w.web
	ws.hoverPtr = false
	ws.hoverText = false
	w.hover = ""
	n := w.HitTestWeb(docX, docY)
	if n == nil || ws.page == nil {
		return
	}
	if a := ancestorTag(n, "a"); a != nil && strings.TrimSpace(a.Get("href")) != "" {
		ws.hoverPtr = true
		w.hover = resolveWebHref(ws.page, a.Get("href"))
		return
	}
	if btn := ancestorTag(n, "button"); btn != nil {
		ws.hoverPtr = true
		return
	}
	if inp := ancestorTag(n, "input"); inp != nil {
		if isTextInput(inp) {
			ws.hoverText = true
		} else {
			ws.hoverPtr = true
		}
		return
	}
	if ancestorTag(n, "textarea") != nil {
		ws.hoverText = true
		return
	}
	if ancestorTag(n, "label") != nil {
		ws.hoverPtr = true
	}
}

// ClickWeb performs hit-testing at document CSS coordinates (docX, docY),
// dispatches DOM click/focus events through page.JSDOM / QuickJS, handles
// form submission and checkbox/radio toggles, and navigates links.
// It returns the resolved target URL if a navigation occurred.
func (w *Tab) ClickWeb(docX, docY float64, mods key.Modifiers) string {
	ws := &w.web
	if ws.page == nil {
		return ""
	}
	hit := w.HitTestWeb(docX, docY)
	if hit == nil {
		w.blurWebFocused()
		return ""
	}

	// Resolve <label> clicks to their associated form control.
	if lbl := ancestorTag(hit, "label"); lbl != nil &&
		ancestorTag(hit, "input") == nil &&
		ancestorTag(hit, "textarea") == nil &&
		ancestorTag(hit, "button") == nil &&
		ancestorTag(hit, "a") == nil {
		if ctl := resolveLabelControl(ws.page.Doc, lbl); ctl != nil {
			hit = ctl
		}
	}

	// 1. Check <input> / <textarea>.
	if inp := ancestorTag(hit, "input"); inp != nil {
		if inp.HasAttr("disabled") {
			return ""
		}
		inType := strings.ToLower(strings.TrimSpace(inp.Get("type")))
		switch inType {
		case "checkbox":
			w.setWebFocused(inp)
			if inp.HasAttr("checked") {
				inp.RemoveAttr("checked")
			} else {
				inp.SetAttr("checked", "")
			}
			w.syncJSChecked(inp)
			w.dispatchJSClick(inp)
			w.dispatchJSEvent(inp, "input")
			w.dispatchJSEvent(inp, "change")
			ws.dirtyLayout, ws.dirtyPaint = true, true
			return w.consumePendingNav()
		case "radio":
			w.setWebFocused(inp)
			w.selectRadio(inp)
			w.syncJSChecked(inp)
			w.dispatchJSClick(inp)
			w.dispatchJSEvent(inp, "input")
			w.dispatchJSEvent(inp, "change")
			ws.dirtyLayout, ws.dirtyPaint = true, true
			return w.consumePendingNav()
		case "submit", "button", "reset":
			w.setWebFocused(inp)
			allow := w.dispatchJSClick(inp)
			if nav := w.consumePendingNav(); nav != "" {
				return nav
			}
			if allow {
				if form := ancestorTag(inp, "form"); form != nil {
					if inType == "reset" {
						w.resetWebForm(form)
					} else if inType == "submit" {
						return w.SubmitWebForm(form, inp)
					}
				}
			}
			return ""
		default:
			w.setWebFocused(inp)
			w.dispatchJSClick(inp)
			return w.consumePendingNav()
		}
	}

	if ta := ancestorTag(hit, "textarea"); ta != nil {
		if !ta.HasAttr("disabled") {
			w.setWebFocused(ta)
			w.dispatchJSClick(ta)
		}
		return w.consumePendingNav()
	}

	// 2. Check <button>.
	if btn := ancestorTag(hit, "button"); btn != nil {
		if btn.HasAttr("disabled") {
			return ""
		}
		w.setWebFocused(btn)
		allow := w.dispatchJSClick(btn)
		if nav := w.consumePendingNav(); nav != "" {
			return nav
		}
		if allow {
			bType := strings.ToLower(strings.TrimSpace(btn.Get("type")))
			if form := ancestorTag(btn, "form"); form != nil {
				switch bType {
				case "reset":
					w.resetWebForm(form)
				case "", "submit":
					return w.SubmitWebForm(form, btn)
				}
			}
		}
		return ""
	}

	// 3. Check <a href="...">.
	if a := ancestorTag(hit, "a"); a != nil {
		href := strings.TrimSpace(a.Get("href"))
		w.blurWebFocused()
		allow := w.dispatchJSClick(hit)
		if nav := w.consumePendingNav(); nav != "" {
			return nav
		}
		if allow && href != "" {
			return w.followHref(href, mods)
		}
		return ""
	}

	// 4. Generic element click (SPAs often listen on <div>/<span>/custom elements).
	w.blurWebFocused()
	w.dispatchJSClick(hit)
	if ws.page != nil && ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout, ws.dirtyPaint = true, true
	}
	return w.consumePendingNav()
}

func (w *Tab) followHref(href string, mods key.Modifiers) string {
	ws := &w.web
	if ws.page == nil {
		return ""
	}
	if strings.HasPrefix(href, "#") {
		w.scrollToFragment(strings.TrimPrefix(href, "#"))
		return href
	}
	if strings.HasPrefix(strings.ToLower(href), "javascript:") {
		code := strings.TrimSpace(href[len("javascript:"):])
		if code != "" {
			_ = ws.page.Eval(code, "javascript-href")
			if ws.page.ConsumeDOMChanged() {
				ws.dirtyLayout, ws.dirtyPaint = true, true
			}
		}
		return w.consumePendingNav()
	}
	resolved := resolveWebHref(ws.page, href)
	if resolved == "" {
		return ""
	}
	switch {
	case mods.Contain(key.ModShortcut | key.ModShift):
		w.win.openTab(resolved, true)
	case mods.Contain(key.ModShortcut):
		w.win.openTab(resolved, false)
	default:
		w.navigate(resolved, true)
	}
	return resolved
}

func (w *Tab) scrollToFragment(frag string) {
	ws := &w.web
	if ws.page == nil || ws.box == nil {
		return
	}
	if frag == "" {
		w.scrollWebBy(-ws.scrollY)
		return
	}
	target := ws.page.Doc.ByID(frag)
	if target == nil {
		return
	}
	if b := findBoxForNode(ws.box, target); b != nil {
		w.scrollWebBy(b.Y - ws.scrollY)
	}
}

func findBoxForNode(root *weblayout.Box, target *dom.Node) *weblayout.Box {
	if root == nil || target == nil {
		return nil
	}
	if root.Node == target {
		return root
	}
	for _, c := range root.Children {
		if b := findBoxForNode(c, target); b != nil {
			return b
		}
	}
	return nil
}

// resolveWebHref resolves href against page, preserving Banquet SQLite links
// (e.g. "godeep.db" on godeep://home) and local paths.
func resolveWebHref(page *content.Page, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	if isBuiltInURL(href) || strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "file://") {
		return href
	}
	if page != nil && isBuiltInURL(page.URL) {
		if _, ok := gofar.ParseBanquet(href); ok {
			return href
		}
	}
	if page != nil {
		if resolved, err := page.Resolve(href); err == nil && resolved != "" {
			return resolved
		}
	}
	if page != nil {
		return gofar.ResolveHref(page.URL, href)
	}
	return href
}

func (w *Tab) setWebFocused(n *dom.Node) {
	ws := &w.web
	if ws.focused == n {
		return
	}
	ws.focused = n
	ws.dirtyLayout = true
	ws.dirtyPaint = true
	if ws.page != nil && ws.page.Runtime != nil && ws.page.JSDOM != nil && n != nil {
		id := ws.page.JSDOM.ID(n)
		_ = ws.page.Eval(fmt.Sprintf(`(function(){ var el = __wrap(%d); if (el && el.focus) el.focus(); })();`, id), "ui-focus")
	}
}

func (w *Tab) blurWebFocused() {
	ws := &w.web
	if ws.focused == nil {
		return
	}
	old := ws.focused
	ws.focused = nil
	ws.dirtyLayout = true
	ws.dirtyPaint = true
	if ws.page != nil && ws.page.Runtime != nil && ws.page.JSDOM != nil {
		id := ws.page.JSDOM.ID(old)
		_ = ws.page.Eval(fmt.Sprintf(`(function(){ var el = __wrap(%d); if (el && el.blur) el.blur(); })();`, id), "ui-blur")
	}
}

func (w *Tab) dispatchJSClick(n *dom.Node) bool {
	ws := &w.web
	if ws.page == nil || n == nil {
		return true
	}
	if ws.page.Runtime == nil || ws.page.JSDOM == nil {
		return true
	}
	id := ws.page.JSDOM.ID(n)
	src := fmt.Sprintf(`(function(){
		var el = __wrap(%d);
		if (!el) return "1";
		var ev = new MouseEvent("click", {bubbles: true, cancelable: true, composed: true, view: window, detail: 1});
		return el.dispatchEvent(ev) ? "1" : "0";
	})()`, id)
	val, err := ws.page.Runtime.EvalValue(src, "ui-click")
	if err != nil {
		ws.page.JSErrors = append(ws.page.JSErrors, err)
		ws.page.AddConsole("error", err.Error())
		return true
	}
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
	return val != "0"
}

func (w *Tab) dispatchJSEvent(n *dom.Node, evType string) {
	ws := &w.web
	if ws.page == nil || ws.page.Runtime == nil || ws.page.JSDOM == nil || n == nil {
		return
	}
	id := ws.page.JSDOM.ID(n)
	_ = ws.page.Eval(fmt.Sprintf(`(function(){ var el = __wrap(%d); if (el) el.dispatchEvent(new Event(%q, {bubbles: true, composed: true})); })();`, id, evType), "ui-event")
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
}

func (w *Tab) syncJSChecked(n *dom.Node) {
	ws := &w.web
	if ws.page == nil || ws.page.Runtime == nil || ws.page.JSDOM == nil || n == nil {
		return
	}
	id := ws.page.JSDOM.ID(n)
	checked := "false"
	if n.HasAttr("checked") {
		checked = "true"
	}
	_ = ws.page.Eval(fmt.Sprintf(`(function(){ var el = __wrap(%d); if (el) el.checked = %s; })();`, id, checked), "ui-checked")
}

func (w *Tab) selectRadio(inp *dom.Node) {
	name := inp.Get("name")
	root := ancestorTag(inp, "form")
	if root == nil && w.web.page != nil {
		root = w.web.page.Doc
	}
	if name != "" && root != nil {
		walkDOM(root, func(n *dom.Node) {
			if n.Tag == "input" && strings.EqualFold(n.Get("type"), "radio") && n.Get("name") == name {
				n.RemoveAttr("checked")
			}
		})
	}
	inp.SetAttr("checked", "")
}

// TypeWebText appends text to the currently focused text input or textarea and
// notifies QuickJS via an `input` event.
func (w *Tab) TypeWebText(text string) {
	ws := &w.web
	el := ws.focused
	if el == nil || !isTextInput(el) || el.HasAttr("readonly") || el.HasAttr("disabled") {
		return
	}
	cur := controlValue(el)
	next := cur + text
	setControlValue(el, next)
	w.syncJSInputValue(el, next)
	ws.dirtyLayout = true
	ws.dirtyPaint = true
}

// BackspaceWebText deletes the last rune from the currently focused text input.
func (w *Tab) BackspaceWebText() {
	ws := &w.web
	el := ws.focused
	if el == nil || !isTextInput(el) || el.HasAttr("readonly") || el.HasAttr("disabled") {
		return
	}
	cur := controlValue(el)
	if cur == "" {
		return
	}
	_, size := utf8.DecodeLastRuneInString(cur)
	next := cur[:len(cur)-size]
	setControlValue(el, next)
	w.syncJSInputValue(el, next)
	ws.dirtyLayout = true
	ws.dirtyPaint = true
}

func (w *Tab) syncJSInputValue(el *dom.Node, val string) {
	ws := &w.web
	if ws.page == nil || ws.page.Runtime == nil || ws.page.JSDOM == nil || el == nil {
		return
	}
	id := ws.page.JSDOM.ID(el)
	enc, _ := json.Marshal(val)
	_ = ws.page.Eval(fmt.Sprintf(`(function(){
		var el = __wrap(%d);
		if (!el) return;
		el.value = %s;
		el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
	})();`, id, string(enc)), "ui-input")
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
}

func (w *Tab) pressEnterInFocused() {
	ws := &w.web
	el := ws.focused
	if el == nil || ws.page == nil {
		return
	}
	allow := true
	if ws.page.Runtime != nil && ws.page.JSDOM != nil {
		id := ws.page.JSDOM.ID(el)
		val, err := ws.page.Runtime.EvalValue(fmt.Sprintf(`(function(){
			var el = __wrap(%d);
			if (!el) return "1";
			var ev = new KeyboardEvent("keydown", {key: "Enter", code: "Enter", keyCode: 13, bubbles: true, cancelable: true});
			return el.dispatchEvent(ev) ? "1" : "0";
		})()`, id), "ui-keydown")
		if err == nil && val == "0" {
			allow = false
		}
		if ws.page.ConsumeDOMChanged() {
			ws.dirtyLayout = true
			ws.dirtyPaint = true
		}
	}
	if nav := w.consumePendingNav(); nav != "" {
		return
	}
	if allow {
		if form := ancestorTag(el, "form"); form != nil {
			w.SubmitWebForm(form, nil)
		}
	}
}

func (w *Tab) activateFocusedElement() {
	ws := &w.web
	el := ws.focused
	if el == nil {
		return
	}
	switch el.Tag {
	case "button":
		allow := w.dispatchJSClick(el)
		if w.consumePendingNav() != "" {
			return
		}
		if allow {
			if form := ancestorTag(el, "form"); form != nil {
				w.SubmitWebForm(form, el)
			}
		}
	case "a":
		if href := strings.TrimSpace(el.Get("href")); href != "" {
			w.followHref(href, 0)
		}
	}
}

// SubmitWebForm dispatches a cancelable JS submit event and, if not prevented,
// serializes the form's inputs and navigates (GET) or submits (POST).
func (w *Tab) SubmitWebForm(form, submitter *dom.Node) string {
	ws := &w.web
	if form == nil || ws.page == nil {
		return ""
	}
	if ws.page.Runtime != nil && ws.page.JSDOM != nil {
		id := ws.page.JSDOM.ID(form)
		val, err := ws.page.Runtime.EvalValue(fmt.Sprintf(`(function(){
			var f = __wrap(%d);
			if (!f) return "1";
			var ev = new Event("submit", {bubbles: true, cancelable: true});
			return f.dispatchEvent(ev) ? "1" : "0";
		})()`, id), "ui-submit")
		if err == nil && val == "0" {
			if ws.page.ConsumeDOMChanged() {
				ws.dirtyLayout, ws.dirtyPaint = true, true
			}
			return w.consumePendingNav()
		}
		if nav := w.consumePendingNav(); nav != "" {
			return nav
		}
	}

	action := strings.TrimSpace(form.Get("action"))
	if action == "" {
		action = ws.page.URL
	}
	targetURL := resolveWebHref(ws.page, action)
	method := strings.ToUpper(strings.TrimSpace(form.Get("method")))
	if method == "" {
		method = http.MethodGet
	}

	vals := url.Values{}
	walkDOM(form, func(n *dom.Node) {
		if n.HasAttr("disabled") {
			return
		}
		name := n.Get("name")
		if name == "" {
			return
		}
		switch n.Tag {
		case "input":
			t := strings.ToLower(strings.TrimSpace(n.Get("type")))
			switch t {
			case "checkbox", "radio":
				if n.HasAttr("checked") {
					v := n.Get("value")
					if v == "" {
						v = "on"
					}
					vals.Add(name, v)
				}
			case "submit", "button", "reset", "image", "file":
				if n == submitter {
					vals.Add(name, n.Get("value"))
				}
			default:
				vals.Add(name, controlValue(n))
			}
		case "textarea":
			vals.Add(name, controlValue(n))
		case "button":
			if n == submitter {
				vals.Add(name, n.Get("value"))
			}
		case "select":
			var firstOpt string
			var selected bool
			walkDOM(n, func(opt *dom.Node) {
				if opt.Tag == "option" {
					v := opt.Get("value")
					if v == "" {
						v = strings.TrimSpace(opt.TextContent())
					}
					if firstOpt == "" {
						firstOpt = v
					}
					if opt.HasAttr("selected") {
						vals.Add(name, v)
						selected = true
					}
				}
			})
			if !selected && firstOpt != "" {
				vals.Add(name, firstOpt)
			}
		}
	})

	if method == http.MethodPost {
		w.navigatePost(targetURL, vals.Encode())
		return targetURL
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		return ""
	}
	u.RawQuery = vals.Encode()
	dest := u.String()
	w.navigate(dest, true)
	return dest
}

func (w *Tab) navigatePost(targetURL, formBody string) {
	if w.cancel != nil {
		w.cancel()
	}
	w.history = append(w.history[:min(w.at+1, len(w.history))], targetURL)
	w.at = len(w.history) - 1
	ctx, cancel := context.WithCancel(w.ctx)
	w.cancel = cancel
	w.seq++
	seq := w.seq
	w.loading, w.started = true, time.Now()
	w.bar.SetText(targetURL)
	vw, vh := w.web.viewW, w.web.viewH
	if vw <= 0 {
		vw = content.DefaultViewport
	}
	if vh <= 0 {
		vh = 640
	}
	f := w.win.ensureFetcher()
	st := w.opt.Store
	w.opt.Go("gofar-post", func() {
		start := time.Now()
		res, err := f.Do(ctx, fetch.Request{
			Method: http.MethodPost,
			URL:    targetURL,
			Header: http.Header{"Content-Type": []string{"application/x-www-form-urlencoded"}},
			Body:   []byte(formBody),
		})
		dur := time.Since(start)
		var page *content.Page
		var doc *gofar.Document
		var rawSize int
		finalURL := targetURL
		var se *fetch.StatusError
		if err == nil || (errors.As(err, &se) && res != nil && len(res.Body) > 0) {
			if res.URL != "" {
				finalURL = res.URL
			}
			rawSize = len(res.Body)
			p, lerr := content.LoadHTMLWithOptions(ctx, finalURL, string(res.Body), content.Options{
				ViewportWidth:  vw,
				ViewportHeight: vh,
				Fetcher:        f,
				Store:          st,
				WallClock:      true,
			})
			if p != nil {
				status := res.StatusCode
				if status == 0 {
					status = http.StatusOK
				}
				p.PrependNetwork(content.NetworkEntry{
					Kind:       "document",
					Method:     http.MethodPost,
					URL:        finalURL,
					Status:     status,
					DurationMS: dur.Milliseconds(),
					Bytes:      len(res.Body),
				})
			}
			page, err = p, lerr
		}
		l := loaded{seq: seq, target: finalURL, doc: doc, webPage: page, rawSize: rawSize, err: err, took: time.Since(start)}
		select {
		case w.pages <- l:
		case <-ctx.Done():
			return
		}
		w.poke()
	})
}

func (w *Tab) resetWebForm(form *dom.Node) {
	walkDOM(form, func(n *dom.Node) {
		switch n.Tag {
		case "input":
			t := strings.ToLower(strings.TrimSpace(n.Get("type")))
			if t == "checkbox" || t == "radio" {
				n.RemoveAttr("checked")
			} else if t != "submit" && t != "button" && t != "reset" && t != "hidden" {
				n.SetAttr("value", "")
			}
		case "textarea":
			setControlValue(n, "")
		}
	})
	w.web.dirtyLayout = true
	w.web.dirtyPaint = true
}

func (w *Tab) focusNextInput(reverse bool) {
	ws := &w.web
	if ws.page == nil || ws.page.Doc == nil {
		return
	}
	var inputs []*dom.Node
	walkDOM(ws.page.Doc, func(n *dom.Node) {
		if n.HasAttr("disabled") || n.HasAttr("hidden") {
			return
		}
		if isTextInput(n) || n.Tag == "button" {
			inputs = append(inputs, n)
		}
	})
	if len(inputs) == 0 {
		return
	}
	idx := -1
	for i, n := range inputs {
		if n == ws.focused {
			idx = i
			break
		}
	}
	if reverse {
		if idx <= 0 {
			idx = len(inputs) - 1
		} else {
			idx--
		}
	} else {
		idx = (idx + 1) % len(inputs)
	}
	w.setWebFocused(inputs[idx])
}

func (w *Tab) consumePendingNav() string {
	ws := &w.web
	if ws.page == nil {
		return ""
	}
	next := strings.TrimSpace(ws.page.PendingNav)
	if next == "" {
		return ""
	}
	ws.page.PendingNav = ""
	w.navigate(next, true)
	return next
}

func ancestorTag(n *dom.Node, tag string) *dom.Node {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.Type == dom.TypeElement && cur.Tag == tag {
			return cur
		}
	}
	return nil
}

func isTextInput(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if n.Tag == "textarea" {
		return true
	}
	if n.Tag != "input" {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	switch t {
	case "", "text", "search", "url", "email", "password", "tel", "number":
		return true
	}
	return false
}

func controlValue(el *dom.Node) string {
	if el == nil {
		return ""
	}
	if el.HasAttr("value") {
		return el.Get("value")
	}
	if el.Tag == "textarea" {
		return el.TextContent()
	}
	return ""
}

func setControlValue(el *dom.Node, val string) {
	if el == nil {
		return
	}
	el.SetAttr("value", val)
	if el.Tag == "textarea" {
		for _, c := range append([]*dom.Node(nil), el.Children...) {
			c.Remove()
		}
		if val != "" {
			_ = el.InsertBefore(&dom.Node{Type: dom.TypeText, Text: val, Owner: el.Document()}, nil)
		}
	}
}

func resolveLabelControl(doc, lbl *dom.Node) *dom.Node {
	if forID := strings.TrimSpace(lbl.Get("for")); forID != "" && doc != nil {
		return doc.ByID(forID)
	}
	var found *dom.Node
	walkDOM(lbl, func(n *dom.Node) {
		if found == nil && (n.Tag == "input" || n.Tag == "textarea" || n.Tag == "button" || n.Tag == "select") {
			found = n
		}
	})
	return found
}

func walkDOM(n *dom.Node, fn func(*dom.Node)) {
	if n == nil {
		return
	}
	if n.Type == dom.TypeElement {
		fn(n)
	}
	for _, c := range n.Children {
		walkDOM(c, fn)
	}
}

// webSideItems extracts outline headings and links from a loaded content.Page
// for the left navigator panel.
func (w *Tab) webSideItems() (heads, links []sideItem) {
	ws := &w.web
	if ws.page == nil || ws.page.Doc == nil {
		return nil, nil
	}
	seenLinks := map[string]bool{}
	walkDOM(ws.page.Doc, func(n *dom.Node) {
		switch n.Tag {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			if len(heads) >= 60 {
				return
			}
			txt := strings.Join(strings.Fields(n.TextContent()), " ")
			if txt == "" {
				return
			}
			lvl := int(n.Tag[1] - '0')
			node := n
			heads = append(heads, sideItem{
				label: strings.Repeat("  ", max(0, lvl-1)) + txt,
				key:   fmt.Sprintf("wh:%d", len(heads)),
				act: func() {
					if ws.box != nil {
						if b := findBoxForNode(ws.box, node); b != nil {
							w.scrollWebBy(b.Y - ws.scrollY)
						}
					}
				},
			})
		case "a":
			if len(links) >= 80 {
				return
			}
			href := strings.TrimSpace(n.Get("href"))
			if href == "" || strings.HasPrefix(href, "#") || seenLinks[href] {
				return
			}
			seenLinks[href] = true
			resolved := resolveWebHref(ws.page, href)
			label := strings.Join(strings.Fields(n.TextContent()), " ")
			if label == "" {
				label = href
			}
			links = append(links, sideItem{
				label: label,
				key:   "wl:" + href,
				act:   func() { w.navigate(resolved, true) },
			})
		}
	})
	return heads, links
}
