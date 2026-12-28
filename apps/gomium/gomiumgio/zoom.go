package gomiumgio

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

// Zoom as in Chromium: the steps and limits are the mode's, and what is chosen
// counts for all pages of the host and is kept (partition.per_host_zoom_levels), as levels of which each is 1.2 times
// the one before.

const zoomRatio = 1.2

// zoomSteps are the steps of the mode, from the least to the most.
func (w *Window) zoomSteps() []float64 {
	m := w.ensureFetcher().Mode()
	if w.zoomOf != m || w.zoomLevels == nil {
		w.zoomOf, w.zoomLevels = m, zoomLevels(m.Get("zoom.steps"))
	}
	return w.zoomLevels
}

func zoomLevels(list string) []float64 {
	var out []float64
	for _, s := range strings.Split(list, ",") {
		up, down, _ := strings.Cut(strings.TrimSpace(s), "/") // 1/3
		z, err := strconv.ParseFloat(up, 64)
		if by, e := strconv.ParseFloat(down, 64); e == nil && by > 0 {
			z /= by
		}
		if err != nil || !(z > 0) || z > 100 || len(out) > 0 && z <= out[len(out)-1] {
			return zoomLevels(mode.Chromium().Get("zoom.steps")) // a table changed to nonsense
		}
		out = append(out, z)
	}
	return out
}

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

// Zoom returns the tab's current page zoom factor.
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
	steps := w.win.zoomSteps()
	return min(max(math.Pow(zoomRatio, level), steps[0]), steps[len(steps)-1])
}

// ZoomPercent returns the tab's current page zoom as a rounded percentage (e.g. 100, 125).
func (w *Tab) ZoomPercent() int {
	return int(math.Round(w.Zoom() * 100))
}

// SetZoom sets the zoom of the page shown and of all others of its host.
func (w *Tab) SetZoom(z float64) {
	steps := w.win.zoomSteps()
	z = min(max(z, steps[0]), steps[len(steps)-1])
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

// ZoomIn steps the page zoom up to the next of the mode's steps.
func (w *Tab) ZoomIn() {
	cur := w.Zoom()
	for _, lvl := range w.win.zoomSteps() {
		if lvl > cur+0.001 {
			w.SetZoom(lvl)
			return
		}
	}
}

// ZoomOut steps the page zoom down to the next of the mode's steps.
func (w *Tab) ZoomOut() {
	cur, steps := w.Zoom(), w.win.zoomSteps()
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i] < cur-0.001 {
			w.SetZoom(steps[i])
			return
		}
	}
}

// ResetZoom resets the page zoom to 100%.
func (w *Tab) ResetZoom() { w.SetZoom(1) }
