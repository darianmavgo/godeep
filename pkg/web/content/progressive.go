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
	"context"
	"fmt"
	"image"
	"net/url"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	skia "godeep/pkg/web/raster"
)

const (
	// Workers for parallel stylesheet, script and image fetches.
	assetWorkers = 6
	// Per-asset fetch timeouts.
	sheetTimeout  = 4 * time.Second
	scriptTimeout = 4 * time.Second
	imageTimeout  = 5 * time.Second
	// scriptBudget bounds all external script fetches of one document, so a
	// dead tracker CDN never stalls the page.
	scriptBudget = 5 * time.Second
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

// readRefTimeout is readRef bounded by d.
func readRefTimeout(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher, d time.Duration) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return readRef(c, base, ref, f)
}

// fetchImage fetches and decodes one image within imageTimeout.
func fetchImage(ctx context.Context, base *url.URL, ref string, f *fetch.Fetcher) (image.Image, error) {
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
	return img, nil
}

// imageJob is one unique image URL and the nodes that show it.
type imageJob struct {
	ref   string
	nodes []*dom.Node
	bg    bool // CSS background-image (else <img src>)
	img   image.Image
	warn  string
}

// backgroundImageJobs lists the unique CSS background-image URLs of elements
// that are not already replaced, in a stable document order.
func (p *Page) backgroundImageJobs() []*imageJob {
	if p == nil || len(p.Styles) == 0 || p.Doc == nil {
		return nil
	}
	byURL := map[string]*imageJob{}
	var jobs []*imageJob
	p.Doc.Walk(func(n *dom.Node) {
		st := p.Styles[n]
		if st == nil || st.BackgroundImage == "" {
			return
		}
		if n.Tag == "img" || n.Tag == "canvas" || n.Tag == "video" {
			return
		}
		if _, exists := p.Replaced[n]; exists {
			return
		}
		j := byURL[st.BackgroundImage]
		if j == nil {
			j = &imageJob{ref: st.BackgroundImage, bg: true}
			byURL[j.ref] = j
			jobs = append(jobs, j)
		}
		j.nodes = append(j.nodes, n)
	})
	return jobs
}

// fetchImagesSync fetches jobs in parallel and attaches them before returning.
func (p *Page) fetchImagesSync(ctx context.Context, jobs []*imageJob) {
	runPool(ctx, p.spawn, assetWorkers, len(jobs), func(ctx context.Context, i int) {
		img, err := fetchImage(ctx, p.Base, jobs[i].ref, p.fetcher)
		if err != nil {
			jobs[i].warn = err.Error()
			return
		}
		jobs[i].img = img
	})
	for _, j := range jobs {
		switch {
		case j.img != nil:
			for _, n := range j.nodes {
				p.Replaced[n] = j.img
			}
		case j.warn != "" && !j.bg:
			p.Warnings = append(p.Warnings, j.warn)
		}
	}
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
	base, f := p.Base, p.fetcher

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
			img, err := fetchImage(ctx, base, j.ref, f)
			a.mu.Lock()
			if ctx.Err() == nil {
				a.done++
				if err != nil {
					if !j.bg {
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
	if p == nil || p.async == nil {
		return false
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
		for _, n := range j.nodes {
			if j.bg {
				if _, exists := p.Replaced[n]; exists {
					continue // JS or an <img> claimed it meanwhile
				}
			} else if n.Get("src") != j.ref {
				continue // JS changed the src; js.go loads the new one
			}
			p.Replaced[n] = j.img
			changed = true
		}
	}
	if changed {
		p.boxDirty = true
		p.frameDirty = true
		p.lastBox = nil
	}
	return changed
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

// prefetchScripts starts fetching the external scripts of scripts in
// parallel (bounded pool, scriptTimeout each, scriptBudget in all). Execution
// still happens in document order: executeScriptNode waits for each one's
// done channel. The returned cancel ends the budget.
func (p *Page) prefetchScripts(ctx context.Context, scripts []*dom.Node) (map[*dom.Node]*scriptFetch, context.CancelFunc) {
	bctx, cancel := context.WithTimeout(ctx, scriptBudget)
	if p.skipExternalScripts {
		return nil, cancel
	}
	var nodes []*dom.Node
	var refs []string
	out := map[*dom.Node]*scriptFetch{}
	for _, s := range scripts {
		src := strings.TrimSpace(s.Get("src"))
		if src == "" {
			continue
		}
		nodes = append(nodes, s)
		refs = append(refs, src)
		out[s] = &scriptFetch{done: make(chan struct{})}
	}
	if len(nodes) == 0 {
		return nil, cancel
	}
	base, f, spawn := p.Base, p.fetcher, p.spawn
	spawn(func(context.Context) {
		runPool(bctx, spawn, assetWorkers, len(nodes), func(ctx context.Context, i int) {
			sf := out[nodes[i]]
			start := time.Now()
			sf.body, sf.err = readRefTimeout(ctx, base, refs[i], f, scriptTimeout)
			sf.dur = time.Since(start)
			close(sf.done)
		})
		// Jobs skipped once the budget ran out still need an answer.
		for _, n := range nodes {
			sf := out[n]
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
