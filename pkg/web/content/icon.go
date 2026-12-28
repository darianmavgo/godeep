package content

import (
	"cmp"
	"context"
	"encoding/base64"
	"image"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// Icons is what a browser has of the icons of sites. Chromium asks for one
// again after a week (kFaviconRefetchDelta), and for one that there isn't
// when it is started again.
type Icons struct {
	store *settings.Store // nil: nothing is kept over a restart
	below *settings.Store // ReadsToo

	mu      sync.Mutex
	kept    map[string]siteIcon
	missing map[string]bool
	noted   map[[2]string]bool // the pages with their icons that the store has
}

type siteIcon struct {
	img   image.Image
	score float64
	at    time.Time
}

const (
	iconAge      = 7 * 24 * time.Hour
	iconBytes    = 8 << 20  // of all icons in the store
	oneIconBytes = 1 << 20  // a longer one is shown, but not kept
	iconsKept    = 500      // in memory
	dataIconMost = 32 << 10 // of a data: address that a page is remembered with
)

// NewIcons keeps icons in st, or in memory alone if st is nil.
func NewIcons(st *settings.Store) *Icons {
	return &Icons{store: st, kept: map[string]siteIcon{}, missing: map[string]bool{}, noted: map[[2]string]bool{}}
}

// ReadsToo has ic look in st for what its own store doesn't have.
func (ic *Icons) ReadsToo(st *settings.Store) { ic.below = st }

func (ic *Icons) cache() settings.Cache { return ic.store.Cache(settings.IconCache) }

// find returns what is kept for address, and whether the site needn't be asked.
func (ic *Icons) find(ctx context.Context, address string, now time.Time) (siteIcon, bool) {
	ic.mu.Lock()
	k, ok := ic.kept[address]
	missing := ic.missing[address]
	ic.mu.Unlock()
	if data := dataAddress(address); data && !ok {
		if b, err := fetch.DataBytes(address); err == nil {
			if img, score, err := readIcon(b); err == nil {
				k = siteIcon{img, score, now}
				ic.hold(address, k)
			}
		}
	} else if !ok && ic.store != nil {
		e, found, err := ic.cache().Get(ctx, address)
		if !found && ic.below != nil {
			e, found, err = ic.below.Cache(settings.IconCache).Get(ctx, address)
		}
		if err == nil && found {
			if img, score, err := readIcon(e.Value); err == nil {
				k = siteIcon{img, score, e.Updated}
				ic.hold(address, k)
			}
		}
	}
	return k, missing || k.img != nil && now.Sub(k.at) < iconAge
}

// AskIconAgain has the next page ask for this one's icons whatever is known of them, as
// a reload without the cache does (FaviconHandler and ClearUnableToDownloadFavicons).
func (p *Page) AskIconAgain() {
	if p == nil || p.icons == nil {
		return
	}
	p.icons.mu.Lock()
	defer p.icons.mu.Unlock()
	for _, c := range p.icon.asked {
		delete(p.icons.missing, c.url)
		if k, ok := p.icons.kept[c.url]; ok {
			k.at = time.Time{}
			p.icons.kept[c.url] = k
		}
	}
}

func (ic *Icons) hold(address string, k siteIcon) {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if len(ic.kept) >= iconsKept {
		clear(ic.kept) // the store has them
	}
	ic.kept[address] = k
}

func (ic *Icons) keep(ctx context.Context, address string, b []byte, k siteIcon) {
	ic.hold(address, k)
	if ic.store != nil && len(b) <= oneIconBytes && ic.cache().Put(ctx, address, b, nil) == nil {
		_, _ = ic.cache().Prune(ctx, iconBytes)
	}
}

// Of is the icon that is kept for page, or nil. It asks no site.
func (ic *Icons) Of(ctx context.Context, page string) image.Image {
	k, _ := ic.best(ctx, page)
	return k.img
}

func (ic *Icons) best(ctx context.Context, page string) (best siteIcon, address string) {
	at, _ := ic.store.WebIcons(ctx, page) // without them the page has none
	if len(at) == 0 {
		at, _ = ic.below.WebIcons(ctx, page)
	}
	for _, a := range at {
		if k, _ := ic.find(ctx, a, time.Now()); k.img != nil && k.score > best.score {
			best, address = k, a
		}
	}
	return best, address
}

// DataOf is the icon that is kept for page, or for another page of its host, as
// a data: address, or "". Like chrome://favicon2 it asks no site.
func (ic *Icons) DataOf(ctx context.Context, page string) string {
	k, address := ic.best(ctx, page)
	if u, err := url.Parse(page); k.img == nil && err == nil && u.Host != "" {
		others, _ := ic.store.WebIconsOfHost(ctx, u.Host)
		for _, a := range others {
			if o, _ := ic.find(ctx, a, time.Now()); o.img != nil && o.score > k.score {
				k, address = o, a
			}
		}
	}
	if k.img == nil {
		return ""
	}
	var b []byte
	var err error
	if dataAddress(address) {
		b, err = fetch.DataBytes(address)
	} else {
		e, ok, failed := ic.cache().Get(ctx, address)
		if !ok {
			return ""
		}
		b, err = e.Value, failed
	}
	if err != nil {
		return ""
	}
	kind := http.DetectContentType(b)
	if !strings.HasPrefix(kind, "image/") {
		kind = "image/svg+xml"
		if skia.ICOSizes(b) != nil {
			kind = "image/x-icon"
		}
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
}

// note has the store know that page has the icon at address, for as long as the
// history has the page.
func (ic *Icons) note(ctx context.Context, page, address string) {
	if ic.store == nil || dataAddress(address) && len(address) > dataIconMost {
		return
	}
	k := [2]string{page, address}
	ic.mu.Lock()
	noted := ic.noted[k]
	if len(ic.noted) >= 10*iconsKept {
		clear(ic.noted)
	}
	ic.noted[k] = true
	ic.mu.Unlock()
	if !noted {
		_ = ic.store.WebIconPage(ctx, page, address)
	}
}

func dataAddress(address string) bool { return strings.HasPrefix(address, "data:") }

func readIcon(b []byte) (image.Image, float64, error) {
	img, format, err := skia.Decode(b)
	if err != nil {
		return nil, 0, err
	}
	if format == "svg" { // drawn in the size that is wanted
		return img, 1, nil
	}
	sizes := skia.ICOSizes(b)
	if sizes == nil {
		sizes = []image.Point{img.Bounds().Size()}
	}
	return img, iconScore(sizes), nil
}

// iconScore is how well pictures of these sizes do for the 16 and 32 pixels
// of a tab (GetCandidateIndicesWithBestScores of
// components/favicon_base/select_favicon_frames.cc).
func iconScore(sizes []image.Point) float64 {
	total := 0.0
	for _, want := range []int{16, 32} {
		best := 0.0
		for _, s := range sizes {
			edge, side := float64(s.X+s.Y)/2, float64(want)
			score := 0.0
			switch {
			case s.X == want && s.Y == want:
				score = 1
			case edge <= 0:
			case s.X >= 8*want || s.Y >= 8*want:
				score = math.Min(1, side/edge) * 0.01
			case s.X >= want && s.Y >= want:
				score = side/edge*0.01 + 0.15
			default:
				score = math.Min(1, edge/side)*0.01 + 0.1
			}
			best = max(best, score)
		}
		total += best
	}
	return total / 2
}

type iconCandidate struct {
	url    string
	score  float64
	unsaid bool // the page doesn't name it
}

// iconCandidates are the icons that the document names, best first, or the
// site's favicon.ico (Document::IconURLs and
// FaviconHandler::OnGotFinalIconURLCandidates).
func (p *Page) iconCandidates() []iconCandidate {
	var out []iconCandidate
	if head := p.Doc.First("head"); head != nil {
		for _, n := range head.Children {
			if n.Type != dom.TypeElement || n.Tag != "link" || !hasWord(n.Get("rel"), "icon") || strings.TrimSpace(n.Get("href")) == "" {
				continue
			}
			if media := strings.TrimSpace(n.Get("media")); media != "" && !p.screen().Matches(media) {
				continue
			}
			at, err := p.Resolve(strings.TrimSpace(n.Get("href")))
			if err != nil {
				continue
			}
			c := iconCandidate{url: at, score: 1}
			if sizes, anySize := iconSizes(n.Get("sizes")); !anySize && len(sizes) > 0 {
				c.score = iconScore(sizes)
			}
			out = append(out, c)
		}
	}
	slices.Reverse(out) // the last one counts most
	if u := p.documentURL(); len(out) == 0 && u != nil && (u.Scheme == "http" || u.Scheme == "https") {
		// The page has not asked for it, so it isn't told if its policy is against
		// that (DefaultFaviconAllowedByCSP).
		at := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/favicon.ico"}
		if blocked, _ := p.csp.Allow(fetch.CSPUse{Directive: "img-src", URL: at}); blocked == nil {
			out = []iconCandidate{{url: at.String(), score: 1, unsaid: true}}
		}
	}
	slices.SortStableFunc(out, func(a, b iconCandidate) int { return cmp.Compare(b.score, a.score) })
	return out
}

func iconSizes(attr string) (sizes []image.Point, anySize bool) {
	for _, s := range strings.Fields(strings.ToLower(attr)) {
		if s == "any" {
			return nil, true
		}
		w, h, _ := strings.Cut(s, "x")
		x, xerr := strconv.Atoi(w)
		y, yerr := strconv.Atoi(h)
		if xerr == nil && yerr == nil && x > 0 && y > 0 {
			sizes = append(sizes, image.Pt(x, y))
		}
	}
	return sizes, false
}

// Icon is the site's icon, or nil. Any goroutine may ask.
func (p *Page) Icon() image.Image {
	if p == nil {
		return nil
	}
	if img := p.icon.img.Load(); img != nil {
		return *img
	}
	return nil
}

// iconState is a page's part in it.
type iconState struct {
	img   atomic.Pointer[image.Image]
	asked []iconCandidate // what the last search was for
	stop  context.CancelFunc
	done  <-chan struct{} // closed when the last search has ended
}

// lookForIcon loads the site's icon once the page has loaded, and again when
// the page names others.
func (p *Page) lookForIcon() {
	if p.icons == nil || p.fetcher == nil || p.Runtime != nil && !p.loaded {
		return
	}
	all := p.iconCandidates()
	if len(all) == 0 || slices.Equal(all, p.icon.asked) {
		return
	}
	if p.icon.stop != nil {
		p.icons.mu.Lock()
		p.icon.stop()
		p.icons.mu.Unlock()
	}
	ctx, cancel := context.WithCancel(p.ctxOrBG())
	p.icon.asked, p.icon.stop, p.icon.done = all, cancel, ctx.Done()
	from := p.from(nil)
	from.priority = "fetch"
	page := p.URL
	p.spawn(func(context.Context) {
		defer cancel()
		var best siteIcon
		at := ""
		for _, c := range all {
			if best.img != nil && c.score <= best.score {
				break
			}
			from := from
			if c.unsaid {
				from.csp = nil
			}
			if k := p.loadIcon(ctx, c.url, from); k.img != nil && k.score > best.score {
				best, at = k, c.url
			}
		}
		if best.img == nil {
			return
		}
		p.icons.mu.Lock()
		last := ctx.Err() == nil // none has been looked for since
		if last {
			p.icon.img.Store(&best.img)
		}
		p.icons.mu.Unlock()
		if last {
			p.icons.note(ctx, page, at)
		}
		if last && p.onUpdate != nil {
			p.onUpdate()
		}
	})
}

func (p *Page) iconClock() time.Time {
	if p.fetcher.Now != nil {
		return p.fetcher.Now()
	}
	return time.Now()
}

func (p *Page) loadIcon(ctx context.Context, address string, from fetchFrom) siteIcon {
	kept, enough := p.icons.find(ctx, address, p.iconClock())
	if enough && !dataAddress(address) { // the page's policy may be against it

		return kept
	}
	// The page's service worker answers for its own site alone: icons are kept
	// by their address, for all sites.
	if u, err := url.Parse(address); err == nil && !p.sameOrigin(u) {
		ctx = context.WithValue(ctx, pastWorker{}, true)
	}
	b, meta, err := p.fetchSubresourceWithMeta(fetch.WithIcon(ctx), address, "image", from, p.fetcher.AcceptImage(), "", "", false)
	if err != nil || meta.Status != 0 && meta.Status != 200 {
		if meta.Status >= 400 {
			p.noteStatus(meta.Status, meta.URL, meta.Request) // it's no file of the page, but the console says it
		}
		if meta.Status == 404 {
			p.icons.mu.Lock()
			p.icons.missing[address] = true
			p.icons.mu.Unlock()
		}
		return kept
	}
	img, score, err := readIcon(b)
	if err != nil {
		return kept
	}
	k := siteIcon{img, score, p.iconClock()}
	if u, err := url.Parse(address); err == nil && u.Scheme != "data" {
		p.icons.keep(ctx, address, b, k)
	}
	return k
}
