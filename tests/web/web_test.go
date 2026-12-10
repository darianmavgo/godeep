//go:build web

// Package web runs GoFar against real websites over this computer's real
// network (docs/Testing.md): the page through the HTTP cache in a fresh
// godeep.db, its scripts in goja, its images, the layout four layers deep,
// a second visit served by the cache, and the window drawn to a PNG.
//
//	go test -tags web -v -count=1 ./tests/web/        (make check-web)
//	GOFAR_SHOTS=DIR keeps the screenshots in DIR
//
// Each test uses a godeep.db of its own in a temporary directory: the
// user's is never touched. Sites change, so the checks are what any page
// must give (a title, text, links, at most four layers, a cache that
// saves bytes), and the log says what each site did.
package web

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"godeep/apps/gofar"
	"godeep/apps/gofar/gofargio"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// sites are the pages every run visits.
var sites = []struct{ name, url string }{
	{"mavgo", "https://mavgo.com"},
	{"darianhickman", "https://darianhickman.com"},
	{"gmail", "https://google.com/gmail"},
}

func TestMain(m *testing.M) {
	// Refuse without a network rather than fail every site for that.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(ctx, "google.com"); err != nil {
		fmt.Fprintf(os.Stderr, "tests/web: no network here (resolving google.com: %v); these tests need the real internet\n", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// meter is the real network, counted: every response's status, and the
// body bytes that actually came over the wire.
type meter struct {
	next  http.RoundTripper
	mu    sync.Mutex
	full  int             // 200s and other bodies
	not   int             // 304s
	read  int64           // body bytes
	local []string        // requests to a localhost address: flagged for review
	seen  map[string]bool // host: is it local
}

// isLocal: host is, or resolves to, a loopback or unspecified address.
func isLocal(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		addrs, err := net.LookupIP(host)
		if err != nil {
			return false
		}
		ips = addrs
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return true
		}
	}
	return false
}

func (m *meter) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Hostname()
	m.mu.Lock()
	local, checked := m.seen[host]
	m.mu.Unlock()
	if !checked {
		local = isLocal(host)
		m.mu.Lock()
		if m.seen == nil {
			m.seen = map[string]bool{}
		}
		m.seen[host] = local
		m.mu.Unlock()
	}
	if local {
		m.mu.Lock()
		m.local = append(m.local, r.URL.String())
		m.mu.Unlock()
		// Not sent: a test must not poke this computer's services.
		return nil, fmt.Errorf("tests/web: %s is a localhost address; not fetched", r.URL)
	}
	resp, err := m.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if resp.StatusCode == http.StatusNotModified {
		m.not++
	} else {
		m.full++
	}
	m.mu.Unlock()
	resp.Body = &countBody{ReadCloser: resp.Body, m: m}
	return resp, nil
}

type countBody struct {
	io.ReadCloser
	m *meter
}

func (b *countBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.m.mu.Lock()
	b.m.read += int64(n)
	b.m.mu.Unlock()
	return n, err
}

func (m *meter) take() (full, not int, read int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	full, not, read = m.full, m.not, m.read
	m.full, m.not, m.read = 0, 0, 0
	m.local = nil
	return
}

// browser is GoFar as cmd/gofar runs it, on a fresh godeep.db.
type browser struct {
	st    *settings.Store
	m     *meter
	fetch func(context.Context, string) ([]byte, error)
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vol.Close() })
	st := settings.Open(vol)
	m := &meter{next: http.DefaultTransport}
	client := &http.Client{Timeout: 30 * time.Second, Transport: m}
	return &browser{st: st, m: m, fetch: gofar.CachedFetch(st, client, "GoFar/0.2 (godeep)", 16<<20)}
}

func (b *browser) open(ctx context.Context, u string) (*gofar.Document, error) {
	return gofar.Open(ctx, u, os.ReadFile, b.fetch)
}

func TestWebSites(t *testing.T) {
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			b := newBrowser(t)

			start := time.Now()
			doc, err := b.open(ctx, s.url)
			if err != nil {
				t.Fatalf("%s: %v", s.url, err)
			}
			took := time.Since(start)
			full1, not1, read1 := b.m.take()
			report(t, doc, took, full1, not1, read1)

			if doc.Kind != gofar.KindHTML || doc.Blocks == nil {
				t.Fatalf("%s is %v, not an HTML page", s.url, doc.Kind)
			}
			if strings.TrimSpace(doc.Title) == "" || doc.Title == s.url {
				t.Errorf("no <title>: %q", doc.Title)
			}
			if d := doc.Blocks.Depth(); d > gofar.MaxLayers {
				t.Errorf("laid out %d layers deep, more than %d", d, gofar.MaxLayers)
			}
			if text := doc.Blocks.Text(); len(text) < 40 {
				t.Errorf("only %d characters of text: %q", len(text), text)
			}
			if links(doc) == 0 {
				t.Error("no links")
			}
			for _, u := range b.m.local {
				t.Errorf("REVIEW: the page asked for %s, a localhost address (not fetched)", u)
			}

			tot, err := b.st.Hash().Total(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("cache: %d entries, %d bytes in the hash table", tot.Entries, tot.Bytes)
			if tot.Entries == 0 {
				t.Error("nothing from the site was cacheable")
			}

			// The second visit: from the cache, or revalidated (304s).
			start = time.Now()
			again, err := b.open(ctx, s.url)
			if err != nil {
				t.Fatalf("second visit: %v", err)
			}
			full2, not2, read2 := b.m.take()
			t.Logf("second visit: %v, %d full responses, %d not modified, %d body bytes (first: %d, %d, %d)",
				time.Since(start).Round(time.Millisecond), full2, not2, read2, full1, not1, read1)
			if again.Title != doc.Title {
				t.Logf("title changed between visits: %q, then %q", doc.Title, again.Title)
			}
			for _, u := range b.m.local {
				t.Errorf("REVIEW: the second visit asked for %s, a localhost address (not fetched)", u)
			}
			if read2 >= read1 {
				t.Errorf("the cache saved nothing: %d bytes the second time, %d the first", read2, read1)
			}
		})
	}
}

func links(doc *gofar.Document) int {
	n := 0
	doc.Blocks.Walk(func(b *gofar.Block) {
		for _, s := range b.Spans {
			if s.Href != "" {
				n++
			}
		}
	})
	return n
}

func report(t *testing.T, doc *gofar.Document, took time.Duration, full, not int, read int64) {
	t.Helper()
	blocks, imgs, loaded := 0, 0, 0
	doc.Blocks.Walk(func(b *gofar.Block) {
		blocks++
		if b.Kind == gofar.BlockImage {
			imgs++
			if b.Image != nil {
				loaded++
			}
		}
	})
	t.Logf("%s: %q, %s, %d bytes, loaded in %v (%d responses, %d bytes over the network)",
		doc.Target, doc.Title, doc.Format, doc.Size, took.Round(time.Millisecond), full+not, read)
	t.Logf("layout: %d blocks, %d layers deep, %d links, images %d of %d loaded", blocks, doc.Blocks.Depth(), links(doc), loaded, imgs)
	if js := doc.Scripts; js != nil {
		t.Logf("javascript: %d scripts ran in %v, %d errors, %d console lines", js.Ran, js.Took.Round(time.Millisecond), len(js.Errors), len(js.Console))
		for i, e := range js.Errors {
			if i == 5 {
				t.Logf("  … %d more", len(js.Errors)-5)
				break
			}
			t.Logf("  js error: %.160s", e)
		}
	} else {
		t.Log("javascript: none on the page")
	}
}

// TestWebWindow draws each site in GoFar's window, as the desktop shows
// it, and checks the picture isn't empty.
func TestWebWindow(t *testing.T) {
	dir := os.Getenv("GOFAR_SHOTS")
	if dir == "" {
		dir = t.TempDir()
	}
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			b := newBrowser(t)
			th := material.NewTheme()
			th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
			th.Palette.Bg = th.Palette.Fg // dark: the desktop's default
			w := gofargio.New(th, gofargio.Options{
				Open: func(ctx context.Context, u string) (*gofar.Document, error) {
					return gofar.OpenPage(ctx, u, os.ReadFile, b.fetch)
				},
				Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
					gofar.LoadImages(ctx, doc, os.ReadFile, b.fetch, put)
				},
				Go: func(_ string, fn func()) { go fn() },
			}, s.url)
			defer w.Closed()

			size := image.Pt(1280, 860)
			var (
				router input.Router
				ops    op.Ops
			)
			frame := func() {
				ops.Reset()
				gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
					Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
				w.Frame(gtx)
				router.Frame(&ops)
			}
			frame()
			deadline := time.After(90 * time.Second)
			for w.Loading() {
				select {
				case <-w.Wake():
					frame()
				case <-deadline:
					t.Fatal("still loading after 90 s")
				}
			}
			// Images come after the page: draw until they stop for 2 s.
			for quiet := time.NewTimer(2 * time.Second); ; {
				select {
				case <-w.Wake():
					frame()
					quiet.Reset(2 * time.Second)
					continue
				case <-quiet.C:
				}
				break
			}
			if doc, err := w.Doc(); err != nil || doc == nil {
				t.Fatalf("window: %v", err)
			}
			frame()
			img := image.NewRGBA(image.Rectangle{Max: size})
			var r cpurender.Renderer
			r.Render(img, &ops)
			if n := colours(img); n < 8 {
				t.Errorf("the window has %d colours: nothing drawn", n)
			}
			path := filepath.Join(dir, s.name+".png")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			t.Logf("window: %s", path)
		})
	}
}

// colours counts distinct colours in the content area (right of the
// navigator, under the bar), up to 64.
func colours(img *image.RGBA) int {
	seen := map[[3]uint8]bool{}
	b := img.Bounds()
	for y := 60; y < b.Dy()-30; y += 3 {
		for x := 280; x < b.Dx(); x += 3 {
			i := img.PixOffset(x, y)
			seen[[3]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2]}] = true
			if len(seen) >= 64 {
				return len(seen)
			}
		}
	}
	return len(seen)
}

// TestWebTabs opens every site as a tab of one window: the tabs in the
// back load too, and the strip shows each page's title.
func TestWebTabs(t *testing.T) {
	dir := os.Getenv("GOFAR_SHOTS")
	if dir == "" {
		dir = t.TempDir()
	}
	b := newBrowser(t)
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	th.Palette.Bg = th.Palette.Fg
	w := gofargio.New(th, gofargio.Options{
		Open: func(ctx context.Context, u string) (*gofar.Document, error) {
			return gofar.OpenPage(ctx, u, os.ReadFile, b.fetch)
		},
		Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
			gofar.LoadImages(ctx, doc, os.ReadFile, b.fetch, put)
		},
		Go: func(_ string, fn func()) { go fn() },
	}, sites[0].url)
	defer w.Closed()
	for _, s := range sites[1:] {
		w.OpenTab(s.url, false)
	}
	if w.Tabs() != len(sites) {
		t.Fatalf("%d tabs, want %d", w.Tabs(), len(sites))
	}
	img := draw(t, w, image.Pt(1280, 860), 90*time.Second)
	path := filepath.Join(dir, "tabs.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("window with %d tabs: %s", w.Tabs(), path)
}

// draw lays the window out until its loads settle (2 s without news)
// and returns the last frame.
func draw(t *testing.T, w *gofargio.Window, size image.Point, limit time.Duration) *image.RGBA {
	t.Helper()
	var (
		router input.Router
		ops    op.Ops
	)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		w.Frame(gtx)
		router.Frame(&ops)
	}
	frame()
	deadline := time.After(limit)
	for quiet := time.NewTimer(2 * time.Second); ; {
		select {
		case <-w.Wake():
			frame()
			quiet.Reset(2 * time.Second)
			continue
		case <-quiet.C:
			if w.Loading() {
				quiet.Reset(2 * time.Second)
				continue
			}
		case <-deadline:
			t.Fatalf("still loading after %v", limit)
		}
		break
	}
	frame()
	img := image.NewRGBA(image.Rectangle{Max: size})
	var r cpurender.Renderer
	r.Render(img, &ops)
	return img
}
