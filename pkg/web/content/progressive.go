package content

// Progressive loading: bounded parallel subresource fetches with per-asset
// timeouts, and (with Options.AsyncImages) images that stream onto an already
// painted page.
//
// Ownership: a Page is owned by one goroutine (GoFar's UI goroutine, or the
// caller of LoadHTMLWithOptions). Background image workers never touch the
// Page's DOM, styles, Replaced map or layout. They decode into a queue guarded
// by asyncImages.mu, and the owner attaches the queued images the next time it
// calls ConsumeDOMChanged, Tick, LayoutBox or Layout (ApplyAsyncImages). That
// keeps the page race-free without locking every layout and JS path.

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	skia "godeep/pkg/web/raster"
)

const (
	// Workers for parallel stylesheet, script and image fetches.
	assetWorkers = 12
	// Decoded image LRU cache bounds (shared across navigations).
	imgCacheMaxEntries = 256
	imgCacheMaxBytes   = 48 << 20 // 48 MiB pixel budget
	// Per-asset fetch timeouts.
	sheetTimeout  = 4 * time.Second
	scriptTimeout = 4 * time.Second
	imageTimeout  = 5 * time.Second
	// scriptBudget bounds all external script fetches of one document, so a
	// dead tracker CDN never stalls the page.
	scriptBudget = 5 * time.Second
	// updateDebounce coalesces OnUpdate calls while images stream in.
	updateDebounce = 60 * time.Millisecond
	// imageAcceptHeader matches Chromium's Accept header for image subresources.
	imageAcceptHeader = "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8"
)

// spawnFunc starts fn on a goroutine accounted to the caller (Options.Spawn).
type spawnFunc func(func(context.Context))

// spawner returns opt.Spawn, or a plain goroutine for library callers (tools,
// tests) that have no Proc to account it to.
func spawner(s func(func(context.Context))) spawnFunc {
	if s != nil {
		return s
	}
	return func(fn func(context.Context)) { go fn(context.Background()) }
}

// runPool calls fn(ctx, i) for every i in [0, n) on at most workers
// goroutines started with spawn, and returns when every call has returned.
func runPool(ctx context.Context, spawn spawnFunc, workers, n int, fn func(ctx context.Context, i int)) {
	if n <= 0 {
		return
	}
	if workers > n {
		workers = n
	}
	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		spawn(func(context.Context) {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					continue // drain: every job is accounted for
				}
				fn(ctx, i)
			}
		})
	}
	wg.Wait()
}

// readRefTimeout is readRef bounded by d.
func readRefTimeout(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher, d time.Duration) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return readRef(c, base, ref, f)
}

// decodedImageEntry is one entry in decodedImageCache.
type decodedImageEntry struct {
	key   string
	img   image.Image
	bytes int64
}

// decodedImageCache is a thread-safe, bounded LRU cache of decoded images
// keyed by resolved absolute URL.
type decodedImageCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	bytes      int64
	ll         *list.List
	entries    map[string]*list.Element
}

func newDecodedImageCache(maxEntries int, maxBytes int64) *decodedImageCache {
	return &decodedImageCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		entries:    make(map[string]*list.Element),
	}
}

func (c *decodedImageCache) get(key string) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*decodedImageEntry).img, true
	}
	return nil, false
}

func (c *decodedImageCache) put(key string, img image.Image) {
	sz := imagePixelBytes(img)
	if sz <= 0 || sz > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		ent := elem.Value.(*decodedImageEntry)
		c.bytes += sz - ent.bytes
		ent.img = img
		ent.bytes = sz
		c.ll.MoveToFront(elem)
	} else {
		elem := c.ll.PushFront(&decodedImageEntry{key: key, img: img, bytes: sz})
		c.entries[key] = elem
		c.bytes += sz
	}
	for c.ll.Len() > c.maxEntries || c.bytes > c.maxBytes {
		back := c.ll.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*decodedImageEntry)
		c.ll.Remove(back)
		delete(c.entries, ent.key)
		c.bytes -= ent.bytes
	}
}

func (c *decodedImageCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.entries = make(map[string]*list.Element)
	c.bytes = 0
}

func imagePixelBytes(img image.Image) int64 {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	pixels := int64(b.Dx()) * int64(b.Dy())
	if pixels <= 0 {
		return 0
	}
	switch skia.Raw(img).(type) {
	case *image.NRGBA, *image.RGBA:
		return pixels * 4
	case *image.NRGBA64, *image.RGBA64:
		return pixels * 8
	case *image.Gray, *image.Alpha, *image.Paletted:
		return pixels
	case *image.YCbCr:
		return pixels * 3 / 2
	default:
		return pixels * 4
	}
}

func resolveImageCacheKey(base *url.URL, ref string) string {
	if strings.HasPrefix(ref, "data:") {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	abs := u
	if base != nil {
		abs = base.ResolveReference(u)
	}
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return ""
	}
	return abs.String()
}

var defaultImageCache = newDecodedImageCache(imgCacheMaxEntries, imgCacheMaxBytes)

// fetchImage fetches and decodes one image within imageTimeout, returning a
// cached decoded image immediately when the resolved URL is already in the LRU.
func fetchImage(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher) (image.Image, error) {
	cacheKey := resolveImageCacheKey(base, ref)
	if cacheKey != "" {
		if img, ok := defaultImageCache.get(cacheKey); ok {
			return img, nil
		}
	}
	b, err := readRefTimeout(ctx, base, ref, f, imageTimeout)
	if err != nil {
		return nil, err
	}
	img, _, err := skia.Decode(b)
	if err != nil {
		return nil, fmt.Errorf("image %s: %v", ref, err)
	}
	if img == nil {
		return nil, fmt.Errorf("image %s: empty", ref)
	}
	img = skia.NewPicture(img)
	if cacheKey != "" {
		defaultImageCache.put(cacheKey, img)
	}
	return img, nil
}

// fetchImageJob fetches and decodes one image job through the page's
// subresource fetcher (honoring Referrer-Policy, stylesheet Referer, CORS
// Origin for mask-image / crossorigin, and logging to p.Network).
func (p *Page) fetchImageJob(ctx context.Context, j *imageJob) (image.Image, error) {
	if j == nil {
		return nil, fmt.Errorf("image: nil job")
	}
	if strings.HasPrefix(j.ref, "data:") {
		b, err := decodeData(j.ref)
		if err != nil {
			return nil, err
		}
		img, _, err := skia.Decode(b)
		if err != nil {
			return nil, fmt.Errorf("image %s: %v", j.ref, err)
		}
		if img == nil {
			return nil, fmt.Errorf("image %s: empty", j.ref)
		}
		img = skia.NewPicture(img)
		p.setReadable(img)
		return img, nil
	}
	base := j.from.doc.base
	cacheKey := resolveImageCacheKey(base, j.ref)
	// Which pictures scripts may read (from a canvas) goes by how each was
	// loaded, so one loaded with CORS is another picture than one without.
	own := false
	if u, err := url.Parse(cacheKey); err == nil && cacheKey != "" {
		own = fetch.SameOrigin(base, u)
	}
	cors := false
	if j.from.cors && !own && cacheKey != "" {
		cors = true
		cacheKey = "cors " + p.origin + " " + j.from.crossorigin + " " + cacheKey
	}
	if cacheKey != "" {
		if img, ok := defaultImageCache.get(cacheKey); ok {
			if own || cors {
				p.setReadable(img)
			}
			return img, nil
		}
	}
	start := time.Now()
	b, meta, err := p.fetchSubresourceWithMeta(ctx, j.ref, "image", j.from, imageAcceptHeader, imageTimeout, j.referrer, j.referrerPolicy, j.mask)
	dur := time.Since(start)
	if meta.URL != "" && (strings.HasPrefix(meta.URL, "http://") || strings.HasPrefix(meta.URL, "https://")) {
		entry := NetworkEntry{
			Kind:       "image",
			Method:     http.MethodGet,
			URL:        meta.URL,
			Status:     meta.Status,
			DurationMS: dur.Milliseconds(),
			Bytes:      len(b),
			Referer:    meta.Referer,
			Origin:     meta.Origin,
		}
		if err != nil {
			entry.Error = err.Error()
			var se *fetch.StatusError
			if errors.As(err, &se) && se.Status != 0 {
				entry.Status = se.Status
			}
		}
		p.AddNetwork(entry)
	}
	if err != nil {
		return nil, err
	}
	img, _, err := skia.Decode(b)
	if err != nil {
		return nil, fmt.Errorf("image %s: %v", j.ref, err)
	}
	if img == nil {
		return nil, fmt.Errorf("image %s: empty", j.ref)
	}
	img = skia.NewPicture(img)
	if meta.Readable {
		p.setReadable(img)
	} else if own || cors {
		return img, nil // sent on to another origin: not one for the cache
	}
	if cacheKey != "" {
		defaultImageCache.put(cacheKey, img)
	}
	return img, nil
}

// imageJob is one unique image URL and the nodes/styles that show it.
type imageJob struct {
	ref            string
	from           fetchFrom
	nodes          []*dom.Node // for the page's goroutine only
	bgStyles       []*css.Style
	maskStyles     []*css.Style
	bg             bool   // CSS background-image or mask-image (else <img src> / preload)
	mask           bool   // CSS mask-image (fetches in CORS mode with Origin)
	preload        bool   // <link rel="preload" as="image">
	referrer       string // originating stylesheet URL for CSS url(...)
	referrerPolicy string // originating stylesheet's Referrer-Policy header
	img            image.Image
	warn           string
}

// backgroundImageJobs lists the unique CSS background-image and mask-image URLs
// of elements (including ::before/::after pseudo-elements) in a stable document order.
func (p *Page) backgroundImageJobs() []*imageJob {
	if p == nil || len(p.Styles) == 0 || p.Doc == nil {
		return nil
	}
	from := p.from(nil)
	byURL := map[string]*imageJob{}
	var jobs []*imageJob
	addJob := func(ref string) *imageJob {
		j := byURL[ref]
		if j == nil {
			j = &imageJob{ref: ref, bg: true, from: from}
			if p.cssReferrers != nil {
				if sr, ok := p.cssReferrers[ref]; ok {
					j.referrer = sr.url
					j.referrerPolicy = sr.policy
				} else if p.Base != nil {
					if u, err := url.Parse(strings.TrimSpace(ref)); err == nil {
						if sr, ok := p.cssReferrers[p.Base.ResolveReference(u).String()]; ok {
							j.referrer = sr.url
							j.referrerPolicy = sr.policy
						}
					}
				}
			}
			byURL[ref] = j
			jobs = append(jobs, j)
		}
		return j
	}
	addStyle := func(n *dom.Node, st *css.Style, isElem bool) {
		if st == nil {
			return
		}
		if st.BackgroundImage != "" {
			if !isElem || (n.Tag != "img" && n.Tag != "canvas" && n.Tag != "video") {
				j := addJob(st.BackgroundImage)
				j.bgStyles = append(j.bgStyles, st)
				if isElem {
					if _, exists := p.Replaced[n]; !exists {
						j.nodes = append(j.nodes, n)
					}
				}
			}
		}
		if st.MaskImage != "" {
			j := addJob(st.MaskImage)
			j.mask = true
			j.maskStyles = append(j.maskStyles, st)
		}
	}
	var visit func(n *dom.Node)
	visit = func(n *dom.Node) {
		if n.ShadowRoot != nil {
			n.ShadowRoot.Walk(visit)
		}
		st := p.Styles[n]
		if st == nil {
			return
		}
		addStyle(n, st, true)
		addStyle(n, st.Before, false)
		addStyle(n, st.After, false)
	}
	p.Doc.Walk(visit)
	return jobs
}

// unfetchedBackgroundImageJobs returns background/mask image jobs that have not
// already been attempted on this Page (e.g. rules activated by JS class toggles
// or dynamically injected stylesheets).
func (p *Page) unfetchedBackgroundImageJobs() []*imageJob {
	all := p.backgroundImageJobs()
	if len(all) == 0 {
		return nil
	}
	var pending []*imageJob
	for _, j := range all {
		if p.attemptedImages != nil && p.attemptedImages[j.ref] {
			continue
		}
		pending = append(pending, j)
	}
	return pending
}

// fetchImagesSync fetches jobs in parallel and attaches them before returning.
func (p *Page) fetchImagesSync(ctx context.Context, jobs []*imageJob) {
	if len(jobs) == 0 {
		return
	}
	if p.attemptedImages == nil {
		p.attemptedImages = map[string]bool{}
	}
	for _, j := range jobs {
		p.attemptedImages[j.ref] = true
	}
	runPool(ctx, p.spawn, assetWorkers, len(jobs), func(ctx context.Context, i int) {
		img, err := p.fetchImageJob(ctx, jobs[i])
		if err != nil {
			jobs[i].warn = err.Error()
			return
		}
		jobs[i].img = img
	})
	for _, j := range jobs {
		switch {
		case j.img != nil:
			if j.bg {
				if p.urlImages == nil {
					p.urlImages = map[string]image.Image{}
				}
				p.urlImages[j.ref] = j.img
			}
			for _, n := range j.nodes {
				p.Replaced[n] = j.img
			}
			for _, st := range j.bgStyles {
				st.BGImg = j.img
			}
			for _, st := range j.maskStyles {
				st.MaskImg = j.img
			}
		case j.warn != "" && !j.bg && !j.preload:
			p.Warnings = append(p.Warnings, j.warn)
		}
	}
}

// attachStyleImages populates st.BGImg and st.MaskImg on computed styles from
// p.urlImages (and decodes inline data: URIs synchronously if not yet cached)
// so CSS background-image and mask-image survive JS-triggered restyles.
func (p *Page) attachStyleImages(changed []*css.Style) {
	resolve := func(ref string) image.Image {
		if ref == "" {
			return nil
		}
		if p.urlImages != nil {
			if img, ok := p.urlImages[ref]; ok {
				return img
			}
		}
		if strings.HasPrefix(ref, "data:") {
			img, err := fetchImage(context.Background(), p.Base, ref, nil)
			if p.urlImages == nil {
				p.urlImages = map[string]image.Image{}
			}
			if err == nil && img != nil {
				p.urlImages[ref] = img
				return img
			}
			p.urlImages[ref] = nil
		}
		return nil
	}
	attach := func(st *css.Style) {
		if st == nil {
			return
		}
		if st.BackgroundImage != "" && st.BGImg == nil {
			st.BGImg = resolve(st.BackgroundImage)
		}
		if st.MaskImage != "" && st.MaskImg == nil {
			st.MaskImg = resolve(st.MaskImage)
		}
	}
	for _, st := range changed {
		attach(st)
		if st != nil {
			attach(st.Before)
			attach(st.After)
		}
	}
}

// loadStyleImages downloads the background and mask images that styles
// computed after the page loaded brought in (a class toggled, an element
// added). LoadHTMLWithOptions fetches the ones before that.
func (p *Page) loadStyleImages(changed []*css.Style) {
	if p.async == nil || p.attemptedImages == nil || p.Runtime == nil {
		return
	}
	add := func(ref string, mask bool) {
		if ref == "" || p.attemptedImages[ref] || strings.HasPrefix(ref, "data:") {
			return
		}
		p.attemptedImages[ref] = true
		j := &imageJob{ref: ref, bg: true, mask: mask, from: p.from(nil)}
		if sr, ok := p.cssReferrers[ref]; ok {
			j.referrer, j.referrerPolicy = sr.url, sr.policy
		}
		p.downloadImage(j, func(img image.Image) {
			if img == nil {
				return
			}
			if p.urlImages == nil {
				p.urlImages = map[string]image.Image{}
			}
			p.urlImages[ref] = img
			seen := map[*css.Style]bool{}
			var attach []*css.Style
			for _, st := range p.Styles {
				if !seen[st] {
					seen[st] = true
					attach = append(attach, st)
				}
			}
			p.attachStyleImages(attach)
			p.boxDirty, p.frameDirty = true, true
		})
	}
	for _, st := range changed {
		for _, s := range []*css.Style{st, st.Before, st.After} {
			if s != nil {
				add(s.BackgroundImage, false)
				add(s.MaskImage, true)
			}
		}
	}
}

// loadScriptImage starts the download of the src that a script gave to img
// n, and fires load or error when it ends. The script goes on meanwhile, as
// in any browser.
func (p *Page) loadScriptImage(n *dom.Node, id int) {
	src := p.choosePicture(n)
	if src == "" || p.fetcher == nil || p.Runtime == nil {
		return
	}
	p.downloadImage(&imageJob{ref: src, from: p.from(n)}, func(img image.Image) {
		if p.imageSrc(n) != src {
			return // changed again: that download reports
		}
		if img != nil {
			if p.picture(n) != img {
				p.Replaced[n] = img
				if n.Parent != nil {
					p.boxDirty, p.frameDirty = true, true
				}
			}
		}
		p.fireImageEvent(n, img != nil)
	})
}

// downloadImage fetches and decodes j in the background and calls done on the
// page's goroutine, with nil if it failed.
func (p *Page) downloadImage(j *imageJob, done func(image.Image)) {
	if p.imageSlots == nil {
		p.imageSlots = make(chan struct{}, assetWorkers)
	}
	rt, slots, ctx := p.Runtime, p.imageSlots, p.ctxOrBG()
	rt.Begin()
	p.spawn(func(context.Context) {
		var img image.Image
		var err error
		select {
		case slots <- struct{}{}:
			img, err = p.fetchImageJob(ctx, j)
			<-slots
		case <-ctx.Done():
		}
		rt.Post(func() {
			defer rt.Done()
			if err != nil {
				p.Warnings = append(p.Warnings, err.Error())
			}
			done(img)
		})
	})
}

// asyncImages is the state shared between a Page and its background image
// workers. Everything in it is guarded by mu.
type asyncImages struct {
	mu       sync.Mutex
	cancel   context.CancelFunc
	pending  []*imageJob // decoded, not yet attached by the owner
	total    int
	done     int
	finished bool
	warnings []string
}

// AsyncImageProgress reports how many background images have finished
// (decoded or failed) out of total, and whether the stream is over. A page
// loaded without Options.AsyncImages reports (0, 0, true). Safe from any
// goroutine.
func (p *Page) AsyncImageProgress() (done, total int, finished bool) {
	if p == nil || p.async == nil {
		return 0, 0, true
	}
	a := p.async
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.done, a.total, a.finished
}

// startAsyncImages fetches jobs on a bounded background pool. Decoded images
// are queued for the owner (ApplyAsyncImages); onUpdate is called, debounced,
// whenever new images are queued and once when the stream ends. Close or
// cancelling ctx stops the workers.
func (p *Page) startAsyncImages(ctx context.Context, jobs []*imageJob, onUpdate func()) {
	actx, cancel := context.WithCancel(ctx)
	a := &asyncImages{cancel: cancel, total: len(jobs)}
	p.async = a
	if len(jobs) == 0 {
		a.finished = true
		cancel()
		return
	}
	notify := make(chan struct{}, 1)
	poke := func() {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	spawn := p.spawn
	if p.attemptedImages == nil {
		p.attemptedImages = map[string]bool{}
	}
	for _, j := range jobs {
		p.attemptedImages[j.ref] = true
	}

	// The notifier calls onUpdate at most once per updateDebounce: the first
	// image shows at once, later ones are coalesced.
	if onUpdate != nil {
		spawn(func(sctx context.Context) {
			t := time.NewTimer(0)
			defer t.Stop()
			<-t.C
			for {
				select {
				case <-actx.Done():
					return
				case <-sctx.Done():
					return
				case _, ok := <-notify:
					if !ok || actx.Err() != nil {
						return
					}
					onUpdate()
					t.Reset(updateDebounce)
					select {
					case <-t.C:
					case <-actx.Done():
						return
					case <-sctx.Done():
						return
					}
				}
			}
		})
	}

	spawn(func(sctx context.Context) {
		stop := context.AfterFunc(sctx, cancel)
		defer stop()
		runPool(actx, spawn, assetWorkers, len(jobs), func(ctx context.Context, i int) {
			j := jobs[i]
			img, err := p.fetchImageJob(ctx, j)
			a.mu.Lock()
			if ctx.Err() == nil {
				a.done++
				if err != nil {
					if !j.bg && !j.preload {
						a.warnings = append(a.warnings, err.Error())
					}
				} else {
					j.img = img
					a.pending = append(a.pending, j)
				}
			}
			a.mu.Unlock()
			if err == nil {
				poke()
			}
			if ctx.Err() == nil {
				p.imageDone(j)
			}
		})
		a.mu.Lock()
		a.finished = true
		a.mu.Unlock()
		poke() // the final update, so the UI hides its progress bar
		close(notify)
	})
}

// ApplyAsyncImages attaches background images that finished since the last
// call and marks layout and paint dirty. It must be called by the Page's
// owner; ConsumeDOMChanged, Tick, LayoutBox and Layout call it. It reports
// whether anything changed.
func (p *Page) ApplyAsyncImages() bool {
	if p == nil {
		return false
	}
	fonts := p.applyWebFonts()
	if p.showBroken() {
		fonts = true
	}
	if p.async == nil {
		return fonts
	}
	a := p.async
	a.mu.Lock()
	pending := a.pending
	a.pending = nil
	warns := a.warnings
	a.warnings = nil
	a.mu.Unlock()
	if len(warns) > 0 {
		p.Warnings = append(p.Warnings, warns...)
	}
	changed := false
	for _, j := range pending {
		if j.bg && j.img != nil {
			if p.urlImages == nil {
				p.urlImages = map[string]image.Image{}
			}
			p.urlImages[j.ref] = j.img
		}
		for _, n := range j.nodes {
			if j.bg {
				if _, exists := p.Replaced[n]; exists {
					continue // JS or an <img> claimed it meanwhile
				}
			} else if n.Tag == "img" && p.imageSrc(n) != j.ref {
				continue // JS changed the src; js.go loads the new one
			}
			p.Replaced[n] = j.img
			changed = true
		}
		for _, st := range j.bgStyles {
			st.BGImg = j.img
			changed = true
		}
		for _, st := range j.maskStyles {
			st.MaskImg = j.img
			changed = true
		}
	}
	if changed {
		p.boxDirty = true
		p.frameDirty = true
		p.lastBox = nil
	}
	return changed || fonts
}

// stopAsyncImages cancels in-flight background image fetches.
func (p *Page) stopAsyncImages() {
	if p == nil || p.async == nil {
		return
	}
	p.async.cancel()
}

// scriptFetch is one external script being fetched ahead of execution.
type scriptFetch struct {
	done chan struct{}
	body []byte
	err  error
	dur  time.Duration
}

// prefetchExternalScripts walks p.Doc for executable scripts and starts
// prefetching their external src URLs in parallel, storing the in-flight map
// in p.scriptPrefetch so runDocumentScripts reuses it without a second waterfall.
func (p *Page) prefetchExternalScripts(ctx context.Context) context.CancelFunc {
	if p == nil || p.Doc == nil || p.skipExternalScripts {
		return nil
	}
	var scripts []*dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if isExecutableScript(n) {
			scripts = append(scripts, n)
		}
	})
	prefetched, cancel := p.prefetchScripts(ctx, scripts)
	p.scriptPrefetch = prefetched
	return cancel
}

// prefetchScripts starts fetching the external scripts of scripts in
// parallel (bounded pool, scriptTimeout each, scriptBudget in all). Execution
// still happens in document order: executeScriptNode waits for each one's
// done channel. The returned cancel ends the budget.
func (p *Page) prefetchScripts(ctx context.Context, scripts []*dom.Node) (map[*dom.Node]*scriptFetch, context.CancelFunc) {
	bctx, cancel := context.WithTimeout(ctx, scriptBudget)
	if p.skipExternalScripts {
		return nil, cancel
	}
	var froms []fetchFrom
	var refs []string
	var fetches []*scriptFetch
	out := map[*dom.Node]*scriptFetch{}
	for _, s := range scripts {
		src := strings.TrimSpace(s.Get("src"))
		if src == "" {
			continue
		}
		froms = append(froms, p.from(s))
		refs = append(refs, src)
		sf := &scriptFetch{done: make(chan struct{})}
		out[s], fetches = sf, append(fetches, sf)
	}
	if len(fetches) == 0 {
		return nil, cancel
	}
	spawn := p.spawn
	spawn(func(context.Context) {
		runPool(bctx, spawn, assetWorkers, len(fetches), func(ctx context.Context, i int) {
			sf := fetches[i]
			start := time.Now()
			sf.body, sf.err = p.fetchSubresource(ctx, refs[i], "script", froms[i], "*/*", scriptTimeout)
			sf.dur = time.Since(start)
			close(sf.done)
		})
		// Jobs skipped once the budget ran out still need an answer.
		for _, sf := range fetches {
			select {
			case <-sf.done:
			default:
				sf.err = fmt.Errorf("script fetch budget (%v) exceeded", scriptBudget)
				close(sf.done)
			}
		}
	})
	return out, cancel
}
