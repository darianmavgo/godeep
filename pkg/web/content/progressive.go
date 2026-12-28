package content

// Progressive loading: bounded parallel subresource fetches with per-asset
// timeouts, and (with Options.AsyncImages) images that stream onto an already
// painted page.
//
// Ownership: a Page is owned by one goroutine (Gomium's UI goroutine, or the
// caller of LoadHTMLWithOptions). Background image workers never touch the
// Page's DOM, styles, Replaced map or layout. They decode into a queue guarded
// by asyncImages.mu, and the owner attaches the queued images the next time it
// calls ConsumeDOMChanged, Tick, LayoutBox or Layout (ApplyAsyncImages). That
// keeps the page race-free without locking every layout and JS path.

import (
	"cmp"
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	skia "github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/trace"
)

const (
	// Pictures downloaded and decoded at a time.
	imageWorkers = 64
	// Decoded image LRU cache bounds (shared across navigations).
	imgCacheMaxEntries = 256
	imgCacheMaxBytes   = 48 << 20 // 48 MiB pixel budget
	// updateDebounce coalesces OnUpdate calls while images stream in.
	updateDebounce = 60 * time.Millisecond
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

// decodedImageEntry is one entry in decodedImageCache.
type decodedImageEntry struct {
	key   [sha256.Size]byte
	img   image.Image
	bytes int64
}

// decodedImageCache is a thread-safe, bounded LRU cache of decoded images
// keyed by the hash of the file: whether a page may have it, and whether the site has a
// newer one, is for the fetcher to say.
type decodedImageCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	bytes      int64
	ll         *list.List
	entries    map[[sha256.Size]byte]*list.Element
}

func newDecodedImageCache(maxEntries int, maxBytes int64) *decodedImageCache {
	return &decodedImageCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		entries:    make(map[[sha256.Size]byte]*list.Element),
	}
}

func (c *decodedImageCache) get(key [sha256.Size]byte) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*decodedImageEntry).img, true
	}
	return nil, false
}

func (c *decodedImageCache) put(key [sha256.Size]byte, img image.Image) {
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
	c.entries = make(map[[sha256.Size]byte]*list.Element)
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
	if m, ok := img.(*skia.Moving); ok {
		return m.Bytes()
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
		abs = fetch.Resolve(base, u)
	}
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return ""
	}
	return abs.String()
}

var defaultImageCache = newDecodedImageCache(imgCacheMaxEntries, imgCacheMaxBytes)

// decodeImage decodes the file b, which is known as ref, unless that has been done before.
// t records it. The same file is two pictures if a page may read the one (setReadable) and not the other.
func decodeImage(t *trace.Page, ref string, b []byte, readable bool) (img image.Image, key [sha256.Size]byte, err error) {
	if key = sha256.Sum256(b); readable {
		key[0]++
	}
	if img, ok := defaultImageCache.get(key); ok {
		return img, key, nil
	}
	if img, err = decodePicture(t, ref, b); err != nil {
		return nil, key, fmt.Errorf("image %s: %v", ref, err)
	}
	if img == nil {
		return nil, key, fmt.Errorf("image %s: empty", ref)
	}
	defaultImageCache.put(key, img)
	return img, key, nil
}

// fetchImageJob fetches and decodes one image job through the page's
// subresource fetcher (honoring Referrer-Policy, stylesheet Referer, CORS
// Origin for mask-image / crossorigin, and logging to p.Network).
func (p *Page) imagesBlocked() bool {
	if p.Base == nil || (p.Base.Scheme != "http" && p.Base.Scheme != "https") {
		return false
	}
	switch p.asks.told(Images) {
	case "denied":
		return true
	case "granted":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.images") == "block"
}

func (p *Page) fetchImageJob(ctx context.Context, j *imageJob) (image.Image, error) {
	if j == nil {
		return nil, fmt.Errorf("image: nil job")
	}
	if p.imagesBlocked() {
		return nil, fmt.Errorf("image %s: blocked by site setting", j.ref)
	}
	if strings.HasPrefix(j.ref, "data:") {
		if err := p.subresourceAllowed(j.from, "image", &url.URL{Scheme: "data"}, nil); err != nil {
			return nil, err
		}
		b, err := decodeData(j.ref)
		if err != nil {
			return nil, err
		}
		by := j.from.by
		if j.bg && j.from.doc.url != nil {
			by = askedBy(by, "image", cmp.Or(j.referrer, j.from.doc.url.String()))
		}
		if !j.told {
			p.tellData(ctx, j.ref, b, by, j.from.doc.url, "image", false)
		}
		if err := p.refuses(b); err != nil {
			return nil, err
		}
		img, err := decodePicture(p.trace, j.ref, b)
		if err != nil {
			return nil, fmt.Errorf("image %s: %v", j.ref, err)
		}
		if img == nil {
			return nil, fmt.Errorf("image %s: empty", j.ref)
		}
		img = p.ofPage(img)
		p.setReadable(img)
		return img, nil
	}
	if j.gone {
		return nil, fmt.Errorf("image %s: no such blob", j.ref)
	}
	cacheKey, own, cors := p.imageKey(j)
	if img, err := p.cachedImage(j); img != nil || err != nil {
		return img, err
	}
	start := time.Now()
	b, meta, err := p.fetchSubresourceWithMeta(ctx, j.ref, "image", j.from, p.acceptImage(), j.referrer, j.referrerPolicy, j.mask)
	dur := time.Since(start)
	if meta.URL != "" && (strings.HasPrefix(meta.URL, "http://") || strings.HasPrefix(meta.URL, "https://")) {
		entry := NetworkEntry{
			Kind:       "image",
			Method:     http.MethodGet,
			URL:        meta.URL,
			Status:     meta.Status,
			Request:    meta.Request,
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
	if err := p.refuses(b); err != nil {
		return nil, err
	}
	img, sum, err := decodeImage(p.trace, cmp.Or(resolveImageCacheKey(j.from.doc.base, j.ref), j.ref), b, meta.Readable)
	if err != nil {
		return nil, err
	}
	shown := p.ofPage(img)
	if meta.Readable {
		p.setReadable(shown)
	} else if own || cors {
		return shown, nil // sent on to another origin: not one for the cache
	}
	if cacheKey != "" {
		p.hadImages.Store(cacheKey, sum)
	}
	return shown, nil
}

// imageKey is the name of j's picture in p.hadImages, "" if it has none, whether
// it is of the page's origin, and whether it is loaded with CORS. Which
// pictures scripts may read (from a canvas) goes by how each was loaded, so one
// loaded with CORS is another picture than one without.
func (p *Page) imageKey(j *imageJob) (key string, own, cors bool) {
	base := j.from.doc.base
	key = resolveImageCacheKey(base, j.ref)
	if u, err := url.Parse(key); err == nil && key != "" {
		own = fetch.SameOrigin(base, u)
	}
	if j.from.cors && !own && key != "" {
		return "cors " + p.origin + " " + j.from.crossorigin + " " + key, own, true
	}
	return key, own, false
}

// cachedImage is j's picture if the page has loaded it before and it is still there
// (ImageLoader::ShouldLoadImmediately): a page has one once. The error is why the page
// may not have it.
func (p *Page) cachedImage(j *imageJob) (image.Image, error) {
	key, own, cors := p.imageKey(j)
	if key == "" {
		return nil, nil
	}
	sum, ok := p.hadImages.Load(key)
	if !ok || fetch.Refused(p.ctxOrBG(), resolveImageCacheKey(j.from.doc.base, j.ref)) {
		return nil, nil
	}
	if p.loadOver.Load() && fetch.PastKept(p.ctxOrBG()) { // ResourceFetcher::DetermineRevalidationPolicy
		return nil, nil
	}
	img, ok := defaultImageCache.get(sum.([sha256.Size]byte))
	if !ok {
		return nil, nil
	}
	if u, err := url.Parse(resolveImageCacheKey(j.from.doc.base, j.ref)); err == nil {
		u, _ = p.secured(u, "image")
		if err := p.subresourceAllowed(j.from, "image", u, nil); err != nil {
			return nil, err
		}
		if !j.from.preload {
			mode, credentials := j.from.subresourceCORS()
			if j.mask && mode != "cors" {
				mode, credentials = "cors", "same-origin"
			}
			p.preloadUse.ask(wantedFile{u.String(), "image", mode, credentials}, false)
		}
	}
	img = p.ofPage(img)
	if own || cors {
		p.setReadable(img)
	}
	return img, nil
}

// atHand is cachedImage, nil if the page may not have it: the download says so then.
func (p *Page) atHand(j *imageJob) image.Image {
	img, err := p.cachedImage(j)
	if err != nil {
		return nil
	}
	return img
}

// imageJob is one unique image URL and the nodes/styles that show it.
type imageJob struct {
	ref            string
	told           bool // the developer tools know of it
	from           fetchFrom
	nodes          []*dom.Node // for the page's goroutine only
	layers         []*css.BGLayer
	bg             bool   // CSS background-image or mask-image (else <img src> / preload)
	mask           bool   // CSS mask-image (fetches in CORS mode with Origin)
	preload        bool   // <link rel="preload" as="image">
	chosen         bool   // the script that asks for it has ended
	gone           bool   // its blob: address stood for nothing when it was asked for
	holds          bool   // the load event of the window waits for it
	referrer       string // originating stylesheet URL for CSS url(...)
	referrerPolicy string // originating stylesheet's Referrer-Policy header
	img            image.Image
	warn           string
}

// eachPicture calls do for what st, or its ::before or ::after, has a picture to
// fetch for.
func eachPicture(st *css.Style, do func(l *css.BGLayer, mask bool)) {
	if st == nil {
		return
	}
	for i, s := range []*css.Style{st, st.Before, st.After, st.Marker} {
		if s == nil || i > 0 && s.Display == "none" {
			continue
		}
		for k, layers := range s.Pictures() {
			if k == 2 {
				layers = layers[:min(len(layers), 1)] // the parts of a border have the same
			}
			for i := range layers {
				if layers[i].URL != "" {
					do(&layers[i], k == 1)
				}
			}
		}
	}
}

// asksPictures reports whether the pictures of the style of n are to be fetched,
// if it has any. Chromium computes no style for what isn't shown, so its pictures
// come once it is (p.unshown).
func (p *Page) asksPictures(n *dom.Node) bool {
	asks := false
	eachPicture(p.Styles[n], func(l *css.BGLayer, _ bool) {
		asks = asks || !strings.HasPrefix(l.URL, "data:") && !p.attemptedImages[l.URL]
	})
	if asks && p.isUnshown(n) {
		if p.unshown == nil {
			p.unshown = map[*dom.Node]int{}
		}
		if _, ok := p.unshown[n]; !ok {
			p.unshowns++
			p.unshown[n] = p.unshowns
		}
		return false
	}
	delete(p.unshown, n)
	return true
}

// isUnshown reports whether n, or something that it is in, has no box or doesn't
// show what is in it.
func (p *Page) isUnshown(n *dom.Node) bool {
	if p.unshownFrame {
		return true
	}
	for at := n; at != nil; {
		if at.Type == dom.TypeElement {
			st := p.Styles[at]
			if st == nil || st.Display == "none" || at != n && st.Contains(css.SeenNever) {
				return true
			}
		}
		if at.Parent == nil || at.Parent.ShadowRoot == nil {
			at = at.Up()
		} else if at = at.AssignedSlot(); at == nil {
			return true
		}
	}
	return false
}

// backgroundImageJobs lists the unique CSS background-image and mask-image URLs
// of elements (including ::before/::after pseudo-elements) in a stable document order,
// without those of elements that aren't shown.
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
			j.told = from.by != nil && strings.HasPrefix(ref, "data:") && !p.tellsOnce(ref)
			if p.cssReferrers != nil {
				if sr, ok := p.cssReferrers[ref]; ok {
					j.referrer = sr.url
					j.referrerPolicy = sr.policy
				} else if p.Base != nil {
					if u, err := url.Parse(strings.TrimSpace(ref)); err == nil {
						if sr, ok := p.cssReferrers[fetch.Resolve(p.Base, u).String()]; ok {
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
	var visit func(n *dom.Node)
	visit = func(n *dom.Node) {
		if n.ShadowRoot != nil {
			n.ShadowRoot.Walk(visit)
		}
		if !p.asksPictures(n) {
			return
		}
		eachPicture(p.Styles[n], func(l *css.BGLayer, mask bool) {
			j := addJob(l.URL)
			j.mask = j.mask || mask
			j.layers = append(j.layers, l)
		})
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
		if j.bg {
			p.attemptedImages[j.ref] = true
		}
	}
	runPool(ctx, p.spawn, imageWorkers, len(jobs), func(ctx context.Context, i int) {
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
				p.setPicture(n, j.img)
			}
			for _, l := range j.layers {
				l.Img = j.img
			}
		case j.warn != "" && !j.bg && !j.preload:
			p.Warnings = append(p.Warnings, j.warn)
		}
	}
}

// attachStyleImages populates the layers of backgrounds and masks on computed styles from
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
			var img image.Image
			err := p.subresourceAllowed(p.from(nil), "image", &url.URL{Scheme: "data"}, nil)
			if err == nil {
				var b []byte
				if b, err = decodeData(ref); err == nil {
					if by := p.initiatedBy(nil); by != nil && p.tellsOnce(ref) {
						p.tellData(p.ctxOrBG(), ref, b, askedBy(by, "image", cmp.Or(p.cssReferrers[ref].url, p.Address())), p.Base, "image", false)
					}
					img, _, err = decodeImage(p.trace, ref, b, true)
				}
			}
			if p.urlImages == nil {
				p.urlImages = map[string]image.Image{}
			}
			if err == nil && img != nil {
				img = p.ofPage(img)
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
		for _, layers := range st.Pictures() {
			for i := range layers {
				if l := &layers[i]; l.URL != "" && l.Img == nil {
					l.Img = resolve(l.URL)
				}
			}
		}
	}
	for _, st := range changed {
		attach(st)
		if st != nil {
			attach(st.Before)
			attach(st.After)
			attach(st.Marker)
		}
	}
}

// loadStyleImages downloads the background and mask images of the styles that
// nodes got after the page loaded (a class toggled, an element added), and those of
// what is shown now and wasn't. LoadHTMLWithOptions fetches the ones before that.
func (p *Page) loadStyleImages(nodes []*dom.Node) {
	if p.async == nil {
		return
	}
	if p.Runtime == nil { // a page without scripts: the pointer is over something, or its frame has a box now
		if !p.pictured {
			return
		}
		asks := func(n *dom.Node) (yes bool) {
			if p.asksPictures(n) {
				eachPicture(p.Styles[n], func(l *css.BGLayer, _ bool) { yes = yes || !p.attemptedImages[l.URL] })
			}
			return yes
		}
		if slices.ContainsFunc(nodes, asks) || slices.ContainsFunc(slices.Collect(maps.Keys(p.unshown)), asks) {
			p.startAsyncImages(p.load, p.unfetchedBackgroundImageJobs(), p.onUpdate)
		}
		return
	}
	if p.attemptedImages == nil { // the page came without any
		p.attemptedImages = map[string]bool{}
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
			p.lastBox.Forget()
			p.boxDirty, p.frameDirty = true, true
		})
	}
	load := func(n *dom.Node) {
		if p.asksPictures(n) {
			eachPicture(p.Styles[n], func(l *css.BGLayer, mask bool) { add(l.URL, mask) })
		}
	}
	for _, n := range nodes {
		load(n)
	}
	for _, n := range slices.SortedFunc(maps.Keys(p.unshown), func(a, b *dom.Node) int { return p.unshown[a] - p.unshown[b] }) {
		load(n)
	}
}

// loadScriptImage starts the download of the src that a script gave to img
// n, and fires load or error when it ends. The script goes on meanwhile, as
// in any browser. arrived is whether n only came into the document: what it
// has or loads already it keeps.
func (p *Page) loadScriptImage(n *dom.Node, arrived bool) { p.loadPicture(n, arrived, false) }

// loadPicture is loadScriptImage. quiet is for a file that the window asks for, not
// a script: that it can't be had is no error.
func (p *Page) loadPicture(n *dom.Node, arrived, quiet bool) {
	was, key := p.imageSrc(n), weak.Make(n)
	src := p.choosePicture(n)
	if src == "" && !arrived && p.Runtime != nil {
		p.clearPicture(n)
		if _, said := n.Attr["src"]; said || n.Get("srcset") != "" || isSVGPicture(n) && (n.HasAttr("href") || n.HasAttr("xlink:href")) { // but nothing that could be loaded
			over, rt := p.imageEvents.begin(n), p.Runtime
			rt.Begin()
			p.spawn(func(context.Context) {
				rt.Post(func() {
					defer rt.Done()
					if over() && !quiet {
						p.fireImageEvent(n, false)
					}
				})
			})
		}
		return
	}
	if src == "" || p.fetcher == nil || p.Runtime == nil {
		return
	}
	if arrived && src == was {
		if p.imageEvents.changing[key] == src || p.broken[key] == src {
			return
		}
		if img := p.picture(n); img != nil {
			p.setPicture(n, img)
			p.boxDirty, p.frameDirty = true, true
			return
		}
	}
	if p.loadsLater(n, src) {
		p.setBroken(n, false)
		if p.picture(n) != nil {
			p.dropPicture(n) // of the address before
			p.boxDirty, p.frameDirty = true, true
		}
		return
	}
	p.setBroken(n, false)
	hold := !p.loaded && !isLazy(n)
	if hold {
		p.holdPicture(1)
	}
	p.imageEvents.loading(n, src)
	over := p.imageEvents.begin(n)
	j := &imageJob{ref: src, from: p.from(n), chosen: !arrived}
	if img := p.atHand(j); img != nil { // the script sees it at once; load comes later
		delete(p.imageEvents.changing, key)
		delete(p.broken, key)
		p.setBroken(n, false)
		p.restartPicture(img)
		p.setPicture(n, img)
		p.boxDirty, p.frameDirty = true, true
		rt := p.Runtime
		rt.Begin()
		// Not straight from here: a page that sets src again in its load event
		// would keep the queue from ever being empty.
		p.spawn(func(context.Context) {
			rt.Post(func() {
				defer rt.Done()
				if hold {
					defer p.holdPicture(-1)
				}
				if over() {
					p.fireImageEvent(n, true)
				}
			})
		})
		return
	}
	p.downloadImage(j, func(img image.Image) {
		if hold {
			defer p.holdPicture(-1)
		}
		if !over() {
			return // changed again: that download reports
		}
		delete(p.imageEvents.changing, key)
		if img != nil {
			p.restartPicture(img)
			if p.picture(n) != img {
				p.setPicture(n, img)
				if n.Parent != nil {
					p.boxDirty, p.frameDirty = true, true
				}
			}
		} else if p.picture(n) != nil {
			p.dropPicture(n) // the one before
			p.boxDirty, p.frameDirty = true, true
		}
		if img == nil && quiet {
			p.setBroken(n, true)
			return
		}
		p.fireImageEvent(n, img != nil)
	})
}

// downloadImage fetches and decodes j in the background and calls done on the
// page's goroutine, with nil if it failed.
//
// What a blob: address stands for counts when the script that asks for it has
// ended (ImageLoader::EnqueueImageLoadingMicroTask): a script that revokes it at
// once has no picture, and one that does so later has.
func (p *Page) downloadImage(j *imageJob, done func(image.Image)) {
	if p.imageSlots == nil {
		p.imageSlots = make(chan struct{}, imageWorkers)
	}
	rt, slots, ctx := p.Runtime, p.imageSlots, p.ctxOrBG()
	rt.Begin()
	if strings.HasPrefix(j.ref, "blob:") {
		start := func() {
			if p.fetcher.HasBlob(j.ref) {
				j.from.begun = time.Now()
			} else {
				j.gone = true
			}
			p.download(ctx, slots, j, done)
		}
		if iso := rt.V8(); iso != nil && iso.Running() && !j.chosen {
			iso.EnqueueMicrotask(func(context.Context) { start() })
		} else {
			start()
		}
		return
	}
	p.download(ctx, slots, j, done)
}

func (p *Page) download(ctx context.Context, slots chan struct{}, j *imageJob, done func(image.Image)) {
	rt := p.Runtime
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
	cancels  []context.CancelFunc
	pending  []*imageJob // decoded, not yet attached by the owner
	running  int         // calls of startAsyncImages, one for each part of a document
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
	a := p.async
	if a == nil {
		a = &asyncImages{finished: true}
		p.async = a
	}
	if len(jobs) == 0 {
		cancel()
		return
	}
	a.mu.Lock()
	a.cancels = append(a.cancels, cancel)
	a.total += len(jobs)
	a.running++
	a.finished = false
	a.mu.Unlock()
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
		if j.bg {
			p.attemptedImages[j.ref] = true
		}
	}
	p.holdLoadFor(jobs)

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
		runPool(actx, spawn, imageWorkers, len(jobs), func(ctx context.Context, i int) {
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
		a.running--
		a.finished = a.running == 0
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
				if p.picture(n) != nil {
					continue // JS or an <img> claimed it meanwhile
				}
			} else if showsPicture(n) && p.imageSrc(n) != j.ref {
				continue // JS changed the src; js.go loads the new one
			}
			p.setPicture(n, j.img)
			changed = true
		}
		for _, l := range j.layers {
			l.Img = j.img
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
	p.async.mu.Lock()
	defer p.async.mu.Unlock()
	for _, cancel := range p.async.cancels {
		cancel()
	}
}

// scriptFetch is one external script being fetched ahead of execution.
type scriptFetch struct {
	done chan struct{}
	body []byte
	err  error
	dur  time.Duration

	policy string // its Referrer-Policy, or ""
}

func (sf *scriptFetch) get(p *Page, ctx context.Context, src string, from fetchFrom) {
	var meta subresourceMeta
	sf.body, meta, sf.err = p.fetchSubresourceWithMeta(ctx, src, "script", from, "*/*", "", "", false)
	sf.policy = meta.ReferrerPolicy
}

// prefetchExternalScripts walks p.Doc for executable scripts and starts
// prefetching their external src URLs in parallel, storing the in-flight map
// in p.scriptPrefetch so runDocumentScripts reuses it without a second waterfall.
func (p *Page) prefetchExternalScripts() {
	if p == nil || p.Doc == nil || p.skipExternalScripts {
		return
	}
	var scripts []*dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if isExecutableScript(n) {
			scripts = append(scripts, n)
		}
	})
	p.scriptPrefetch = p.prefetchScripts(scripts)
}

// prefetchScripts starts fetching the external scripts of scripts, all at
// once. Execution still happens in document order: executeScriptNode waits for
// each one.
func (p *Page) prefetchScripts(scripts []*dom.Node) map[*dom.Node]*scriptFetch {
	if p.skipExternalScripts {
		return nil
	}
	ctx := p.loading()
	out := map[*dom.Node]*scriptFetch{}
	for _, s := range scripts {
		if src := strings.TrimSpace(s.Get("src")); src != "" && !isData(s) {
			out[s] = p.fetchScript(ctx, src, p.from(s))
		}
	}
	return out
}

// fetchScript starts fetching a script.
func (p *Page) fetchScript(ctx context.Context, src string, from fetchFrom) *scriptFetch {
	sf := &scriptFetch{done: make(chan struct{})}
	p.spawn(func(context.Context) {
		defer close(sf.done)
		start := time.Now()
		sf.get(p, ctx, src, from)
		sf.dur = time.Since(start)
	})
	return sf
}
