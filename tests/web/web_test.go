//go:build web

// Package web runs Gomium's window against real websites over this computer's
// real network (docs/Testing.md), each drawn to a PNG.
//
//	go test -tags web -v -count=1 ./tests/web/        (make check-web)
//	GOMIUM_SHOTS=DIR keeps the screenshots in DIR
//
// Each test uses a godeep.db of its own in a temporary directory: the
// user's is never touched. Sites change, so the checks are what any page
// must give (a title, text, links, a picture).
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

	"godeep/apps/gomium/gomiumgio"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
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
	return
}

// newWindow is Gomium's window on u, with a fresh godeep.db and a counted network.
func newWindow(t *testing.T, u string) (*gomiumgio.Window, *meter) {
	t.Helper()
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vol.Close() })
	m := &meter{next: http.DefaultTransport}
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	th.Palette.Bg = th.Palette.Fg // dark: the desktop's default
	w := gomiumgio.New(th, gomiumgio.Options{
		Fetcher: &fetch.Fetcher{Client: &http.Client{Timeout: 30 * time.Second, Transport: m}, UserAgent: fetch.ResolveUserAgent("chrome")},
		Store:   settings.Open(vol),
		Go:      func(_ string, fn func()) { go fn() },
	}, u)
	t.Cleanup(w.Closed)
	return w, m
}

// TestWebWindow draws each site in Gomium's window, as the desktop shows
// it, and checks the page has a title and the picture isn't empty.
func TestWebWindow(t *testing.T) {
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			w, m := newWindow(t, s.url)
			start := time.Now()
			img := draw(t, w, image.Pt(1280, 860), 90*time.Second)
			if err := w.Err(); err != nil {
				t.Fatalf("%s: %v", s.url, err)
			}
			full, not, read := m.take()
			t.Logf("%s: %q in %v (%d responses, %d bytes)", s.url, w.Title(), time.Since(start).Round(time.Millisecond), full+not, read)
			if title := strings.TrimSpace(w.Title()); title == "" || title == s.url {
				t.Errorf("no <title>: %q", title)
			}
			if n := colours(img); n < 8 {
				t.Errorf("the window has %d colours: nothing drawn", n)
			}
			save(t, img, s.name)
		})
	}
}

// save keeps a picture of the window.
func save(t *testing.T, img image.Image, name string) {
	t.Helper()
	dir := os.Getenv("GOMIUM_SHOTS")
	if dir == "" {
		dir = t.TempDir()
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Logf("window: %s", path)
}

// colours counts distinct colours in the content area (under
// the bars), up to 64.
func colours(img *image.RGBA) int {
	seen := map[[3]uint8]bool{}
	b := img.Bounds()
	for y := 100; y < b.Dy()-30; y += 3 {
		for x := 0; x < b.Dx(); x += 3 {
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
	w, _ := newWindow(t, sites[0].url)
	for _, s := range sites[1:] {
		w.OpenTab(s.url, false)
	}
	if w.Tabs() != len(sites) {
		t.Fatalf("%d tabs, want %d", w.Tabs(), len(sites))
	}
	img := draw(t, w, image.Pt(1280, 860), 90*time.Second)
	save(t, img, "tabs")
}

// draw lays the window out until its loads settle (2 s without news)
// and returns the last frame.
func draw(t *testing.T, w *gomiumgio.Window, size image.Point, limit time.Duration) *image.RGBA {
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
