package gomiumgio

import (
	"image"
	"net/url"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// tabOf is the index of the tab that scripts know as seat, or -1.
func (w *Window) tabOf(seat *content.Window) int {
	for i, t := range w.tabs {
		if seat != nil && t.seat == seat {
			return i
		}
	}
	return -1
}

// serveScripts does what scripts have asked of the window: opens tabs for them,
// loads pages in those, shows and closes them.
func (w *Window) serveScripts() {
	for _, a := range w.windows.Take() {
		if a.Do == content.WindowOpen {
			if len(w.tabs) >= maxTabs {
				a.Window.Closed()
				continue
			}
			t := newTab(w, a.Window)
			if i := w.tabOf(a.Window.Opener()); i >= 0 {
				t.openedBy(w.tabs[i])
				t.joins(w.tabs[i])
			} else { // scripts aren't to know: rel=noopener
				t.openedBy(w.tab())
			}
			w.place(t, true)
			t.follow(a)
			continue
		}
		i := w.tabOf(a.Window)
		if i < 0 {
			continue
		}
		t := w.tabs[i]
		switch a.Do {
		case content.WindowGo:
			t.follow(a)
		case content.WindowDownload:
			t.save(a)
		case content.WindowShow:
			w.setCur(i)
		case content.WindowClose:
			if a.Window.Scripted() || len(t.history) <= 1 {
				w.closeTab(i)
			}
		case content.WindowBlocked:
			if len(t.popups.asks) < 20 {
				t.popups.asks = append(t.popups.asks, a)
			}
		}
	}
}

// follow loads what a script wants in the tab.
func (w *Tab) follow(a content.WindowAsk) {
	w.byPage, w.from = true, &a.From
	defer func() { w.byPage, w.from = false, nil }()
	blank := w.at < len(w.history) && w.history[w.at] == "about:blank"
	switch {
	case a.Post != nil:
		w.navigateFormPost(*a.Post)
	case a.Replace || blank:
		w.navigateReplace(a.URL)
	default:
		w.navigate(a.URL, true)
	}
}

// onlyDownloaded closes a tab that a script opened for what was a download, and
// tells of that in the tab it came from.
func (w *Tab) onlyDownloaded() {
	if !w.seat.Scripted() || w.web.has() {
		return
	}
	if i := w.win.tabOf(w.seat.Opener()); i >= 0 {
		to := w.win.tabs[i]
		to.downloadToast.visible, to.downloadToast.isError, to.downloadToast.message = true, w.downloadToast.isError, w.downloadToast.message
		w.seat.Close()
	}
}

// How often the scripts of a tab run that isn't shown, as in Chromium: less after
// unseenLong, unless it plays something or another window knows of it.
const (
	unseenTick  = time.Second
	unseenLong  = 5 * time.Minute
	unseenTick2 = time.Minute
	unseenFloat = 15 * time.Millisecond // its video is seen
)

// runUnseen runs the scripts of a tab behind the one shown: they may be waiting
// for a pop-up they have opened, or play music.
func (w *Tab) runUnseen(gtx layout.Context) {
	ws := &w.web
	if !ws.has() || !w.takeBack(0) {
		return
	}
	ws.ticked = false
	w.drainPageSignals()
	if ws.page == nil || w.loading && !w.live {
		return
	}
	if w.shownAt.IsZero() { // opened behind another
		w.shownAt = gtx.Now
	}
	linked, every := w.seat.Linked(), unseenTick
	if !linked && gtx.Now.Sub(w.shownAt) > unseenLong && !ws.page.HasMedia() {
		every = unseenTick2
	}
	if ws.page.Floating() {
		linked, every = true, unseenFloat
	}
	if due := w.unseenAt.Add(every); gtx.Now.Before(due) && ws.page.Hidden() && !(linked && (ws.page.Waits() || w.seat.Mail())) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	w.unseenAt = gtx.Now
	w.runAway(0, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
		p.SetHidden(true)
		p.Tick()
		return tickResult{dirty: p.ConsumeDOMChanged()}, focused
	}, nil)
	if linked { // what came of it can't wait for the next time
		ws.away.miss()
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(every)})
}

// popupBar tells of the windows that the page wanted to open without a click,
// and opens them if the user wants that.
type popupBar struct {
	asks              []content.WindowAsk
	openBtn, closeBtn widget.Clickable
}

func (b *popupBar) text() string {
	if len(b.asks) == 0 {
		return ""
	}
	to := b.asks[len(b.asks)-1].URL
	if u, err := url.Parse(to); err == nil && u.Host != "" {
		to = u.Host
	}
	if to == "" {
		return "Pop-up blocked"
	}
	return "Pop-up blocked: " + strings.TrimPrefix(to, "www.")
}

func (w *Tab) popupsBar(gtx layout.Context) layout.Dimensions {
	b := &w.popups
	if b.closeBtn.Clicked(gtx) {
		b.asks = nil
	}
	if b.openBtn.Clicked(gtx) {
		asks := b.asks
		b.asks = nil
		for _, a := range asks {
			if len(w.win.tabs) < maxTabs {
				t := newTab(w.win, nil)
				t.openedBy(w)
				w.win.place(t, true)
				if a.URL == "" {
					a.URL = "about:blank"
				}
				t.follow(a)
			}
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if len(b.asks) == 0 {
		return layout.Dimensions{}
	}
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(downloadToastH))
	gtx.Constraints = layout.Exact(sz)
	fill(gtx, w.pal.head, sz)
	hline(gtx, w.pal.rule, 0, sz.X)
	button := func(c *widget.Clickable, label string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(6).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return w.text(gtx, label, sans, 13, w.pal.accent, font.Bold)
				})
			})
		})
	}
	return layout.Inset{Left: 12, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = sz.Y
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return w.text(gtx, b.text(), sans, 13, w.pal.ink, font.Normal)
				})
			}),
			button(&b.openBtn, "Open"),
			button(&b.closeBtn, "×"),
		)
	})
}
