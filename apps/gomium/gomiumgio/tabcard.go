package gomiumgio

import (
	"image"
	"math"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The card under a tab on which the mouse rests, with the title and the site
// (chrome/browser/ui/views/tabs/hovercard). Missing are the picture of the page,
// which Chromium doesn't show on a Mac either, and how much memory the tab uses.

const (
	cardW       = tabMaxW                // TabStyle::GetStandardWidth, without the overlap
	cardSoon    = 300 * time.Millisecond // after another card, the next comes at once
	pinnedW     = unit.Dp(40)
	cardMargin  = unit.Dp(12) // kTextMargins
	cardBetween = unit.Dp(4)  // kTitleDomainSpacing
)

type tabCard struct {
	over  *Tab // the tab under the mouse
	since time.Time
	shown *Tab
	gone  time.Time // when the last card went
	shut  bool      // a click or a key closed it, until the mouse is on another tab
	area  image.Rectangle
	x     int // of the tab
}

// cardDelay is GetShowDelay: the less of its title a tab shows, the sooner.
func cardDelay(tab, least, most int) time.Duration {
	const soonest, latest, whole = 300, 800, 500
	if tab <= least {
		return soonest * time.Millisecond
	}
	ms := soonest + (latest-soonest)*math.Log(float64(tab-least+1))/math.Log(float64(most-least+1))
	if tab >= most {
		ms += whole
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// see heeds which tab the mouse is on: nil if on none. wide is the tab's width.
func (c *tabCard) see(gtx layout.Context, t *Tab, x, wide int) {
	c.x = x
	if t != c.over {
		c.over, c.since, c.shut = t, gtx.Now, false
		if c.shown != nil {
			c.gone = gtx.Now
		}
		c.shown = nil
	}
	if t == nil || c.shut || c.shown != nil {
		return
	}
	at := c.since.Add(cardDelay(wide, gtx.Dp(pinnedW), gtx.Dp(tabMaxW)))
	if gtx.Now.Sub(c.gone) < cardSoon {
		at = gtx.Now
	}
	if gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
		return
	}
	c.shown = t
}

func (c *tabCard) close() { c.shown, c.shut = nil, true }

// cardSite is what the card says under the title: the host, without what goes
// without saying, or what kind of page it is.
func cardSite(at string) string {
	site := siteOf(at)
	if site == "" {
		if scheme, _, ok := strings.Cut(at, ":"); ok && scheme == "file" {
			return "local or shared file"
		}
		return strings.TrimSuffix(at, "/")
	}
	_, host, _ := strings.Cut(site, "://")
	return strings.TrimPrefix(host, "www.")
}

// layoutCard draws it over the page.
func (w *Window) layoutCard(gtx layout.Context) {
	c := &w.card
	if c.shown == nil || w.tabOf(c.shown.seat) < 0 || len(w.menu.items) > 0 {
		return
	}
	wide, pad := gtx.Dp(cardW), gtx.Dp(cardMargin)
	part := func(s string, size unit.Sp, lines int, weight font.Weight, dim bool) (op.CallOp, int) {
		l := material.Label(w.th, size, s)
		l.Font, l.MaxLines, l.WrapPolicy = prose, lines, text.WrapGraphemes
		l.Font.Weight = weight
		if l.Color = w.pal.ink; dim {
			l.Color = w.pal.dim
		}
		m := op.Record(gtx.Ops)
		gtx := gtx
		gtx.Constraints = layout.Constraints{Max: image.Pt(wide-2*pad, gtx.Dp(200))}
		d := l.Layout(gtx)
		return m.Stop(), d.Size.Y
	}
	title, th := part(c.shown.title(), 13, 2, font.Medium, false)
	site, sh := part(cardSite(c.shown.currentURL()), 12, 1, font.Normal, true)
	size := image.Pt(wide, pad+th+gtx.Dp(cardBetween)+sh+pad)
	at := image.Pt(max(0, min(c.x, gtx.Constraints.Max.X-wide)), gtx.Dp(stripH))
	c.area = image.Rectangle{Min: at, Max: at.Add(size)}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	widget.Border{Color: w.pal.ruleStrong, CornerRadius: 8, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := w.pal.strip
		if w.pal.light {
			bg = w.pal.page
		}
		rrect(gtx, size, gtx.Dp(8), bg)
		return layout.Dimensions{Size: size}
	})
	st := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)
	title.Add(gtx.Ops)
	st.Pop()
	st = op.Offset(image.Pt(pad, pad+th+gtx.Dp(cardBetween))).Push(gtx.Ops)
	site.Add(gtx.Ops)
	st.Pop()
}
