// Package content loads a page and turns it into pixels: fetch, DOM, CSS,
// WebAssembly canvases, layout, and paint. It is the milestone's content/
// layer (Chromium's content embedding without a browser UI).
package content

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/paint"
	"godeep/pkg/web/webrtc"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/ws"
	"godeep/pkg/web/raster"
	"godeep/pkg/settings"
	"godeep/pkg/web/js"
	"godeep/pkg/web/wasm"
)

// DefaultViewport is the layout width when none is configured.
const DefaultViewport = 800

// MediaTrackDesc describes a real hardware or host-provided media track.
type MediaTrackDesc struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	FrameRate  int    `json:"frameRate,omitempty"`
	SampleRate int    `json:"sampleRate,omitempty"`
}

// MediaProvider supplies real camera/microphone capture (e.g. Apple ISP/AOP on
// bare metal or host OS capture over hostipc). Nil means no capture hardware.
type MediaProvider interface {
	EnumerateDevices() []MediaTrackDesc
	GetUserMedia(video, audio bool, width, height, fps int) ([]MediaTrackDesc, error)
	StopTrack(id string)
	SetTrackEnabled(id string, enabled bool)
	LatestVideo(id string) image.Image
	SetOnVideo(id string, cb func(image.Image))
}

// Options controls one render or page load.
type Options struct {
	ViewportWidth       float64
	ViewportHeight      float64
	Fetcher             *fetch.Fetcher
	Store               *settings.Store                                   // optional persistent profile store for origin localStorage
	SessionStorage      map[string]map[string]string                      // optional tab-scoped sessionStorage (origin -> key -> value)
	Broadcast           *BroadcastBus                                     // optional session-wide same-origin BroadcastChannel bus
	OnWindowOpen        func(url, target, features string) *PopupHandle   // optional popup opener callback for window.open()
	OpenerPostMessage   func(dataJSON, targetOrigin string)               // optional popup -> opener postMessage callback
	OnWindowClose       func()                                            // optional callback invoked on window.close()
	Media               MediaProvider                                     // optional real camera/mic provider
	BindWebRTC          func(ctx context.Context, mgr *webrtc.Manager, pcID string) error // optional live hardware WebRTC MediaBridge binder
	NoJS                bool                                              // disable JavaScript execution
	Settle              time.Duration                                     // virtual clock settle duration after load
	SkipExternalScripts bool                                              // run inline scripts without fetching external src
	WallClock           bool                                              // use real wall clock for performance.now() instead of virtual clock
	DarkMode            bool                                              // evaluate prefers-color-scheme: dark for CSS @media and window.matchMedia
	ParentPostMessage   func(dataJSON, targetOrigin string)               // optional cross-frame postMessage callback for iframe sub-realms
	IframeDepth         int                                               // nesting guard for sub-frame loading
}

// Result is a rasterized page.
type Result struct {
	Image    *image.NRGBA
	URL      string
	Warnings []string
}

// Page is a loaded document: its DOM, the computed styles of every element,
// decoded images/canvases, and optional live JavaScript runtime.
type Page struct {
	URL        string // after redirects
	Doc        *dom.Node
	Base       *url.URL
	Styles     map[*dom.Node]*css.Style
	Replaced   map[*dom.Node]image.Image
	Title      string
	Warnings   []string
	Runtime       *js.Runtime
	JSDOM         *js.DOM
	Console       []ConsoleEntry
	Network       []NetworkEntry
	JSErrors      []error
	ScriptsRun    int
	PendingNav        string
	PendingNavReplace bool
	PendingPost       *FormSubmission
	PendingReload     bool
	URLDirty          bool
	DevToolsRev       uint64

	devtoolsMu          sync.Mutex
	fetchMu             sync.Mutex
	fetchCancels        map[int]context.CancelFunc
	wsMu                sync.Mutex
	wsConns             map[int]*ws.Conn
	popupsMu            sync.Mutex
	nextPopupID         int
	popups              map[int]*PopupHandle
	rtc                 *webrtc.Manager
	bindWebRTC          func(ctx context.Context, mgr *webrtc.Manager, pcID string) error
	media               MediaProvider
	nextConsoleID       int
	nextNetworkID       int
	fonts               *skia.Fonts
	sheets              []string
	ruleSet             *css.RuleSet
	sheetsDirty         bool
	fetcher             *fetch.Fetcher
	store               *settings.Store
	origin              string
	ctx                 context.Context
	cookies             map[string]string
	localStorage        map[string]string
	sessionStorage      map[string]map[string]string
	broadcast           *BroadcastBus
	onWindowOpen        func(url, target, features string) *PopupHandle
	openerPostMessage   func(dataJSON, targetOrigin string)
	onWindowClose       func()
	stylesDirty         bool
	dirtyStyleNodes     []*dom.Node
	boxDirty            bool
	frameDirty          bool
	svgCache            map[*dom.Node]string
	lastBox             *layout.Box
	lastWidth           float64
	lastFocused         *dom.Node
	viewportW           float64
	viewportH           float64
	scrollX             float64
	scrollY             float64
	skipExternalScripts bool
	wallClock           bool
	darkMode            bool
	darkModeSet         bool
	esmLoaded           map[string]bool
	esmBase             string
	importMap           map[string]string
	parentPostMessage   func(dataJSON, targetOrigin string)
	iframeDepth         int
}

// Render loads raw (an http(s) URL, a file URL, or a filesystem path) and
// returns a PNG-ready image.
func Render(ctx context.Context, raw string, opt Options) (*Result, error) {
	p, err := LoadWithOptions(ctx, raw, opt)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	width := opt.ViewportWidth
	if width <= 0 {
		width = DefaultViewport
	}
	return &Result{URL: p.URL, Warnings: p.Warnings, Image: paint.Paint(p.Layout(width), width)}, nil
}

// Layout lays the page out at the given viewport width.
func (p *Page) Layout(width float64) *layout.Box {
	return p.LayoutFocused(width, nil)
}

// LayoutFocused lays the page out with optional focused form element for caret/focus ring.
func (p *Page) LayoutFocused(width float64, focused *dom.Node) *layout.Box {
	p.FlushCanvases()
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	return layout.LayoutWithFocus(p.Doc, p.Styles, p.Replaced, p.fonts, width, focused)
}

// Load fetches raw and everything the page needs to be laid out: style
// sheets, images, scripts, and WebAssembly canvases. f may be nil.
func Load(ctx context.Context, raw string, f *fetch.Fetcher) (*Page, error) {
	return LoadWithOptions(ctx, raw, Options{Fetcher: f})
}

// LoadWithOptions fetches raw and loads it with opt.
func LoadWithOptions(ctx context.Context, raw string, opt Options) (*Page, error) {
	abs, err := NormalizeURL(raw)
	if err != nil {
		return nil, err
	}
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	start := time.Now()
	res, err := f.Get(ctx, abs)
	dur := time.Since(start)
	var se *fetch.StatusError
	if err != nil && !(errors.As(err, &se) && res != nil && len(res.Body) > 0) {
		return nil, err // an HTTP error with a body shows the server's page, like a browser
	}
	if res.URL != "" {
		abs = res.URL
	}
	opt.Fetcher = f
	page, loadErr := LoadHTMLWithOptions(ctx, abs, string(res.Body), opt)
	if page != nil {
		status := res.StatusCode
		if status == 0 {
			status = 200
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		docEntry := NetworkEntry{
			Kind:       "document",
			Method:     "GET",
			URL:        abs,
			Status:     status,
			DurationMS: dur.Milliseconds(),
			Bytes:      len(res.Body),
			Error:      errMsg,
			ResBody:    previewText(string(res.Body), 2048),
		}
		page.PrependNetwork(docEntry)
	}
	return page, loadErr
}

// LoadHTML builds a Page from markup already in hand, as if it had been
// fetched from pageURL (which resolves its links and subresources).
func LoadHTML(ctx context.Context, pageURL, markup string, f *fetch.Fetcher) (*Page, error) {
	return LoadHTMLWithOptions(ctx, pageURL, markup, Options{Fetcher: f})
}

// LoadHTMLWithOptions builds a Page from markup with opt.
func LoadHTMLWithOptions(ctx context.Context, pageURL, markup string, opt Options) (*Page, error) {
	abs := pageURL
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	u, err := url.Parse(abs)
	if err != nil {
		return nil, err
	}
	var doc *dom.Node
	if opt.NoJS {
		doc, err = dom.ParseNoScript(markup)
	} else {
		doc, err = dom.ParseString(markup)
	}
	if err != nil {
		return nil, fmt.Errorf("content: parse: %w", err)
	}
	base := u
	if b := doc.First("base"); b != nil {
		if href := strings.TrimSpace(b.Get("href")); href != "" {
			if bu, err := url.Parse(href); err == nil {
				base = u.ResolveReference(bu)
			}
		}
	}

	vw := opt.ViewportWidth
	if vw <= 0 {
		vw = DefaultViewport
	}
	vh := opt.ViewportHeight
	if vh <= 0 {
		vh = 600
	}
	origin := ""
	if base != nil && (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" {
		origin = base.Scheme + "://" + base.Host
	}
	out := &Page{
		URL:                 abs,
		Doc:                 doc,
		Base:                base,
		Replaced:            map[*dom.Node]image.Image{},
		fonts:               skia.NewFonts(),
		fetcher:             f,
		store:               opt.Store,
		sessionStorage:      opt.SessionStorage,
		broadcast:           opt.Broadcast,
		onWindowOpen:        opt.OnWindowOpen,
		openerPostMessage:   opt.OpenerPostMessage,
		onWindowClose:       opt.OnWindowClose,
		bindWebRTC:          opt.BindWebRTC,
		media:               opt.Media,
		origin:              origin,
		ctx:                 ctx,
		viewportW:           vw,
		viewportH:           vh,
		skipExternalScripts: opt.SkipExternalScripts,
		wallClock:           opt.WallClock,
		darkMode:            opt.DarkMode,
		darkModeSet:         opt.DarkMode,
		parentPostMessage:   opt.ParentPostMessage,
		iframeDepth:         opt.IframeDepth,
	}
	if t := doc.First("title"); t != nil {
		out.Title = strings.Join(strings.Fields(t.TextContent()), " ")
	}
	type sheetItem struct {
		inline string
		href   string
		media  string
	}
	type imgItem struct {
		node *dom.Node
		src  string
	}
	var sheetItems []sheetItem
	var imgItems []imgItem
	var wasmNodes []*dom.Node
	replaced := out.Replaced

	var walk func(*dom.Node)
	walk = func(n *dom.Node) {
		if n == nil || ctx.Err() != nil {
			return
		}
		switch n.Tag {
		case "style":
			sheetItems = append(sheetItems, sheetItem{inline: n.TextContent(), media: strings.TrimSpace(n.Get("media"))})
		case "link":
			if hasWord(n.Get("rel"), "stylesheet") && n.Get("href") != "" {
				sheetItems = append(sheetItems, sheetItem{href: n.Get("href"), media: strings.TrimSpace(n.Get("media"))})
			}
		case "img":
			if src := n.Get("src"); src != "" {
				imgItems = append(imgItems, imgItem{node: n, src: src})
			}
		case "script":
			if strings.EqualFold(n.Get("type"), "application/wasm") {
				wasmNodes = append(wasmNodes, n)
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Fetch external stylesheets and images concurrently with a bounded worker pool
	// while preserving document order for sheets and warnings.
	const maxWorkers = 12
	type fetchJob struct {
		isSheet bool
		idx     int
		ref     string
	}
	var jobs []fetchJob
	sheetTexts := make([]string, len(sheetItems))
	sheetWarns := make([]string, len(sheetItems))
	for i, it := range sheetItems {
		if it.href == "" {
			sheetTexts[i] = it.inline
		} else {
			jobs = append(jobs, fetchJob{isSheet: true, idx: i, ref: it.href})
		}
	}

	// Deduplicate identical image src URLs so repeated images fetch & decode once.
	type uniqueImg struct {
		src   string
		nodes []*dom.Node
		img   image.Image
		warn  string
	}
	imgBySrc := map[string]int{}
	var uniqImgs []uniqueImg
	for _, it := range imgItems {
		if idx, ok := imgBySrc[it.src]; ok {
			uniqImgs[idx].nodes = append(uniqImgs[idx].nodes, it.node)
		} else {
			idx = len(uniqImgs)
			imgBySrc[it.src] = idx
			uniqImgs = append(uniqImgs, uniqueImg{src: it.src, nodes: []*dom.Node{it.node}})
			jobs = append(jobs, fetchJob{isSheet: false, idx: idx, ref: it.src})
		}
	}

	if len(jobs) > 0 {
		workers := maxWorkers
		if len(jobs) < workers {
			workers = len(jobs)
		}
		ch := make(chan fetchJob, len(jobs))
		for _, j := range jobs {
			ch <- j
		}
		close(ch)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for j := range ch {
					if ctx.Err() != nil {
						return
					}
					b, err := readRef(ctx, base, j.ref, f)
					if j.isSheet {
						if err != nil {
							sheetWarns[j.idx] = err.Error()
						} else {
							sheetTexts[j.idx] = string(b)
						}
						continue
					}
					if err != nil {
						uniqImgs[j.idx].warn = err.Error()
						continue
					}
					img, _, err := skia.Decode(b)
					if err != nil {
						uniqImgs[j.idx].warn = fmt.Sprintf("image %s: %v", j.ref, err)
						continue
					}
					uniqImgs[j.idx].img = img
				}
			}()
		}
		wg.Wait()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var sheets []string
	for i := range sheetItems {
		if sheetWarns[i] != "" {
			out.Warnings = append(out.Warnings, sheetWarns[i])
		} else if sheetTexts[i] != "" {
			txt := sheetTexts[i]
			if mq := sheetItems[i].media; mq != "" && !strings.EqualFold(mq, "all") {
				txt = "@media " + mq + " { " + txt + " }"
			}
			sheets = append(sheets, txt)
		}
	}
	for i := range uniqImgs {
		if uniqImgs[i].warn != "" {
			out.Warnings = append(out.Warnings, uniqImgs[i].warn)
		} else if uniqImgs[i].img != nil {
			for _, node := range uniqImgs[i].nodes {
				replaced[node] = uniqImgs[i].img
			}
		}
	}
	for _, wn := range wasmNodes {
		if err := runWasm(ctx, doc, wn, base, f, replaced); err != nil {
			return nil, err
		}
	}

	out.sheets = sheets
	out.RefreshStyles()
	out.loadBackgroundImages(ctx, base, f)

	if !opt.NoJS && hasExecutableScripts(doc) {
		if err := out.runDocumentScripts(ctx, opt.Settle); err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("js: %v", err))
		}
		if t := doc.First("title"); t != nil {
			out.Title = strings.Join(strings.Fields(t.TextContent()), " ")
		}
	}
	return out, nil
}

// loadBackgroundImages fetches and decodes unique CSS background-image: url(...)
// assets referenced by computed styles and attaches them to p.Replaced for
// non-replaced elements.
func (p *Page) loadBackgroundImages(ctx context.Context, base *url.URL, f *fetch.Fetcher) {
	if p == nil || len(p.Styles) == 0 || ctx.Err() != nil {
		return
	}
	byURL := map[string][]*dom.Node{}
	var urls []string
	for n, st := range p.Styles {
		if n == nil || st == nil || st.BackgroundImage == "" {
			continue
		}
		if n.Tag == "img" || n.Tag == "canvas" || n.Tag == "video" {
			continue
		}
		if _, exists := p.Replaced[n]; exists {
			continue
		}
		ref := st.BackgroundImage
		if _, seen := byURL[ref]; !seen {
			urls = append(urls, ref)
		}
		byURL[ref] = append(byURL[ref], n)
	}
	for _, ref := range urls {
		if ctx.Err() != nil {
			return
		}
		b, err := readRef(ctx, base, ref, f)
		if err != nil {
			continue
		}
		img, _, err := skia.Decode(b)
		if err != nil || img == nil {
			continue
		}
		for _, n := range byURL[ref] {
			p.Replaced[n] = img
		}
	}
}

// Resolve makes ref absolute against the page's base URL. An http(s) page
// may not reach file: URLs.
func (p *Page) Resolve(ref string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	abs := p.Base.ResolveReference(u)
	if abs.Scheme == "file" && (p.Base.Scheme == "http" || p.Base.Scheme == "https") {
		return "", fmt.Errorf("blocked file URL from %s", p.Base.Scheme)
	}
	return abs.String(), nil
}

func runWasm(ctx context.Context, doc, script *dom.Node, base *url.URL, f *fetch.Fetcher, replaced map[*dom.Node]image.Image) error {
	src := strings.TrimSpace(script.Get("src"))
	if src == "" {
		return fmt.Errorf("wasm: script has no src")
	}
	b, err := readRef(ctx, base, src, f)
	if err != nil {
		return fmt.Errorf("wasm: %w", err)
	}
	id := script.Get("data-canvas")
	var canvas *dom.Node
	if id != "" {
		canvas = doc.ByID(id)
	}
	if canvas == nil {
		canvas = doc.First("canvas")
	}
	if canvas == nil {
		return fmt.Errorf("wasm: no canvas for %s", src)
	}
	w, h := canvasPixels(canvas)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if err := wasm.Run(ctx, b, img); err != nil {
		return err
	}
	replaced[canvas] = img
	return nil
}

func canvasPixels(n *dom.Node) (int, int) {
	w, h := 300, 150
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("width"))); err == nil && v > 0 {
		w = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(n.Get("height"))); err == nil && v > 0 {
		h = v
	}
	return w, h
}

func readRef(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher) ([]byte, error) {
	if strings.HasPrefix(ref, "data:") {
		return decodeData(ref)
	}
	u, err := url.Parse(ref)
	if err != nil {
		return nil, err
	}
	abs := base.ResolveReference(u)
	if abs.Scheme == "file" && (base.Scheme == "http" || base.Scheme == "https") {
		return nil, fmt.Errorf("blocked file URL from %s", base.Scheme)
	}
	res, err := f.Get(ctx, abs.String())
	if err != nil {
		if res != nil && len(res.Body) > 0 {
			return nil, err
		}
		return nil, err
	}
	return res.Body, nil
}

func decodeData(s string) ([]byte, error) {
	rest := strings.TrimPrefix(s, "data:")
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return nil, fmt.Errorf("bad data url")
	}
	meta, data := rest[:comma], rest[comma+1:]
	if strings.Contains(strings.ToLower(meta), ";base64") {
		return base64.StdEncoding.DecodeString(data)
	}
	un, err := url.PathUnescape(data)
	if err != nil {
		return nil, err
	}
	return []byte(un), nil
}

func hasWord(s, word string) bool {
	for _, p := range strings.Fields(s) {
		if strings.EqualFold(p, word) {
			return true
		}
	}
	return false
}

// NormalizeURL accepts an absolute URL or a filesystem path.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty url")
	}
	if strings.Contains(raw, "://") {
		return raw, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err == nil && !st.IsDir() {
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
		return u.String(), nil
	}
	if !strings.ContainsAny(raw, "/\\") && strings.Contains(raw, ".") {
		return "https://" + raw, nil
	}
	return "", fmt.Errorf("not a url or file: %s", raw)
}
