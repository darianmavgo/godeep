package gofargio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"godeep/apps/gofar"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	weblayout "godeep/pkg/web/layout"
	webpaint "godeep/pkg/web/paint"
	"godeep/pkg/youtube"
)

const (
	minZoom = 0.50
	maxZoom = 2.00
)

var zoomLevels = []float64{0.50, 0.67, 0.75, 0.80, 0.90, 1.00, 1.10, 1.25, 1.50, 1.75, 2.00}

// webState holds the live Blink DOM/CSS/layout/paint + QuickJS viewport state
// for an HTML/web tab.
type webState struct {
	page *content.Page
	away *awayPage // the page while its tasks run; page is nil then
	full bool      // the page has the whole window
	held []heldEvent
	// What the last run of the page's tasks came to, until a frame has used it.
	ticked bool
	tick   tickResult
	side   [2][]sideItem // the navigator's items, for while the page is away
	ring   fieldRing
	// Until when this frame waits for scripts that events start.
	waitUntil time.Time
	margin    margin
	paints    uint64            // how often the page has been painted anew
	moved     []image.Rectangle // what a motion of the page's changed, in CSS px of it

	rawBytes int

	box      *weblayout.Box
	docW     float64
	docH     float64
	layoutW  float64
	viewW    float64
	viewH    float64
	zoom     float64
	scrollY  float64
	scrollMx float64
	goal     scrollGoal
	focused  *dom.Node

	// Smooth scroll animation state.
	scrollTarget    float64
	scrollAnimating bool
	scrollLastFrame time.Time
	inner           innerScroll

	// Instant first-paint preview shown while JS is still executing.
	previewImg   *image.NRGBA
	previewOp    paint.ImageOp
	previewTitle string

	// Cached painted viewport slice (paint.ImageOp).
	cacheImg     *image.NRGBA
	cachePix     webpaint.Sliding // the pixels of cacheImg
	cacheOp      paint.ImageOp
	cacheValid   bool
	cacheScrollY int
	cacheSize    image.Point
	cacheScale   float64
	cacheFocused *dom.Node
	dirtyLayout  bool
	dirtyPaint   bool

	// Hover, click flash & action toast feedback.
	hoverPtr     bool
	hoverText    bool
	hasHoverRect bool
	hoverRect    [4]float64 // CSS doc coords: x, y, w, h
	moveAt       time.Time  // last native mousemove sent to the page (~60 Hz)
	mouse        mouseAt
	pressed      bool       // the page was told that the button is down
	clickAt      time.Time  // of the last click; once shown, of the first frame that did
	clickNew     bool       // no frame has shown it yet
	clickPos     [2]float64 // CSS doc coords: x, y
	hasClickRect bool
	clickRect    [4]float64
	actionToast  string
	actionUntil  time.Time
	viewTag      int

	// Interactive vertical scrollbar (a hit strip along the right edge).
	sbHover bool    // pointer over the strip: the thumb widens and brightens
	sbDrag  bool    // the thumb is being dragged
	sbGrab  float64 // pointer Y minus the thumb's top when the drag began, px

	// Text entry: the focus ring and caret overlay, and the key.Event
	// fallback for platforms that send no key.EditEvent.
	caretAt     time.Time // last keystroke or focus change: the caret shows solid
	scriptFocus *dom.Node // what syncWebFocus last saw focused by the page's scripts
	wantKeys    bool      // a script has focused something: the page takes the keyboard
	opened      bool      // the page has just come: it does so too
	used        bool      // the user has clicked or typed in this page
	editSeen    bool      // an EditEvent arrived: printable key.Events are not typed
	pendingKey  string    // a printable key.Event's text, waiting a frame for its EditEvent
	pendingFrm  uint64    // the frame pendingKey arrived in
	frameN      uint64    // webView frames

	// Fast resize: blit the cached slice while the size keeps changing.
	lastSize       image.Point
	lastResizeAt   time.Time // last frame the viewport size changed
	resizeLayoutAt time.Time // last full layout+raster done during a resize
}

func (ws *webState) reset() {
	if ws.page != nil {
		_ = ws.page.Close()
		ws.page = nil
	}
	if ws.away != nil {
		ws.away.leave()
		ws.away = nil
	}
	ws.held, ws.ticked, ws.side, ws.ring = nil, false, [2][]sideItem{}, fieldRing{}
	ws.margin = margin{}
	ws.rawBytes = 0
	ws.box = nil
	ws.docW, ws.docH = 0, 0
	ws.layoutW = 0
	ws.scrollY, ws.scrollMx = 0, 0
	ws.goal = scrollGoal{}
	ws.scrollTarget = 0
	ws.scrollAnimating = false
	ws.scrollLastFrame = time.Time{}
	ws.inner = innerScroll{}
	ws.scriptFocus, ws.used = nil, false
	ws.focused = nil
	ws.previewImg = nil
	ws.previewOp = paint.ImageOp{}
	ws.previewTitle = ""
	ws.cacheValid = false
	ws.cacheFocused = nil
	ws.dirtyLayout = false
	ws.dirtyPaint = false
	ws.hoverPtr = false
	ws.hoverText = false
	ws.hasHoverRect = false
	ws.clickAt = time.Time{}
	ws.hasClickRect = false
	ws.actionToast = ""
	ws.actionUntil = time.Time{}
	ws.sbHover, ws.sbDrag, ws.sbGrab = false, false, 0
	ws.caretAt = time.Time{}
	ws.pendingKey = ""
}

// pageOptions are those of a page in this tab.
func (w *Tab) pageOptions(ctx context.Context, view viewSize, f *fetch.Fetcher, onPreview func(*image.NRGBA, string)) content.Options {
	return content.Options{
		ViewportWidth:  view.w,
		ViewportHeight: view.h,
		Fetcher:        f,
		Store:          w.opt.Store,
		Window:         w.seat,
		Hidden:         w.behind.Load(),
		BindWebRTC:     w.opt.BindWebRTC,
		Sound:          w.opt.Sound,
		SoundDelay:     w.opt.SoundDelay,
		VideoDecoder:   w.opt.VideoDecoder,
		Fullscreen:     true,
		WallClock:      true,
		DarkMode:       true,
		AsyncImages:    true,
		OnUpdate:       w.poke,
		OnPreview:      onPreview,
		PreviewScale:   view.scale,
		PixelRatio:     view.scale,
		Spawn:          w.spawnFor(ctx, "gofar-subresource"),
	}
}

// loadTarget resolves and loads target for a tab.
// HTML/web targets (`http://`, `https://`, `godeep://`, `.html`/`.htm`, or HTML responses)
// load through pkg/web/content (Blink DOM/CSS + QuickJS).
// Banquet/SQLite targets and non-HTML files fall back to opt.Open / gofar.DetectAndParse.
func (w *Tab) loadTarget(ctx context.Context, target string, view viewSize, fallbackBM []settings.WebBookmark, fallbackHist []settings.WebHistoryEntry, onPreview func(*image.NRGBA, string)) (doc *gofar.Document, page *content.Page, dl *downloadResult, rawSize int, finalTarget string, err error) {
	vw, vh := view.w, view.h
	f := w.webFetcher(ctx)
	st := w.opt.Store

	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		trimmed = HomeURL
	}

	if trimmed == "about:blank" {
		p, lerr := content.LoadHTMLWithOptions(ctx, trimmed, "<!doctype html>"+w.seat.Written(), w.pageOptions(ctx, view, f, onPreview))
		return nil, p, nil, 0, trimmed, lerr
	}

	// 1. Built-in godeep:// pages.
	if isBuiltInURL(trimmed) {
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "godeep://banquet/") {
			trimmed = strings.TrimPrefix(trimmed, trimmed[:len("godeep://banquet/")])
		} else {
			p, n, lerr := loadBuiltInPage(ctx, trimmed, vw, vh, f, st, fallbackBM, fallbackHist, w.pal.light, w.poke, w.spawnFor(ctx, "gofar-subresource"), w.seat)
			return nil, p, nil, n, trimmed, lerr
		}
	}

	// 2. Banquet / SQLite database targets always use the Banquet grid path.
	if _, isBanquet := gofar.ParseBanquet(trimmed); isBanquet && !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		if w.opt.Open != nil {
			d, oerr := w.opt.Open(ctx, trimmed)
			return d, nil, nil, 0, trimmed, oerr
		}
		d, oerr := gofar.OpenPage(ctx, trimmed, os.ReadFile, nil)
		return d, nil, nil, 0, trimmed, oerr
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

	norm := normalizeAddressBarTarget(trimmed, existsLocal)
	opt := w.pageOptions(ctx, view, f, onPreview)

	// 3. HTTP / HTTPS web pages.
	if strings.HasPrefix(norm, "http://") || strings.HasPrefix(norm, "https://") {
		start := time.Now()
		res, ferr := f.Get(ctx, norm)
		dur := time.Since(start)
		var se *fetch.StatusError
		if ferr != nil && !(errors.As(ferr, &se) && res != nil && len(res.Body) > 0) {
			return nil, nil, nil, 0, norm, ferr
		}
		finalURL := norm
		if res.URL != "" {
			finalURL = withFragment(res.URL, norm)
		}
		ct := ""
		cd := ""
		if res.Header != nil {
			ct = res.Header.Get("Content-Type")
			cd = res.Header.Get("Content-Disposition")
		}
		opt.Header = res.Header
		loadRenderedHTML := func(markup string) (*content.Page, error) {
			p, lerr := content.LoadHTMLWithOptions(ctx, finalURL, markup, opt)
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
			return p, lerr
		}
		if isDownloadResponse(ct, cd, finalURL) && w.opt.SaveDownload != nil {
			fname := downloadFilename(cd, finalURL, ct)
			savedPath, serr := w.opt.SaveDownload(ctx, fname, res.Body)
			return nil, nil, &downloadResult{
				filename: fname,
				size:     len(res.Body),
				path:     savedPath,
				err:      serr,
			}, len(res.Body), finalURL, nil
		}
		if isHTMLContent(ct, finalURL, res.Body) {
			p, lerr := loadRenderedHTML(string(res.Body))
			return nil, p, nil, len(res.Body), finalURL, lerr
		}
		if isJSONContent(ct, finalURL) {
			p, lerr := loadRenderedHTML(renderJSONViewerHTML(finalURL, ct, res.Body))
			return nil, p, nil, len(res.Body), finalURL, lerr
		}
		if isCodeOrTextContent(ct, finalURL) {
			p, lerr := loadRenderedHTML(renderCodeViewerHTML(finalURL, ct, res.Body))
			return nil, p, nil, len(res.Body), finalURL, lerr
		}
		// Non-HTML HTTP response (image, PDF when SaveDownload is nil, SQLite).
		d, perr := gofar.DetectAndParse(finalURL, res.Body)
		return d, nil, nil, len(res.Body), finalURL, perr
	}

	// 4. Local file or file:// URL.
	localPath := strings.TrimPrefix(norm, "file://")
	if u, uerr := url.Parse(norm); uerr == nil && u.Scheme == "file" {
		localPath = u.Path
		if len(localPath) >= 3 && localPath[0] == '/' && localPath[2] == ':' {
			localPath = localPath[1:]
		}
		localPath = filepath.FromSlash(localPath)
	}
	ext := strings.ToLower(filepath.Ext(localPath))
	raw, rerr := readLocal(localPath)
	if rerr == nil && (ext == ".html" || ext == ".htm" || looksLikeHTMLBytes(raw)) {
		pageURL := localFileURL(localPath)
		if strings.HasPrefix(norm, "file:") {
			pageURL = withFragment(pageURL, norm)
		}
		p, lerr := content.LoadHTMLWithOptions(ctx, pageURL, string(raw), w.pageOptions(ctx, view, f, nil))
		if p != nil {
			p.PrependNetwork(content.NetworkEntry{
				Kind:   "document",
				Method: http.MethodGet,
				URL:    pageURL,
				Status: http.StatusOK,
				Bytes:  len(raw),
			})
		}
		return nil, p, nil, len(raw), norm, lerr
	}

	// 5. Fallback to opt.Open (handles Banquet paths, images, PDFs, Markdown, plain text, custom openers).
	if w.opt.Open != nil {
		d, oerr := w.opt.Open(ctx, norm)
		return d, nil, nil, 0, norm, oerr
	}
	if rerr != nil {
		return nil, nil, nil, 0, norm, rerr
	}
	d, perr := gofar.DetectAndParse(norm, raw)
	return d, nil, nil, len(raw), norm, perr
}

// previewCallback returns a content.Options.OnPreview handler that sends the
// styled HTML+CSS first-paint frame back to the UI goroutine and wakes it.
func (w *Tab) previewCallback(ctx context.Context, seq int) func(*image.NRGBA, string) {
	return func(img *image.NRGBA, title string) {
		if img == nil {
			return
		}
		select {
		case w.previews <- loadedPreview{seq: seq, img: img, title: title}:
			w.poke()
		case <-ctx.Done():
		}
	}
}

// previewView paints the instant HTML+CSS preview image while JS finishes.
func (w *Tab) previewView(gtx layout.Context) {
	ws := &w.web
	if ws.previewImg == nil {
		return
	}
	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	drawAt(gtx, ws.previewOp, ws.previewImg.Rect.Size(), 0)

	// The page can't answer yet. It gets the clicks and keys when it comes.
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			return
		}
		w.holdEvent(gtx, ev, 0)
	}
}

// viewSize is the room the window has for a page, in CSS px, and how many
// pixels of the screen make one.
type viewSize struct{ w, h, scale float64 }

// measured notes the room there is for a page.
func (w *Tab) measured(gtx layout.Context) {
	scale := float64(gtx.Metric.PxPerDp)
	if scale <= 0 {
		scale = 1
	}
	scale *= w.Zoom()
	size := gtx.Constraints.Max
	if size.X > 0 && size.Y > 0 {
		w.win.view.Store(&viewSize{float64(size.X) / scale, float64(size.Y) / scale, scale})
	}
}

// awaitView is the room for a page. The first page of a window begins to load
// before the window has a size, so it waits a moment for that.
func (w *Tab) awaitView(ctx context.Context) viewSize {
	for wait := time.Millisecond; wait < 100*time.Millisecond; wait *= 2 {
		if v := w.win.view.Load(); v != nil {
			return *v
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return viewSize{content.DefaultViewport, 640, 1}
}

// spawnFor adapts the window's supervised Options.Go to content.Options.Spawn:
// subresource workers (parallel fetches, streaming images) run as accounted
// goroutines of GoFar's process and see ctx, the load, which ends on the next
// navigation or when the tab closes.
func (w *Tab) spawnFor(ctx context.Context, name string) func(func(context.Context)) {
	return func(fn func(context.Context)) {
		w.opt.Go(name, func() { fn(ctx) })
	}
}

func localFileURL(p string) string {
	if strings.HasPrefix(p, "file://") {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		slashed := filepath.ToSlash(abs)
		if !strings.HasPrefix(slashed, "/") {
			slashed = "/" + slashed
		}
		u := url.URL{Scheme: "file", Path: slashed}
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
	if strings.HasPrefix(ct, "image/") || isJSONContent(ct, "") || isCodeOrTextContent(ct, "") || isDownloadResponse(ct, "", "") {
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

// Zoom returns the tab's current page zoom factor (between 0.50 and 2.00).
func (w *Tab) Zoom() float64 {
	z := w.web.zoom
	if z <= 0 {
		return 1.0
	}
	if z < minZoom {
		return minZoom
	}
	if z > maxZoom {
		return maxZoom
	}
	return z
}

// ZoomPercent returns the tab's current page zoom as a rounded percentage (e.g. 100, 125).
func (w *Tab) ZoomPercent() int {
	return int(math.Round(w.Zoom() * 100))
}

// SetZoom sets the tab's page zoom factor, clamped to [0.50, 2.00], and marks
// the web viewport dirty so the next frame re-layouts and re-rasterizes cleanly.
func (w *Tab) SetZoom(z float64) {
	if z < minZoom {
		z = minZoom
	}
	if z > maxZoom {
		z = maxZoom
	}
	if math.Abs(w.Zoom()-z) < 0.001 && w.web.zoom > 0 {
		return
	}
	w.web.zoom = z
	w.web.dirtyLayout = true
	w.web.dirtyPaint = true
	w.web.cacheValid = false
}

// ZoomIn steps the page zoom up to the next discrete zoom level (up to 200%).
func (w *Tab) ZoomIn() {
	cur := w.Zoom()
	for _, lvl := range zoomLevels {
		if lvl > cur+0.005 {
			w.SetZoom(lvl)
			return
		}
	}
	w.SetZoom(maxZoom)
}

// ZoomOut steps the page zoom down to the next discrete zoom level (down to 50%).
func (w *Tab) ZoomOut() {
	cur := w.Zoom()
	for i := len(zoomLevels) - 1; i >= 0; i-- {
		if zoomLevels[i] < cur-0.005 {
			w.SetZoom(zoomLevels[i])
			return
		}
	}
	w.SetZoom(minZoom)
}

// ResetZoom resets the page zoom to 100%.
func (w *Tab) ResetZoom() {
	w.SetZoom(1.0)
}

// normalizeAddressBarTarget resolves user input from the address bar into a
// built-in URL, Banquet query, local path, HTTP(S) URL, or search URL.
func normalizeAddressBarTarget(raw string, exists func(string) bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return HomeURL
	}
	if isBuiltInURL(s) {
		return s
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "file://") {
		return s
	}
	if _, isBanquet := gofar.ParseBanquet(s); isBanquet {
		return s
	}
	if isLocalPathInput(s) {
		return s
	}
	if exists != nil && exists(s) {
		return s
	}
	if !strings.ContainsAny(s, " \t\r\n") {
		if isLocalhostTarget(s) {
			return "http://" + s
		}
		if looksLikeDomainTarget(s) {
			return "https://" + s
		}
	}
	return searchURL(s)
}

func isLocalPathInput(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/") {
		return true
	}
	// Windows drive path (e.g. C:\... or C:/...).
	if len(s) >= 3 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	// GoDeep VFS volume prefix (e.g. ram:notes.md, host:index.html, GODEEPDATA:log.txt)
	// without spaces and not a host:port address.
	if !strings.ContainsAny(s, " \t\r\n") {
		if colon := strings.IndexByte(s, ':'); colon > 0 && !strings.Contains(s[:colon], ".") {
			host := strings.ToLower(s[:colon])
			rest := s[colon+1:]
			if host != "localhost" && !strings.HasPrefix(rest, "//") && !startsWithPort(rest) {
				return true
			}
		}
	}
	return false
}

func startsWithPort(rest string) bool {
	if rest == "" {
		return false
	}
	end := strings.IndexAny(rest, "/?#")
	port := rest
	if end >= 0 {
		port = rest[:end]
	}
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	return true
}

func isLocalhostTarget(s string) bool {
	hostPort := s
	if i := strings.IndexAny(hostPort, "/?#"); i >= 0 {
		hostPort = hostPort[:i]
	}
	lower := strings.ToLower(hostPort)
	if lower == "localhost" || strings.HasPrefix(lower, "localhost:") {
		return true
	}
	if strings.HasPrefix(lower, "127.") || strings.HasPrefix(lower, "[::1]") {
		return true
	}
	return false
}

func looksLikeDomainTarget(s string) bool {
	hostPort := s
	if i := strings.IndexAny(hostPort, "/?#"); i >= 0 {
		hostPort = hostPort[:i]
	}
	host := hostPort
	if colon := strings.LastIndexByte(hostPort, ':'); colon >= 0 {
		if !startsWithPort(hostPort[colon+1:]) {
			return false
		}
		host = hostPort[:colon]
	}
	if !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	parts := strings.Split(host, ".")
	// IPv4 literal check (4 numeric octets).
	if len(parts) == 4 {
		allNum := true
		for _, p := range parts {
			if len(p) == 0 || len(p) > 3 {
				allNum = false
				break
			}
			for i := 0; i < len(p); i++ {
				if p[i] < '0' || p[i] > '9' {
					allNum = false
					break
				}
			}
		}
		if allNum {
			return true
		}
	}
	tld := parts[len(parts)-1]
	if len(tld) < 2 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		c := tld[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// ---- Web viewport layout, caching, painting, and events

// scrollExtent is the document's full scrollable size in CSS px: every
// box, line and run (overflowing descendants included, Box.Extent) and the
// root's bottom margin, which Extent leaves out.
func scrollExtent(root *weblayout.Box) (w, h float64) {
	if root == nil {
		return 0, 0
	}
	w, h = root.Extent()
	if b := root.Y + root.H + root.Margin[2]; b > h {
		h = b
	}
	if r := root.X + root.W + root.Margin[1]; r > w {
		w = r
	}
	return w, h
}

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
	ws.page.SetViewport(viewCSSW, viewCSSH)
	if ws.box == nil || ws.dirtyLayout || math.Abs(ws.layoutW-viewCSSW) > 0.5 || ws.cacheFocused != ws.focused {
		ws.page.ScrollTo(0, ws.scrollY)
		at := ws.box.Anchor(weblayout.View{Top: ws.scrollY, H: viewCSSH})
		ws.box = ws.page.LayoutBox(viewCSSW, ws.focused)
		if ws.box != nil {
			ws.docW, ws.docH = scrollExtent(ws.box)
		}
		if by := at.Moved(ws.box); by != 0 { // what is in the window stays there
			ws.scrollY = max(0, min(ws.scrollY+by, ws.docH-viewCSSH))
			ws.scrollTarget += by
			ws.page.ScrollTo(0, ws.scrollY)
		}
		ws.layoutW = viewCSSW
		ws.dirtyLayout = false
		ws.dirtyPaint = true
	}
	ws.scrollMx = math.Max(0, ws.docH-viewCSSH)
	if y, ok := ws.page.ScrollAsked(); ok {
		ws.goal = scrollGoal{}
		ws.scrollY, ws.scrollAnimating = min(y, ws.scrollMx), false
		ws.page.ScrollTo(0, ws.scrollY)
	}
	ws.followGoal()
	if ws.scrollY < 0 {
		ws.scrollY = 0
	}
	if ws.scrollY > ws.scrollMx {
		ws.scrollY = ws.scrollMx
	}
	return ws.box
}

// PaintWebViewport rasterizes (or reuses the cached NRGBA slice of) the visible
// web viewport at device size viewPx and DPI scale via content.Page.RenderViewport.
func (w *Tab) PaintWebViewport(viewPx image.Point, scale float64) *image.NRGBA {
	ws := &w.web
	if ws.page == nil || viewPx.X <= 0 || viewPx.Y <= 0 {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	viewCSSW := float64(viewPx.X) / scale
	viewCSSH := float64(viewPx.Y) / scale
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
	if ws.box == nil || ws.dirtyLayout || math.Abs(ws.layoutW-viewCSSW) > 0.5 || ws.cacheFocused != ws.focused {
		w.EnsureWebLayout(viewCSSW, viewCSSH)
	}
	scrollPx := int(math.Round(ws.scrollY * scale))
	if ws.cacheValid && ws.inner.part.Empty() && len(ws.moved) == 0 && !ws.dirtyPaint &&
		ws.cacheSize == viewPx &&
		ws.cacheScrollY == scrollPx &&
		math.Abs(ws.cacheScale-scale) < 0.001 &&
		ws.cacheFocused == ws.focused {
		return ws.cacheImg
	}
	if ws.cacheImg == nil || ws.cacheImg.Bounds().Size() != viewPx {
		ws.cacheImg = ws.cachePix.New(viewPx)
	}
	ws.cacheImg.Rect = image.Rect(0, scrollPx, viewPx.X, scrollPx+viewPx.Y)
	var parts []image.Rectangle // of cacheImg, if no more than those are painted
	whole := false
	if ws.cacheValid && !ws.dirtyPaint && ws.cacheSize == viewPx && math.Abs(ws.cacheScale-scale) < 0.001 && ws.cacheFocused == ws.focused {
		ws.docW, ws.docH = ws.page.ScrollViewport(ws.cacheImg, &ws.cachePix, scale, ws.focused, ws.cacheScrollY)
		if !ws.inner.part.Empty() {
			parts = append(parts, ws.page.PaintPart(ws.cacheImg, scale, ws.inner.part))
			ws.paints++
		}
		if len(ws.moved) > 0 { // the margin can wait for the end of it
			begun := time.Now()
			for _, r := range ws.moved {
				parts = append(parts, ws.page.PaintPart(ws.cacheImg, scale, r))
			}
			ws.page.MovedIn(time.Since(begun))
		}
		whole = ws.cacheScrollY != scrollPx || ws.box != ws.page.LayoutBox(viewCSSW, ws.focused)
	} else {
		ws.docW, ws.docH = ws.page.RenderViewport(ws.cacheImg, scale, ws.focused)
		ws.paints++
		whole = true
	}
	for i := range parts {
		parts[i] = parts[i].Sub(ws.cacheImg.Rect.Min)
	}
	ws.cacheImg.Rect = image.Rect(0, 0, viewPx.X, viewPx.Y)

	ws.box = ws.page.LayoutBox(viewCSSW, ws.focused)
	if ws.box != nil {
		ws.docW, ws.docH = scrollExtent(ws.box)
	}
	ws.viewW, ws.viewH = viewCSSW, viewCSSH
	ws.layoutW = viewCSSW
	ws.scrollMx = math.Max(0, ws.docH-viewCSSH)
	if ws.scrollY > ws.scrollMx {
		ws.scrollY = ws.scrollMx
	}

	// A page is opaque, so its pixels are the same in both formats, and Gio
	// makes no copy of an RGBA. It has drawn it before the next frame.
	if whole {
		ws.cacheOp = paint.NewImageOp(&image.RGBA{Pix: ws.cacheImg.Pix, Stride: ws.cacheImg.Stride, Rect: ws.cacheImg.Rect})
	} else {
		ws.cacheOp = ws.cacheOp.Changed(parts...)
	}
	ws.cacheValid = true
	ws.dirtyLayout = false
	ws.inner.part = image.Rectangle{}
	ws.moved = nil
	ws.dirtyPaint = false
	ws.cacheSize = viewPx
	ws.cacheScrollY = scrollPx
	ws.cacheScale = scale
	ws.cacheFocused = ws.focused
	return ws.cacheImg
}

// webView renders the active content.Page inside gtx via Page.RenderViewport ->
// Gio widget.Image, advancing JS timers/rAF with Page.Tick and routing pointer
// hover/click/scroll and keyboard input through Page.HoverInfo, Page.Click, and
// Page.KeyInput.
func (w *Tab) webView(gtx layout.Context) {
	ws := &w.web
	if !ws.has() {
		return
	}
	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	baseScale := float64(gtx.Metric.PxPerDp)
	if baseScale <= 0 {
		baseScale = 1
	}
	scale := baseScale * w.Zoom()
	viewCSSW := float64(size.X) / scale
	viewCSSH := float64(size.Y) / scale

	if w.advanceSmoothScroll(gtx.Now) {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
	}
	w.stepInner(gtx)

	// Run the page's timers, tasks and animation frames. Before its first
	// picture there is nothing to show meanwhile, so that comes first.
	w.takeBack(0)
	var early []event.Event
	switch {
	case ws.away != nil || ws.ticked:
	case !ws.cacheValid:
		w.poke()
	default:
		// Keys and clicks come first: what is typed shows in this frame, and
		// the page's own tasks run in the next.
		var typed bool
		if early, typed = w.earlyEvents(gtx); typed {
			gtx.Execute(op.InvalidateCmd{})
			break
		}
		w.sendAway(viewCSSW)
		w.takeBack(tickWait)
	}
	if ws.away != nil {
		for _, ev := range early {
			w.awayEvent(gtx, ev, size, scale, viewCSSH)
		}
		w.awayView(gtx, size, scale, viewCSSH)
		return
	}
	if ws.ticked {
		ws.ticked = false
		if ws.tick.wantsFrame {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		} else if ws.tick.wait > 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(ws.tick.wait)})
		}
		idle := idleTick
		if ws.page.HasMedia() {
			idle = mediaTick
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(idle)})
	}
	for _, ev := range early {
		ws.held = append(ws.held, heldEvent{ev, ws.scrollY})
	}

	ws.frameN++
	// While the window is being resized, blit the cached slice scaled to the
	// new size instead of a full Blink layout + raster on every pixel.
	fast := w.resizeBlit(gtx.Now, size, scale)
	if !fast {
		w.EnsureWebLayout(viewCSSW, viewCSSH)
	}
	w.drainPageSignals()
	if ws.page == nil {
		return
	}

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	w.takeKeys(gtx)
	ws.waitUntil = time.Now().Add(tickWait)
	w.handleWebEvents(gtx, size, scale, viewCSSH)
	if ws.away == nil {
		w.flushPendingKey()
	}
	if ws.away != nil {
		w.awayPicture(gtx, size, scale, viewCSSH)
		return
	}

	// Re-check signals & DOM mutations triggered by click/key/input events.
	w.drainPageSignals()
	if ws.page == nil {
		return
	}
	if ws.page.ConsumeDOMChanged() {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}

	// Set appropriate pointer cursor (the scrollbar keeps the arrow).
	switch {
	case ws.sbHover || ws.sbDrag:
	case ws.hoverPtr:
		pointer.CursorPointer.Add(gtx.Ops)
	case ws.hoverText:
		pointer.CursorText.Add(gtx.Ops)
	}

	paints := ws.paints
	igtx := gtx
	igtx.Constraints = layout.Exact(size)
	switch {
	case fast:
		widget.Image{Src: ws.cacheOp, Fit: widget.Fill}.Layout(igtx)
		next := ws.lastResizeAt.Add(resizeSettle)
		if t := ws.resizeLayoutAt.Add(resizeSettle); t.Before(next) {
			next = t
		}
		gtx.Execute(op.InvalidateCmd{At: next})
	case w.PaintWebViewport(size, scale) != nil:
		widget.Image{Src: ws.cacheOp, Fit: widget.Fill}.Layout(igtx)
		w.paintFindHighlights(gtx, size, scale)
		w.paintWebHoverHighlight(gtx, size, scale)
		w.paintWebClickFeedback(gtx, size, scale)
		w.paintFocusedInput(gtx, size, scale)
		w.keepMargin(gtx, ws.paints != paints)
	}

	w.paintInnerBar(gtx, size, scale)
	w.paintScrollbar(gtx, size, viewCSSH)
	// Floating bottom-left hover URL preview pill (Chrome/Safari style).
	w.paintHoverPill(gtx, size)
	// Top-center action toast (e.g. "Opening hardware video player…").
	w.paintActionToast(gtx, size)
}

// A page that has nothing to do is still looked at this often, for what comes
// without waking the window: fonts, and what decoders have ready.
const (
	idleTick  = 200 * time.Millisecond
	mediaTick = 30 * time.Millisecond
)

// earlyEvents takes the events that are waiting for the page, and reports
// whether a key or a click is among them.
func (w *Tab) earlyEvents(gtx layout.Context) (evs []event.Event, typed bool) {
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			return evs, typed
		}
		evs = append(evs, ev)
		switch e := ev.(type) {
		case key.EditEvent:
			typed = true
		case key.Event:
			typed = typed || e.State == key.Press
		case pointer.Event:
			typed = typed || e.Kind == pointer.Press
		}
	}
}

// resizeSettle is how long the fast resize path blits the cached slice:
// a full re-layout at most this often while the size keeps changing, and
// a crisp one this long after it stops.
const resizeSettle = 90 * time.Millisecond

// resizeBlit reports whether this frame shows the cached slice scaled to
// size rather than laying out and rasterizing again. Only while a resize
// is going on: the first paint, a zoom and a resize after a quiet spell
// are done at once.
func (w *Tab) resizeBlit(now time.Time, size image.Point, scale float64) bool {
	ws := &w.web
	if size != ws.lastSize {
		if ws.lastSize != (image.Point{}) {
			ws.lastResizeAt = now
		}
		ws.lastSize = size
	}
	if !ws.cacheValid || ws.cacheSize == size || now.IsZero() || math.Abs(ws.cacheScale-scale) > 0.001 {
		return false
	}
	if now.Sub(ws.lastResizeAt) >= resizeSettle {
		return false // the resize stopped: the final crisp repaint
	}
	if ws.resizeLayoutAt.IsZero() || now.Sub(ws.resizeLayoutAt) >= resizeSettle {
		ws.resizeLayoutAt = now // the throttled re-layout during the drag
		return false
	}
	return true
}

// Scrollbar sizes, in dp.
const (
	sbHitDp      = 16 // the right-edge strip that takes pointer events
	sbBarDp      = 6
	sbBarHoverDp = 10
	sbMarginDp   = 3
	sbMinThumbDp = 24
)

// scrollThumb places the thumb in a track of trackH px from trackY for a
// viewport viewH tall over a document docH tall scrolled to scrollY of
// scrollMx.
func scrollThumb(trackY, trackH, minThumb int, viewH, docH, scrollY, scrollMx float64) (thumbY, thumbH int) {
	trackH = max(1, trackH)
	thumbH = trackH
	if docH > 0 {
		thumbH = int(float64(trackH) * (viewH / docH))
	}
	thumbH = min(trackH, max(minThumb, thumbH))
	frac := 0.0
	if scrollMx > 0 {
		frac = math.Min(1, math.Max(0, scrollY/scrollMx))
	}
	return trackY + int(math.Round(frac*float64(trackH-thumbH))), thumbH
}

// scrollForThumb is the scroll offset that puts the thumb's top at top.
func scrollForThumb(top float64, trackY, trackH, thumbH int, scrollMx float64) float64 {
	span := float64(trackH - thumbH)
	if span <= 0 || scrollMx <= 0 {
		return 0
	}
	frac := math.Min(1, math.Max(0, (top-float64(trackY))/span))
	return frac * scrollMx
}

type scrollbarGeom struct {
	hit            image.Rectangle // pointer strip
	trackY, trackH int
	thumbY, thumbH int
}

func (w *Tab) scrollbar(gtx layout.Context, size image.Point, viewCSSH float64) (scrollbarGeom, bool) {
	ws := &w.web
	if ws.scrollMx <= 0 || ws.docH <= 0 || size.X <= 0 || size.Y <= 0 {
		return scrollbarGeom{}, false
	}
	margin := max(2, gtx.Dp(sbMarginDp))
	g := scrollbarGeom{
		hit:    image.Rect(size.X-max(8, gtx.Dp(sbHitDp)), 0, size.X, size.Y),
		trackY: margin,
		trackH: max(1, size.Y-2*margin),
	}
	g.thumbY, g.thumbH = scrollThumb(g.trackY, g.trackH, gtx.Dp(sbMinThumbDp), viewCSSH, ws.docH, ws.scrollY, ws.scrollMx)
	return g, true
}

// scrollbarEvent handles e if it belongs to the scrollbar: press on the
// thumb starts a drag, press on the track glides there, drag follows the
// pointer 1:1, hover widens the thumb. It reports whether e was used up.
func (w *Tab) scrollbarEvent(gtx layout.Context, e pointer.Event, size image.Point, viewCSSH float64) bool {
	ws := &w.web
	g, ok := w.scrollbar(gtx, size, viewCSSH)
	pos := image.Pt(int(e.Position.X), int(e.Position.Y))
	in := ok && pos.In(g.hit)
	y := float64(e.Position.Y)
	switch e.Kind {
	case pointer.Press:
		if !in || (e.Buttons != 0 && !e.Buttons.Contain(pointer.ButtonPrimary)) {
			return false
		}
		if y >= float64(g.thumbY) && y < float64(g.thumbY+g.thumbH) {
			ws.sbGrab = y - float64(g.thumbY)
		} else {
			ws.sbGrab = float64(g.thumbH) / 2
			w.smoothScrollWebTo(scrollForThumb(y-ws.sbGrab, g.trackY, g.trackH, g.thumbH, ws.scrollMx))
		}
		ws.sbDrag, ws.sbHover = true, true
		w.clearWebHover()
	case pointer.Drag:
		if !ws.sbDrag {
			return false
		}
		if ok {
			w.scrollWebBy(scrollForThumb(y-ws.sbGrab, g.trackY, g.trackH, g.thumbH, ws.scrollMx) - ws.scrollY)
		}
	case pointer.Release, pointer.Cancel:
		if !ws.sbDrag {
			return false
		}
		ws.sbDrag, ws.sbHover = false, in
	case pointer.Move:
		if in != ws.sbHover {
			ws.sbHover = in
			gtx.Execute(op.InvalidateCmd{})
		}
		if !in {
			return false
		}
		w.clearWebHover()
		return true
	case pointer.Leave:
		if ws.sbHover && !ws.sbDrag {
			ws.sbHover = false
			gtx.Execute(op.InvalidateCmd{})
		}
		return false
	default:
		return false
	}
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// paintScrollbar draws the thumb (wider and brighter when hovered or
// dragged, over a faint track) when the page overflows.
func (w *Tab) paintScrollbar(gtx layout.Context, size image.Point, viewCSSH float64) {
	ws := &w.web
	g, ok := w.scrollbar(gtx, size, viewCSSH)
	if !ok {
		return
	}
	margin := g.trackY
	barW, alpha := max(4, gtx.Dp(sbBarDp)), uint8(0x80)
	if ws.sbHover || ws.sbDrag {
		barW, alpha = max(6, gtx.Dp(sbBarHoverDp)), 0xd0
		if ws.sbDrag {
			alpha = 0xff
		}
		track := op.Offset(image.Pt(size.X-barW-margin, g.trackY)).Push(gtx.Ops)
		rrect(gtx, image.Pt(barW, g.trackH), barW/2, withAlpha(w.pal.dim, 0x22))
		track.Pop()
	}
	st := op.Offset(image.Pt(size.X-barW-margin, g.thumbY)).Push(gtx.Ops)
	rrect(gtx, image.Pt(barW, g.thumbH), barW/2, withAlpha(w.pal.dim, alpha))
	st.Pop()
}

// caretBlink is half the caret's blink period.
const caretBlink = 530 * time.Millisecond

// paintFocusedInput rings the focused text field and draws a blinking caret
// in it, solid for a moment after every keystroke, so typing shows at once.
func (w *Tab) paintFocusedInput(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	ws.ring.shown = false
	n := ws.focused
	if c, ok := ws.page.CaretIn(n); ok {
		ws.ring = fieldRing{shown: true, ink: c.Ink, field: c.Room, caret: [4]float64{c.X, c.Y, 1 / scale, c.H}}
		w.paintRing(gtx, size, scale)
		return
	}
	if n == nil || !isTextInput(n) || ws.box == nil {
		return
	}
	b := findBoxForNode(ws.box, n)
	if b == nil || b.W <= 0 || b.H <= 0 {
		return
	}
	_, y, _, _, _ := ws.page.Rect(n)
	down := y + ws.scrollY - b.Y // a bar that stays in place moves with the window
	cx, cy, ch := b.CaretX, b.CaretY+down, b.CaretH
	if ch < 0 { // it has a selection
		return
	}
	if ch <= 0 {
		cx = b.X + b.BorderW[3] + b.Pad[3]
		cy = b.Y + down + b.BorderW[0] + b.Pad[0]
		ch = b.H - b.BorderW[0] - b.BorderW[2] - b.Pad[0] - b.Pad[2]
	}
	ink := color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}
	if b.Style != nil && b.Style.Color.A > 0 {
		ink = b.Style.Color
	}
	ws.ring = fieldRing{shown: true, ink: ink, field: [4]float64{b.X, b.Y + down, b.W, b.H}, caret: [4]float64{cx, cy, 1 / scale, math.Max(ch, 10)}}
	w.paintRing(gtx, size, scale)
}

// fieldRing is where the focused text field and its caret are, in CSS px of
// the document. The page itself draws how a field with the focus looks.
type fieldRing struct {
	shown        bool
	field, caret [4]float64
	ink          color.NRGBA
}

func (w *Tab) paintRing(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	if !ws.ring.shown {
		return
	}
	r := docRectToViewport(ws.ring.field, ws.scrollY, scale, size)
	if r.Empty() {
		return
	}
	elapsed := gtx.Now.Sub(ws.caretAt)
	if elapsed < 0 {
		elapsed = 0
	}
	if (elapsed/caretBlink)%2 == 0 {
		caret := docRectToViewport(ws.ring.caret, ws.scrollY, scale, size)
		caret.Max.X = caret.Min.X + max(1, int(math.Round(scale)))
		if caret = caret.Intersect(r); !caret.Empty() {
			paint.FillShape(gtx.Ops, ws.ring.ink, clip.Rect(caret).Op())
		}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(caretBlink - elapsed%caretBlink)})
}

func (w *Tab) drainPageSignals() {
	ws := &w.web
	if ws.page == nil {
		return
	}
	w.byPage = true
	defer func() { w.byPage = false }()
	if ws.page.URLDirty {
		ws.page.URLDirty = false
		if ws.page.URL != "" {
			w.setAddress(addressText(ws.page.URL))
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
	if ws.page.PendingPost != nil {
		sub := *ws.page.PendingPost
		ws.page.PendingPost = nil
		w.navigateFormPost(sub)
		return
	}
	if next := strings.TrimSpace(ws.page.PendingNav); next != "" {
		ws.page.PendingNav = ""
		if !content.MayGo(ws.page.URL, normalizeWebNav(ws.page, next)) {
			return
		}
		// A page that goes on by itself, before the user has done anything in
		// it, takes its place in the history: Back would only be sent on again.
		if ws.page.PendingNavReplace || !ws.used {
			w.navigateReplace(normalizeWebNav(ws.page, next))
			return
		}
		w.navigate(normalizeWebNav(ws.page, next), true)
	}
}

// navigateReplace loads target in place of the page shown now.
func (w *Tab) navigateReplace(target string) {
	if w.at >= 0 && w.at < len(w.history) {
		w.history[w.at] = target
		w.places.drop(w.at)
		w.navigate(target, false)
		return
	}
	w.navigate(target, true)
}

// syncWebFocus gives the keyboard to what a script has focused, and takes it
// from a field that a script has blurred or removed.
func (w *Tab) syncWebFocus() {
	ws := &w.web
	n := ws.page.FocusedByScript()
	if n == ws.scriptFocus {
		return
	}
	ws.scriptFocus = n
	if n == ws.focused {
		return
	}
	ws.focused = n
	ws.wantKeys = n != nil
	ws.caretAt = time.Now()
	ws.dirtyLayout, ws.dirtyPaint = true, true
}

// takeKeys gives the page the window's keyboard when it has just opened or its
// script has focused a field. A person who is typing somewhere else in the
// window goes on there.
func (w *Tab) takeKeys(gtx layout.Context) {
	ws := &w.web
	if !ws.wantKeys && !ws.opened {
		return
	}
	busy := gtx.Focused(&w.bar) || gtx.Focused(&w.find.input) || gtx.Focused(&w.devtools.input)
	ws.wantKeys, ws.opened = false, false
	if !busy && !gtx.Focused(&ws.viewTag) {
		gtx.Execute(key.FocusCmd{Tag: &ws.viewTag})
	}
}

// nextWebEvent is the next event for the page.
func (w *Tab) nextWebEvent(gtx layout.Context) (event.Event, bool) {
	tag := &w.web.viewTag
	return gtx.Event(
		key.FocusFilter{Target: tag},
		key.Filter{Focus: tag, Name: key.NamePageUp},
		key.Filter{Focus: tag, Name: key.NamePageDown},
		key.Filter{Focus: tag, Name: key.NameUpArrow, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameDownArrow, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameLeftArrow, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameRightArrow, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameHome, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameEnd, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameSpace, Optional: key.ModShift},
		key.Filter{Focus: tag, Name: key.NameReturn},
		key.Filter{Focus: tag, Name: key.NameEnter},
		key.Filter{Focus: tag, Name: key.NameDeleteBackward, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameDeleteForward, Optional: moveMods},
		key.Filter{Focus: tag, Name: key.NameTab, Optional: key.ModShift},
		key.Filter{Focus: tag, Name: key.NameEscape},
		key.Filter{Focus: tag, Name: "C", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "A", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "X", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "V", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Focus: tag, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Focus: tag, Name: "Y", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "B", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "I", Required: key.ModShortcut},
		key.Filter{Focus: tag, Name: "U", Required: key.ModShortcut},
		transfer.TargetFilter{Target: tag, Type: "application/text"},
		// Every other unmodified (or shifted) key: the printable ones
		// type when no EditEvent comes for them (flushPendingKey).
		key.Filter{Focus: tag, Optional: key.ModShift},
		pointer.Filter{
			Target:  tag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Leave | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		},
	)
}

func (w *Tab) handleWebEvents(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	held := ws.held
	ws.held = nil
	for i, h := range held {
		if ws.away != nil {
			ws.held = append(ws.held, held[i:]...)
			break
		}
		w.webEvent(gtx, h.ev, size, scale, viewCSSH, h.scrollY)
	}
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			w.followMouse(gtx, scale)
			return
		}
		if ws.away != nil {
			w.awayEvent(gtx, ev, size, scale, viewCSSH)
			continue
		}
		w.webEvent(gtx, ev, size, scale, viewCSSH, ws.scrollY)
	}
}

// webEvent gives the page an event that came when it was scrolled to scrollY.
func (w *Tab) webEvent(gtx layout.Context, ev event.Event, size image.Point, scale, viewCSSH, scrollY float64) {
	ws := &w.web
	tag := &ws.viewTag
	switch e := ev.(type) {
	case key.EditEvent:
		// The platform types: its key.Events' text is never typed again.
		ws.editSeen = true
		ws.pendingKey = ""
		if ws.focused != nil && takesText(ws.focused) && e.Text != "" {
			w.typeText(e.Text)
		}
	case transfer.DataEvent:
		if r := e.Open(); r != nil {
			b, _ := io.ReadAll(io.LimitReader(r, 4<<20))
			r.Close()
			if len(b) > 0 && ws.focused != nil && takesText(ws.focused) {
				w.webKeyInput(content.KeyInputEvent{Text: string(b), Paste: true})
			}
		}
	case key.Event:
		if e.State != key.Press {
			return
		}
		if txt := printableKeyText(e); txt != "" && !ws.editSeen && ws.focused != nil && takesText(ws.focused) {
			// Wait a frame for this key's EditEvent before typing it.
			if ws.pendingKey != "" {
				w.typeText(ws.pendingKey)
			}
			ws.pendingKey, ws.pendingFrm = txt, ws.frameN
			gtx.Execute(op.InvalidateCmd{})
		}
		w.handleWebKey(gtx, e, viewCSSH)
	case pointer.Event:
		if w.scrollbarEvent(gtx, e, size, viewCSSH) || w.innerBarEvent(gtx, e, scale) {
			return
		}
		switch e.Kind {
		case pointer.Scroll:
			deltaCSS := float64(e.Scroll.Y) / scale
			across := float64(e.Scroll.X) / scale
			if ws.page != nil && ws.page.MenuOpen() {
				took := ws.page.ScrollMenu(float64(e.Position.X)/scale, float64(e.Position.Y)/scale+scrollY, deltaCSS)
				ws.dirtyLayout, ws.dirtyPaint = true, true
				if took {
					return
				}
			}
			if w.innerWheel(gtx, float64(e.Position.X)/scale, float64(e.Position.Y)/scale+scrollY, across, deltaCSS) {
				return
			}
			w.scrollWheel(deltaCSS)
		case pointer.Move:
			ws.mouse.at, ws.mouse.in, ws.mouse.moved = e.Position, true, true
		case pointer.Leave:
			ws.mouse.in, ws.mouse.moved = false, true
		case pointer.Press:
			if e.Buttons.Contain(pointer.ButtonPrimary) || e.Buttons == 0 {
				gtx.Execute(key.FocusCmd{Tag: tag})
				docX := float64(e.Position.X) / scale
				docY := float64(e.Position.Y)/scale + scrollY
				extend, newTab := e.Modifiers.Contain(key.ModShift), e.Modifiers.Contain(key.ModShortcut)
				w.click(docX, docY, e.Modifiers, nil, func(p *content.Page, x, y float64, focused *dom.Node) content.ClickResult {
					p.Extend, p.NewTab = extend, newTab
					return p.Press(x, y, focused)
				})
			}
		case pointer.Drag: // the way of the mouse while its button is down
			ws.mouse.at, ws.mouse.in, ws.mouse.moved = e.Position, true, true
		case pointer.Release, pointer.Cancel:
			if !ws.pressed {
				return
			}
			ws.pressed, ws.mouse.moved = false, false
			docX, docY := float64(e.Position.X)/scale, float64(e.Position.Y)/scale+scrollY
			w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
				if e.Kind == pointer.Cancel {
					p.CancelPress()
					return content.ClickResult{}
				}
				p.NewTab = e.Modifiers.Contain(key.ModShortcut)
				return p.Release(docX, docY, focused)
			}, func(res content.ClickResult) { w.applyWebResult(res, e.Modifiers) })
		}
	}
}

// scrollWheel scrolls by what a wheel or a trackpad sent.
func (w *Tab) scrollWheel(deltaCSS float64) {
	if math.Abs(deltaCSS) < 24 {
		// Fine trackpad gesture: direct 1:1 tracking with zero lag.
		w.scrollWebBy(deltaCSS)
	} else {
		// Mouse wheel or fast scroll impulse: smooth eased glide.
		w.smoothScrollWebBy(deltaCSS)
	}
}

// flushPendingKey types a printable key.Event's text whose EditEvent did
// not come within a frame (platforms that send key.Events only).
func (w *Tab) flushPendingKey() {
	ws := &w.web
	if ws.pendingKey == "" || ws.pendingFrm >= ws.frameN {
		return
	}
	txt := ws.pendingKey
	ws.pendingKey = ""
	if ws.focused != nil && takesText(ws.focused) {
		w.typeText(txt)
	}
}

// usShift is what Shift makes of the US keyboard's non-letter keys.
var usShift = map[key.Name]string{
	"1": "!", "2": "@", "3": "#", "4": "$", "5": "%", "6": "^", "7": "&", "8": "*", "9": "(", "0": ")",
	"-": "_", "=": "+", "[": "{", "]": "}", "\\": "|", ";": ":", "'": "\"", "`": "~", ",": "<", ".": ">", "/": "?",
}

// printableKeyText is the text a key press types on a US keyboard, or ""
// for keys that type nothing (named keys, shortcuts).
func printableKeyText(e key.Event) string {
	if e.Modifiers&^key.ModShift != 0 {
		return ""
	}
	shift := e.Modifiers.Contain(key.ModShift)
	if e.Name == key.NameSpace {
		return " "
	}
	s := string(e.Name)
	if utf8.RuneCountInString(s) != 1 {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case r >= 'A' && r <= 'Z':
		if shift {
			return s
		}
		return strings.ToLower(s)
	case shift:
		return usShift[e.Name]
	case r >= 0x20 && r < 0x7f: // Gio names named keys with symbols (⏎, ⌫, ←)
		return s
	}
	return ""
}

func (w *Tab) scrollWebBy(deltaCSS float64) {
	ws := &w.web
	if !ws.has() || deltaCSS == 0 {
		return
	}
	next := ws.scrollY + deltaCSS
	if next < 0 {
		next = 0
	}
	if next > ws.scrollMx {
		next = ws.scrollMx
	}
	ws.scrollTarget = next
	ws.scrollAnimating = false
	ws.scrollLastFrame = time.Time{}
	if math.Abs(next-ws.scrollY) > 0.01 {
		ws.scrollY = next
		ws.pageScrolled()
	}
}

func (w *Tab) smoothScrollWebTo(targetCSS float64) {
	ws := &w.web
	if !ws.has() {
		return
	}
	if targetCSS < 0 {
		targetCSS = 0
	}
	if targetCSS > ws.scrollMx {
		targetCSS = ws.scrollMx
	}
	ws.scrollTarget = targetCSS
	diff := ws.scrollTarget - ws.scrollY
	if math.Abs(diff) < 0.5 {
		ws.scrollAnimating = false
		ws.scrollLastFrame = time.Time{}
		if math.Abs(diff) > 0.01 {
			ws.scrollY = ws.scrollTarget
			ws.pageScrolled()
		}
		return
	}
	// Advance immediately for instant visual feedback, then glide smoothly.
	ws.scrollY += diff * 0.35
	ws.pageScrolled()
	ws.scrollAnimating = true
}

func (w *Tab) smoothScrollWebBy(deltaCSS float64) {
	ws := &w.web
	if !ws.has() || deltaCSS == 0 {
		return
	}
	base := ws.scrollY
	if ws.scrollAnimating {
		base = ws.scrollTarget
	}
	w.smoothScrollWebTo(base + deltaCSS)
}

func (w *Tab) advanceSmoothScroll(now time.Time) bool {
	ws := &w.web
	if !ws.has() || !ws.scrollAnimating {
		return false
	}
	if ws.scrollTarget < 0 {
		ws.scrollTarget = 0
	}
	if ws.scrollTarget > ws.scrollMx {
		ws.scrollTarget = ws.scrollMx
	}
	dt := 16 * time.Millisecond
	if !ws.scrollLastFrame.IsZero() {
		if d := now.Sub(ws.scrollLastFrame); d >= 8*time.Millisecond && d <= 50*time.Millisecond {
			dt = d
		}
	}
	ws.scrollLastFrame = now
	diff := ws.scrollTarget - ws.scrollY
	if math.Abs(diff) < 0.5 {
		ws.scrollY = ws.scrollTarget
		ws.scrollAnimating = false
		ws.scrollLastFrame = time.Time{}
		ws.pageScrolled()
		return false
	}
	alpha := 1.0 - math.Exp(-dt.Seconds()*18.0)
	ws.scrollY += diff * alpha
	ws.pageScrolled()
	return true
}

// hoverPreviewParts formats a hovered destination URL for the floating
// bottom-left URL preview pill, tagging YouTube video links for hardware AVD.
func hoverPreviewParts(rawURL string) (badge, displayURL string) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", ""
	}
	if isYouTubeCardURL(u) || looksLikeDirectVideoURL(u) {
		badge = "[Hardware Video]"
	}
	runes := []rune(u)
	const maxRunes = 88
	if len(runes) > maxRunes {
		u = string(runes[:maxRunes-1]) + "…"
	}
	return badge, u
}

// hoverPreviewText returns the full single-line preview label for a hovered URL.
func hoverPreviewText(rawURL string) string {
	badge, displayURL := hoverPreviewParts(rawURL)
	if badge == "" {
		return displayURL
	}
	return badge + " " + displayURL
}

func (w *Tab) paintHoverPill(gtx layout.Context, size image.Point) {
	badge, displayURL := hoverPreviewParts(w.hover)
	if displayURL == "" {
		return
	}
	margin := gtx.Dp(8)
	maxW := size.X - 2*margin
	if maxW < gtx.Dp(80) {
		return
	}
	pgtx := gtx
	pgtx.Constraints = layout.Constraints{Max: image.Pt(maxW, gtx.Dp(28))}
	m := op.Record(pgtx.Ops)
	d := layout.Inset{Left: 9, Right: 9, Top: 4, Bottom: 4}.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		if badge == "" {
			return w.text(gtx, displayURL, mono, 11, w.pal.ink, font.Normal)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, badge, mono, 11, w.pal.accent, font.Bold)
			}),
			layout.Rigid(gap(6)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, displayURL, mono, 11, w.pal.ink, font.Normal)
			}),
		)
	})
	call := m.Stop()
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		return
	}
	pillW := min(d.Size.X, maxW)
	pillH := d.Size.Y
	pillSz := image.Pt(pillW, pillH)
	pos := image.Pt(margin, max(margin, size.Y-pillH-margin))
	st := op.Offset(pos).Push(gtx.Ops)
	borderCol := w.pal.ruleStrong
	if badge != "" {
		borderCol = w.pal.accent
	}
	r := gtx.Dp(6)
	rrect(gtx, pillSz, r, borderCol)
	inner := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	if pillSz.X > 2 && pillSz.Y > 2 {
		rrect(gtx, pillSz.Sub(image.Pt(2, 2)), max(1, r-1), withAlpha(w.pal.head, 0xf2))
	}
	inner.Pop()
	cl := clip.Rect{Max: pillSz}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	cl.Pop()
	st.Pop()
}

// moveMods can be held with the keys that move the caret of a field.
const moveMods = key.ModShift | key.ModShortcut | key.ModShortcutAlt

// fieldKey is what a key does in a text field.
func fieldKey(e key.Event) (ev content.KeyInputEvent, ok bool) {
	ev = content.KeyInputEvent{Shift: e.Modifiers.Contain(key.ModShift), Word: e.Modifiers.Contain(key.ModShortcutAlt)}
	switch e.Name {
	case key.NameDeleteBackward:
		ev.Key = "Backspace"
	case key.NameDeleteForward:
		ev.Key = "Delete"
	case key.NameEscape:
		ev.Key = "Escape"
	case key.NameTab:
		ev.Key = "Tab"
	case "Z", "Y":
		if !e.Modifiers.Contain(key.ModShortcut) {
			return ev, false
		}
		if ev.Key = "Undo"; ev.Shift || e.Name == "Y" {
			ev.Key = "Redo"
		}
	case "B", "I", "U":
		if !e.Modifiers.Contain(key.ModShortcut) {
			return ev, false
		}
		ev.Key = map[key.Name]string{"B": "Bold", "I": "Italic", "U": "Underline"}[e.Name]
	default:
		ev.Key = selectKeys[e.Name]
	}
	if key.ModShortcut != key.ModShortcutAlt && e.Modifiers.Contain(key.ModShortcut) { // as on a Mac
		switch ev.Key {
		case "ArrowLeft":
			ev.Key = "Home"
		case "ArrowRight":
			ev.Key = "End"
		case "ArrowUp":
			ev.Key, ev.Word = "Home", true
		case "ArrowDown":
			ev.Key, ev.Word = "End", true
		}
	}
	return ev, ev.Key != ""
}

// selectKeys are the keys that a drop-down takes.
var selectKeys = map[key.Name]string{
	key.NameDownArrow: "ArrowDown", key.NameUpArrow: "ArrowUp", key.NameLeftArrow: "ArrowLeft", key.NameRightArrow: "ArrowRight",
	key.NamePageDown: "PageDown", key.NamePageUp: "PageUp", key.NameHome: "Home", key.NameEnd: "End",
	key.NameReturn: "Enter", key.NameEnter: "Enter",
}

func (w *Tab) handleWebKey(gtx layout.Context, e key.Event, viewCSSH float64) {
	ws := &w.web
	if ws.page == nil {
		return
	}
	inText := ws.focused != nil && takesText(ws.focused)
	if e.Modifiers.Contain(key.ModShortcut) {
		switch e.Name {
		case "C", "X":
			txt := ws.page.SelectedText()
			if txt == "" && !inText {
				txt = w.hover
			}
			if txt != "" {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(txt)),
				})
				if inText && e.Name == "X" {
					w.webKeyInput(content.KeyInputEvent{Key: "Cut"})
				}
			}
			return
		case "V":
			if inText {
				gtx.Execute(clipboard.ReadCmd{Tag: &ws.viewTag})
			}
			return
		case "A":
			if inText {
				w.webKeyInput(content.KeyInputEvent{Key: "SelectAll"})
			} else {
				ws.page.SelectAll()
				ws.dirtyPaint = true
			}
			return
		}
	}
	if inText {
		if ev, ok := fieldKey(e); ok {
			w.webKeyInput(ev)
		}
		return
	}
	if ws.page.TakesArrows(ws.focused) && e.Modifiers&^key.ModShift == 0 {
		if k := selectKeys[e.Name]; k != "" {
			w.webKeyInput(content.KeyInputEvent{Key: k})
			return
		}
		if txt := printableKeyText(e); txt != "" {
			w.webKeyInput(content.KeyInputEvent{Text: txt})
			return
		}
	}
	switch e.Name {
	case key.NameDownArrow:
		if e.Modifiers.Contain(key.ModShortcut) {
			w.keyScroll(gtx, math.Inf(1))
		} else {
			w.keyScroll(gtx, 56)
		}
	case key.NameUpArrow:
		if e.Modifiers.Contain(key.ModShortcut) {
			w.keyScroll(gtx, math.Inf(-1))
		} else {
			w.keyScroll(gtx, -56)
		}
	case key.NamePageDown:
		w.keyScroll(gtx, math.Max(120, viewCSSH*0.85))
	case key.NamePageUp:
		w.keyScroll(gtx, -math.Max(120, viewCSSH*0.85))
	case key.NameSpace:
		if n := ws.focused; n != nil && (n.Tag == "button" || n.Tag == "input") {
			w.activateFocusedElement()
		} else if e.Modifiers.Contain(key.ModShift) {
			w.keyScroll(gtx, -math.Max(120, viewCSSH*0.85))
		} else {
			w.keyScroll(gtx, math.Max(120, viewCSSH*0.85))
		}
	case key.NameHome:
		w.keyScroll(gtx, math.Inf(-1))
	case key.NameEnd:
		w.keyScroll(gtx, math.Inf(1))
	case key.NameTab:
		w.webKeyInput(content.KeyInputEvent{Key: "Tab", Shift: e.Modifiers.Contain(key.ModShift)})
	case key.NameEscape:
		w.webKeyInput(content.KeyInputEvent{Key: "Escape"})
	case key.NameReturn, key.NameEnter:
		if ws.focused != nil {
			w.activateFocusedElement()
		}
	}
}

// HitTestWeb returns the deepest DOM node under document coordinates (docX, docY).
func (w *Tab) HitTestWeb(docX, docY float64) *dom.Node {
	if w.web.page == nil {
		return nil
	}
	if w.web.box == nil {
		w.EnsureWebLayout(w.web.viewW, w.web.viewH)
	}
	return w.web.page.HitTest(docX, docY)
}

func (w *Tab) clearWebHover() {
	w.web.hoverPtr = false
	w.web.hoverText = false
	w.web.hasHoverRect = false
	w.hover = ""
}

// mouseAt is where the mouse is in the window, for a page that is told at most
// once a frame, and again when it has scrolled under a mouse that is still.
type mouseAt struct {
	at        f32.Point
	in, moved bool
	scrollY   float64 // of the page when it was last told or found moved
	since     time.Time
}

// followMouse tells the page where the mouse is now.
func (w *Tab) followMouse(gtx layout.Context, scale float64) {
	ws := &w.web
	m := &ws.mouse
	if ws.away != nil || ws.page == nil {
		return
	}
	due := ws.moveAt.Add(16 * time.Millisecond)
	if m.in && m.scrollY != ws.scrollY {
		m.scrollY, m.since = ws.scrollY, gtx.Now
	}
	if !m.moved {
		if m.since.IsZero() {
			return
		}
		due = m.since.Add(100 * time.Millisecond) // it has come to rest
	}
	if gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	m.moved, m.since = false, time.Time{}
	ws.moveAt = gtx.Now
	// A selection that is dragged past an edge scrolls the page.
	if ws.pressed && ws.page.Selecting() {
		past := min(float64(m.at.Y)/scale, 0) + max(float64(m.at.Y)/scale-ws.viewH, 0)
		if was := ws.scrollY; past != 0 {
			if w.scrollWebBy(max(-60, min(60, past/2))); ws.scrollY != was {
				m.moved = true
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
			}
		}
	}
	if !m.in {
		ws.inner.shown = ws.inner.drag != nil
		w.clearWebHover()
		w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
			return content.ClickResult{Changed: p.MouseLeave()}
		}, func(content.ClickResult) {})
		return
	}
	ws.inner.bar, ws.inner.shown = ws.page.ScrollBarAt(float64(m.at.X)/scale, float64(m.at.Y)/scale+ws.scrollY)
	w.updateWebHover(float64(m.at.X)/scale, float64(m.at.Y)/scale+ws.scrollY)
}

func (w *Tab) updateWebHover(docX, docY float64) {
	ws := &w.web
	if ws.page == nil {
		w.clearWebHover()
		return
	}
	if ws.box == nil {
		w.EnsureWebLayout(ws.viewW, ws.viewH)
	}
	// Pages see the mouse as in Chrome: trusted pointer/mouse move, over and
	// out events.
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		return content.ClickResult{Changed: p.MouseMove(docX, docY)}
	}, func(content.ClickResult) { w.showHover(docX, docY) })
}

// showHover shows what is under the mouse.
func (w *Tab) showHover(docX, docY float64) {
	ws := &w.web
	w.clearWebHover()
	href, cursor := ws.page.HoverInfo(docX, docY)
	if href != "" {
		w.hover = normalizeWebNav(ws.page, href)
	}
	switch cursor {
	case "pointer":
		ws.hoverPtr = true
	case "text":
		ws.hoverText = true
	}
	if ws.hoverPtr && ws.box != nil {
		if n := interactiveAncestor(ws.page.HitTest(docX, docY)); n != nil {
			if x, y, bw, bh, ok := ws.page.Rect(n); ok && bw > 0 && bh > 0 {
				ws.hoverRect = [4]float64{x, y + ws.scrollY, bw, bh}
				ws.hasHoverRect = true
			}
		}
	}
}

func interactiveAncestor(n *dom.Node) *dom.Node {
	for cur := n; cur != nil; cur = cur.Up() {
		if cur.Type != dom.TypeElement {
			continue
		}
		switch cur.Tag {
		case "a", "button", "video", "input", "select", "textarea", "summary":
			return cur
		}
		if cur.Get("onclick") != "" || cur.Get("role") == "button" || cur.Get("role") == "link" {
			return cur
		}
	}
	return nil
}

func (w *Tab) showActionToast(msg string, dur time.Duration) {
	w.web.actionToast = msg
	w.web.actionUntil = time.Now().Add(dur)
	w.poke()
}

func (w *Tab) paintWebHoverHighlight(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	if !ws.hasHoverRect || !ws.hoverPtr {
		return
	}
	r := docRectToViewport(ws.hoverRect, ws.scrollY, scale, size)
	if r.Empty() {
		return
	}
	bw := max(2, gtx.Dp(2))
	rad := gtx.Dp(6)
	st := op.Offset(r.Min).Push(gtx.Ops)
	rrect(gtx, r.Size(), rad, withAlpha(w.pal.accent, 0x22))
	borderCol := withAlpha(w.pal.accent, 0xcc)
	wpx, hpx := r.Dx(), r.Dy()
	rrect(gtx, image.Pt(wpx, bw), 1, borderCol)
	bop := op.Offset(image.Pt(0, max(0, hpx-bw))).Push(gtx.Ops)
	rrect(gtx, image.Pt(wpx, bw), 1, borderCol)
	bop.Pop()
	rrect(gtx, image.Pt(bw, hpx), 1, borderCol)
	rop := op.Offset(image.Pt(max(0, wpx-bw), 0)).Push(gtx.Ops)
	rrect(gtx, image.Pt(bw, hpx), 1, borderCol)
	rop.Pop()
	st.Pop()
}

func (w *Tab) paintWebClickFeedback(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	if ws.clickAt.IsZero() {
		return
	}
	if ws.clickNew { // from here on by the frames' clock, however late they are
		ws.clickAt, ws.clickNew = gtx.Now, false
	}
	const dur = 320 * time.Millisecond
	elapsed := gtx.Now.Sub(ws.clickAt)
	if elapsed >= dur {
		ws.clickAt = time.Time{}
		ws.hasClickRect = false
		return
	}
	t := float64(elapsed) / float64(dur)
	fade := 1.0 - t
	if ws.hasClickRect {
		r := docRectToViewport(ws.clickRect, ws.scrollY, scale, size)
		if !r.Empty() {
			st := op.Offset(r.Min).Push(gtx.Ops)
			rrect(gtx, r.Size(), gtx.Dp(6), withAlpha(w.pal.accent, uint8(0x55*fade)))
			st.Pop()
		}
	}
	cx := int(math.Round(ws.clickPos[0] * scale))
	cy := int(math.Round((ws.clickPos[1] - ws.scrollY) * scale))
	rad := gtx.Dp(6) + int(math.Round(float64(gtx.Dp(18))*t))
	dotRect := image.Rect(cx-rad, cy-rad, cx+rad, cy+rad).Intersect(image.Rectangle{Max: size})
	if !dotRect.Empty() {
		st := op.Offset(dotRect.Min).Push(gtx.Ops)
		rrect(gtx, dotRect.Size(), rad, withAlpha(w.pal.accent, uint8(0x70*fade)))
		st.Pop()
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
}

func (w *Tab) paintActionToast(gtx layout.Context, size image.Point) {
	ws := &w.web
	if ws.actionToast == "" {
		return
	}
	if !ws.actionUntil.IsZero() && gtx.Now.After(ws.actionUntil) {
		ws.actionToast = ""
		ws.actionUntil = time.Time{}
		return
	}
	margin := gtx.Dp(10)
	maxW := size.X - 2*margin
	if maxW < gtx.Dp(120) {
		return
	}
	pgtx := gtx
	pgtx.Constraints = layout.Constraints{Max: image.Pt(maxW, gtx.Dp(36))}
	m := op.Record(pgtx.Ops)
	d := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		return w.text(gtx, ws.actionToast, sans, 12, w.pal.ink, font.Bold)
	})
	call := m.Stop()
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		return
	}
	pillW := min(d.Size.X, maxW)
	pillH := d.Size.Y
	pillSz := image.Pt(pillW, pillH)
	pos := image.Pt((size.X-pillW)/2, margin)
	st := op.Offset(pos).Push(gtx.Ops)
	r := gtx.Dp(8)
	rrect(gtx, pillSz, r, w.pal.accent)
	if pillSz.X > 4 && pillSz.Y > 4 {
		in := op.Offset(image.Pt(2, 2)).Push(gtx.Ops)
		rrect(gtx, pillSz.Sub(image.Pt(4, 4)), max(1, r-2), withAlpha(w.pal.head, 0xf8))
		in.Pop()
	}
	cl := clip.Rect{Max: pillSz}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	cl.Pop()
	st.Pop()
	if !ws.actionUntil.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: ws.actionUntil})
	}
}

func docRectToViewport(box [4]float64, scrollY, scale float64, size image.Point) image.Rectangle {
	x0 := int(math.Floor(box[0] * scale))
	y0 := int(math.Floor((box[1] - scrollY) * scale))
	x1 := int(math.Ceil((box[0] + box[2]) * scale))
	y1 := int(math.Ceil((box[1] + box[3] - scrollY) * scale))
	return image.Rect(x0, y0, x1, y1).Intersect(image.Rectangle{Max: size})
}

// ClickWeb performs hit-testing at document CSS coordinates (docX, docY) via
// content.Page.Click, updating focus, form state, scroll position, and
// navigating links or submitting forms. It returns the resolved target URL if a
// navigation or form submission occurred.
func (w *Tab) ClickWeb(docX, docY float64, mods key.Modifiers) string {
	to := ""
	w.takeBack(-1)
	w.click(docX, docY, mods, func(url string) { to = url }, (*content.Page).Click)
	w.takeBack(-1)
	return to
}

// click gives the page a click, or only the press that begins one, by do, and
// tells went, if there is one, where that led.
func (w *Tab) click(docX, docY float64, mods key.Modifiers, went func(url string), do func(p *content.Page, docX, docY float64, focused *dom.Node) content.ClickResult) {
	ws := &w.web
	if went == nil {
		went = func(string) {}
	}
	if ws.page == nil {
		return
	}
	if ws.box == nil {
		w.EnsureWebLayout(ws.viewW, ws.viewH)
	}
	ws.clickAt, ws.clickNew = time.Now(), true
	ws.clickPos = [2]float64{docX, docY}
	ws.inner.keys = ws.page.HitTest(docX, docY)
	ws.hasClickRect = ws.hasHoverRect
	ws.clickRect = ws.hoverRect
	if !ws.hasClickRect && ws.box != nil {
		if n := interactiveAncestor(ws.page.HitTest(docX, docY)); n != nil {
			if x, y, bw, bh, ok := ws.page.Rect(n); ok && bw > 0 && bh > 0 {
				ws.clickRect = [4]float64{x, y + ws.scrollY, bw, bh}
				ws.hasClickRect = true
			}
		}
	}
	w.poke()
	ws.used = true
	if href, _ := ws.page.HoverInfo(docX, docY); isYouTubeCardURL(href) {
		// Before the page sees the click: YouTube's own script cancels it
		// and loads its watch page in place.
		if u := normalizeWebNav(ws.page, href); w.playYouTube(u) {
			went(u)
			return
		}
	}
	ws.pressed = true
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		return do(p, docX, docY, focused)
	}, func(res content.ClickResult) { went(w.applyWebResult(res, mods)) })
}

// playYouTube opens the YouTube video u in the hardware player and reports
// whether there is one.
func (w *Tab) playYouTube(u string) bool {
	play := w.opt.OnYouTube
	if play == nil {
		return false
	}
	w.showActionToast("Loading YouTube video in hardware player…", 10*time.Second)
	play(u)
	return true
}

func (w *Tab) applyWebResult(res content.ClickResult, mods key.Modifiers) string {
	ws := &w.web
	if res.Blur {
		if ws.focused != nil {
			ws.focused = nil
			ws.dirtyLayout = true
			ws.dirtyPaint = true
		}
	} else if res.Focus != nil {
		if ws.focused != res.Focus {
			ws.focused = res.Focus
			ws.caretAt = time.Now()
			ws.dirtyLayout = true
			ws.dirtyPaint = true
		}
	}
	if res.Navigate == "" && res.Post == nil {
		w.syncWebFocus()
	}
	if res.Changed {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
	if res.ScrollTo != nil {
		w.scrollWebBy(*res.ScrollTo - ws.scrollY)
	}
	if res.Post != nil {
		w.navigateFormPost(*res.Post)
		return res.Post.URL
	}
	if res.Navigate != "" {
		resolved := normalizeWebNav(ws.page, res.Navigate)
		if !content.MayGo(ws.page.URL, resolved) {
			return ""
		}
		if isYouTubeCardURL(resolved) && w.playYouTube(resolved) {
			return resolved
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
	return ""
}

// TypeWebText appends text to the currently focused text input or textarea and
// notifies QuickJS via content.Page.KeyInput.
func (w *Tab) TypeWebText(text string) {
	w.takeBack(-1)
	w.typeText(text)
	w.takeBack(-1)
}

func (w *Tab) typeText(text string) {
	ws := &w.web
	if ws.page == nil || ws.focused == nil || text == "" {
		return
	}
	w.webKeyInput(content.KeyInputEvent{Text: text})
}

// BackspaceWebText deletes the last rune from the currently focused text input
// via content.Page.KeyInput.
func (w *Tab) BackspaceWebText() {
	ws := &w.web
	if ws.page == nil || ws.focused == nil {
		return
	}
	w.webKeyInput(content.KeyInputEvent{Key: "Backspace"})
}

// webKeyInput sends one keystroke to the focused element and acknowledges
// it: the viewport repaints this frame and the caret shows solid.
func (w *Tab) webKeyInput(ev content.KeyInputEvent) {
	ws := &w.web
	ws.used = true
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		res := p.KeyInput(focused, ev)
		res.Changed = true
		return res
	}, func(res content.ClickResult) {
		ws.caretAt = time.Now()
		w.applyWebResult(res, 0)
		w.poke()
	})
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
		_, _ = ws.page.Runtime.Call("__focusByID", id)
	}
}

func (w *Tab) activateFocusedElement() {
	ws := &w.web
	el := ws.focused
	if el == nil || ws.page == nil {
		return
	}
	if x, y, bw, bh, ok := ws.page.Rect(el); ok && bw > 0 && bh > 0 {
		w.click(x+bw/2, y+ws.scrollY+bh/2, 0, nil, (*content.Page).Click)
		return
	}
	if el.Tag == "a" {
		if href := strings.TrimSpace(el.Get("href")); href != "" {
			w.navigate(resolveWebHref(ws.page, href), true)
		}
		return
	}
	if el.Tag == "button" || (el.Tag == "input" && strings.EqualFold(strings.TrimSpace(el.Get("type")), "submit")) {
		bt := strings.ToLower(strings.TrimSpace(el.Get("type")))
		if el.Tag == "input" || bt == "" || bt == "submit" {
			if form := associatedWebForm(ws.page.Doc, el); form != nil {
				w.SubmitWebForm(form, el)
			}
		}
	}
}

// SubmitWebForm dispatches a cancelable JS submit event and, if not prevented,
// serializes the form's inputs and navigates (GET) or submits (POST via
// content.LoadFormPost).
func (w *Tab) SubmitWebForm(form, submitter *dom.Node) string {
	ws := &w.web
	if form == nil || ws.page == nil {
		return ""
	}
	if ws.page.Runtime != nil && ws.page.JSDOM != nil {
		fid := ws.page.JSDOM.ID(form)
		sid := 0
		if submitter != nil {
			sid = ws.page.JSDOM.ID(submitter)
		}
		val, err := ws.page.Runtime.Call("__submitForm", fid, sid)
		if ws.page.ConsumeDOMChanged() {
			ws.dirtyLayout, ws.dirtyPaint = true, true
		}
		if ws.page.PendingPost != nil {
			sub := *ws.page.PendingPost
			ws.page.PendingPost = nil
			w.navigateFormPost(sub)
			return sub.URL
		}
		if next := strings.TrimSpace(ws.page.PendingNav); next != "" {
			ws.page.PendingNav = ""
			resolved := normalizeWebNav(ws.page, next)
			w.navigate(resolved, true)
			return resolved
		}
		if err == nil && fmt.Sprint(val) == "0" {
			return ""
		}
	}

	action := ""
	if submitter != nil {
		action = strings.TrimSpace(submitter.Get("formaction"))
	}
	if action == "" {
		action = strings.TrimSpace(form.Get("action"))
	}
	if action == "" {
		action = ws.page.URL
	}
	targetURL := resolveWebHref(ws.page, action)
	method := ""
	if submitter != nil {
		method = strings.ToUpper(strings.TrimSpace(submitter.Get("formmethod")))
	}
	if method == "" {
		method = strings.ToUpper(strings.TrimSpace(form.Get("method")))
	}
	if method == "" {
		method = http.MethodGet
	}
	enctype := ""
	if submitter != nil {
		enctype = strings.ToLower(strings.TrimSpace(submitter.Get("formenctype")))
	}
	if enctype == "" {
		enctype = strings.ToLower(strings.TrimSpace(form.Get("enctype")))
	}

	vals := collectFormValsForDoc(ws.page.Doc, form, submitter)
	ref := ws.page.URL
	origin := webOriginOfURL(ref)
	if method == http.MethodPost {
		var sub content.FormSubmission
		switch enctype {
		case "text/plain":
			var b strings.Builder
			for k, vs := range vals {
				for _, v := range vs {
					b.WriteString(k)
					b.WriteByte('=')
					b.WriteString(v)
					b.WriteString("\r\n")
				}
			}
			sub = content.FormSubmission{
				URL:         targetURL,
				Method:      http.MethodPost,
				ContentType: "text/plain",
				Body:        []byte(b.String()),
				Referrer:    ref,
				Origin:      origin,
			}
		case "multipart/form-data":
			const boundary = "----GoDeepFormSubmitBoundary"
			var b strings.Builder
			for k, vs := range vals {
				for _, v := range vs {
					b.WriteString("--" + boundary + "\r\n")
					b.WriteString(`Content-Disposition: form-data; name="` + strings.ReplaceAll(k, `"`, "%22") + "\"\r\n\r\n")
					b.WriteString(v)
					b.WriteString("\r\n")
				}
			}
			b.WriteString("--" + boundary + "--\r\n")
			sub = content.FormSubmission{
				URL:         targetURL,
				Method:      http.MethodPost,
				ContentType: "multipart/form-data; boundary=" + boundary,
				Body:        []byte(b.String()),
				Referrer:    ref,
				Origin:      origin,
			}
		default:
			sub = content.FormSubmission{
				URL:         targetURL,
				Method:      http.MethodPost,
				ContentType: "application/x-www-form-urlencoded",
				Body:        []byte(vals.Encode()),
				Referrer:    ref,
				Origin:      origin,
			}
		}
		w.navigateFormPost(sub)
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

func (w *Tab) webFetcher(ctx context.Context) *fetch.Fetcher {
	f := w.win.ensureFetcher()
	if st := w.opt.Store; st != nil {
		if f.Cookies == nil {
			if jar, err := cookies.OpenCookieJarStore(ctx, st); err == nil {
				f.SetCookieJar(jar)
			}
		} else if !f.Cookies.HasStore() {
			_ = f.Cookies.AttachStore(ctx, st)
		}
	}
	return f
}

func webOriginOfURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return ""
	}
	return scheme + "://" + u.Host
}

func associatedWebForm(doc, n *dom.Node) *dom.Node {
	if n == nil {
		return nil
	}
	if fid := strings.TrimSpace(n.Get("form")); fid != "" {
		if doc != nil {
			if f := doc.ByID(fid); f != nil && f.Type == dom.TypeElement && f.Tag == "form" {
				return f
			}
		}
		return nil
	}
	return ancestorTag(n, "form")
}

func (w *Tab) navigateFormPost(sub content.FormSubmission) {
	if w.cancel != nil {
		w.cancel()
	}
	w.history = append(w.history[:min(w.at+1, len(w.history))], sub.URL)
	w.at = len(w.history) - 1
	w.places.drop(w.at)
	ctx, cancel := context.WithCancel(w.ctx)
	w.cancel = cancel
	w.seq++
	seq := w.seq
	w.popups.asks = nil
	w.web.previewImg = nil
	w.web.previewTitle = ""
	w.loading, w.started = true, time.Now()
	w.sentOn()
	w.setAddress(sub.URL)
	f := w.webFetcher(ctx)
	onPreview := w.previewCallback(ctx, seq)
	w.opt.Go("gofar-post", func() {
		start := time.Now()
		view := w.awaitView(ctx)
		page, err := content.LoadFormPost(ctx, sub, w.pageOptions(ctx, view, f, onPreview))
		finalURL := sub.URL
		rawSize := 0
		if page != nil {
			if page.URL != "" {
				finalURL = page.URL
			}
			if ns := page.NetworkSnapshot(); len(ns) > 0 {
				rawSize = ns[0].Bytes
			}
		}
		l := loaded{seq: seq, target: finalURL, webPage: page, rawSize: rawSize, err: err, took: time.Since(start)}
		select {
		case w.pages <- l:
		case <-ctx.Done():
			if page != nil {
				_ = page.Close()
			}
			return
		}
		w.poke()
	})
}

func findBoxForNode(root *weblayout.Box, target *dom.Node) *weblayout.Box {
	return weblayout.FindBox(root, target)
}

// normalizeWebNav preserves Banquet SQLite targets (e.g. "godeep.db" linked
// from godeep://home) that url.ResolveReference turns into "godeep://home/godeep.db".
func normalizeWebNav(page *content.Page, resolved string) string {
	resolved = strings.TrimSpace(resolved)
	if resolved == "" {
		return ""
	}
	if page != nil && isBuiltInURL(page.URL) {
		lower := strings.ToLower(resolved)
		if strings.HasPrefix(lower, "godeep://home/") {
			tail := resolved[len("godeep://home/"):]
			if _, ok := gofar.ParseBanquet(tail); ok {
				return tail
			}
		}
	}
	return resolved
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
			return normalizeWebNav(page, resolved)
		}
		return gofar.ResolveHref(page.URL, href)
	}
	return href
}

func ancestorTag(n *dom.Node, tag string) *dom.Node {
	for cur := n; cur != nil; cur = cur.Up() {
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

func collectFormVals(form, submitter *dom.Node) url.Values {
	return collectFormValsForDoc(nil, form, submitter)
}

func collectFormValsForDoc(doc, form, submitter *dom.Node) url.Values {
	vals := url.Values{}
	root := form
	if doc != nil {
		root = doc
	}
	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil {
			return
		}
		if n.Type == dom.TypeElement && !n.HasAttr("disabled") {
			switch n.Tag {
			case "input", "textarea", "button", "select":
				if associatedWebForm(doc, n) != form {
					break
				}
				name := n.Get("name")
				if name != "" {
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
							vals.Add(name, n.Get("value"))
						}
					case "textarea":
						v := n.Get("value")
						if v == "" && !n.HasAttr("value") {
							v = n.TextContent()
						}
						vals.Add(name, v)
					case "button":
						if n == submitter {
							vals.Add(name, n.Get("value"))
						}
					case "select":
						var firstOpt string
						var selected bool
						var walkOpts func(*dom.Node)
						walkOpts = func(opt *dom.Node) {
							if opt == nil {
								return
							}
							if opt.Type == dom.TypeElement && opt.Tag == "option" {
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
							for _, c := range opt.Children {
								walkOpts(c)
							}
						}
						walkOpts(n)
						if !selected && firstOpt != "" {
							vals.Add(name, firstOpt)
						}
					}
				}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return vals
}

// webSideItems extracts outline headings and links from a loaded content.Page
// via Page.Outline and Page.ScrollYForNode for the left navigator panel.
func (w *Tab) webSideItems() (heads, links []sideItem) {
	ws := &w.web
	if ws.away != nil {
		return ws.side[0], ws.side[1]
	}
	if ws.page == nil || ws.page.Doc == nil {
		return nil, nil
	}
	defer func() { ws.side = [2][]sideItem{heads, links} }()
	rawHeads, rawLinks := ws.page.Outline()
	for i, h := range rawHeads {
		if i >= 60 {
			break
		}
		node := h.Node
		heads = append(heads, sideItem{
			label: strings.Repeat("  ", max(0, h.Level-1)) + h.Text,
			key:   fmt.Sprintf("wh:%d", i),
			act: func() {
				if y, ok := ws.page.ScrollYForNode(node); ok {
					w.scrollWebBy(y - ws.scrollY)
				}
			},
		})
	}
	seenLinks := map[string]bool{}
	for _, l := range rawLinks {
		if len(links) >= 80 {
			break
		}
		if l.Href == "" || strings.HasPrefix(l.Href, "#") {
			continue
		}
		resolved := normalizeWebNav(ws.page, l.Href)
		if seenLinks[resolved] {
			continue
		}
		seenLinks[resolved] = true
		label := l.Text
		if label == "" {
			label = resolved
		}
		links = append(links, sideItem{
			label: label,
			key:   "wl:" + resolved,
			act:   func() { w.navigate(resolved, true) },
		})
	}
	return heads, links
}

// isYouTubeCardURL reports whether raw points to a YouTube watch/short/youtu.be video.
func isYouTubeCardURL(raw string) bool {
	if youtube.IsYouTubeVideoURL(raw) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.Contains(lower, "/watch?v=") || strings.Contains(lower, "youtu.be/")
}

// looksLikeDirectVideoURL reports whether raw has a common video file extension.
func looksLikeDirectVideoURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(pathpkg.Ext(u.Path)) {
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv":
		return true
	}
	return false
}

// takesText reports whether what is typed goes to n: a text field, or the one
// that has the focus in a frame.
func takesText(n *dom.Node) bool {
	return isTextInput(n) || n != nil && n.Tag == "iframe" || content.TakesText(n)
}
