package gomiumgio

import (
	"context"
	"math"
	"net/url"
	"strings"

	"godeep/pkg/settings"
)

// Zoom as in Chromium: its steps and limits (third_party/blink/common/page/
// page_zoom.cc), and what is chosen counts for all pages of the host and is
// kept (partition.per_host_zoom_levels), as levels of which each is 1.2 times
// the one before.

var zoomLevels = []float64{0.25, 1 / 3.0, 0.5, 2 / 3.0, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4, 5}

const (
	minZoom   = 0.25
	maxZoom   = 5.0
	zoomRatio = 1.2
)

// zoomPrefs is kept in godeep.db under the key zoom.
type zoomPrefs struct {
	PerHost map[string]float64 `json:"perHost"`
}

func zoomTable(st *settings.Store) settings.Table[zoomPrefs] {
	return settings.ForPackage[zoomPrefs](st, "godeep/apps/gomium/gomiumgio")
}

// zoomHost is what the zoom of a page is kept under: its host, or the address
// if it has none (net::GetHostOrSpecFromURL).
func zoomHost(at string) string {
	if u, err := url.Parse(at); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	at, _, _ = strings.Cut(at, "#")
	return at
}

// Zoom returns the tab's current page zoom factor, from 0.25 to 5.
func (w *Tab) Zoom() float64 {
	if len(w.win.zooms) == 0 {
		return 1
	}
	if at := w.currentURL(); at != w.web.zoomURL {
		w.web.zoomURL, w.web.zoomHost = at, zoomHost(at)
	}
	level, ok := w.win.zooms[w.web.zoomHost]
	if !ok {
		return 1
	}
	return min(max(math.Pow(zoomRatio, level), minZoom), maxZoom)
}

// ZoomPercent returns the tab's current page zoom as a rounded percentage (e.g. 100, 125).
func (w *Tab) ZoomPercent() int {
	return int(math.Round(w.Zoom() * 100))
}

// SetZoom sets the zoom of the page shown and of all others of its host.
func (w *Tab) SetZoom(z float64) {
	z = min(max(z, minZoom), maxZoom)
	if math.Abs(w.Zoom()-z) < 0.001 {
		return
	}
	host, level := zoomHost(w.currentURL()), math.Log(z)/math.Log(zoomRatio)
	set := func(m map[string]float64) {
		if math.Abs(z-1) < 0.001 {
			delete(m, host)
		} else {
			m[host] = level
		}
	}
	if w.win.zooms == nil {
		w.win.zooms = map[string]float64{}
	}
	set(w.win.zooms)
	for _, t := range w.win.tabs {
		if zoomHost(t.currentURL()) == host {
			t.web.dirtyLayout, t.web.dirtyPaint, t.web.cacheValid = true, true, false
		}
	}
	if st := w.opt.Store; st != nil {
		w.win.keep("gomium-zoom", func(ctx context.Context) {
			// What is kept may have more: other windows keep theirs too.
			p, _, err := zoomTable(st).Get(ctx, "zoom")
			if err != nil {
				return
			}
			if p.PerHost == nil {
				p.PerHost = map[string]float64{}
			}
			set(p.PerHost)
			_ = zoomTable(st).Put(ctx, "zoom", p)
		})
	}
}

// ZoomIn steps the page zoom up to the next of Chromium's steps.
func (w *Tab) ZoomIn() {
	cur := w.Zoom()
	for _, lvl := range zoomLevels {
		if lvl > cur+0.001 {
			w.SetZoom(lvl)
			return
		}
	}
}

// ZoomOut steps the page zoom down to the next of Chromium's steps.
func (w *Tab) ZoomOut() {
	cur := w.Zoom()
	for i := len(zoomLevels) - 1; i >= 0; i-- {
		if zoomLevels[i] < cur-0.001 {
			w.SetZoom(zoomLevels[i])
			return
		}
	}
}

// ResetZoom resets the page zoom to 100%.
func (w *Tab) ResetZoom() { w.SetZoom(1) }
