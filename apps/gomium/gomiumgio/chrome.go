package gomiumgio

import (
	"fmt"
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	house "godeep/kernel/style"
	"godeep/pkg/panel"
)

// The window around the page is Chromium's: its tab strip, toolbar and
// address field, at the sizes and in the colors measured from a Chromium
// 162 window (dark and light), with its icons (chromeicons.go).
const (
	stripH     = unit.Dp(40)
	barH       = unit.Dp(47) // with the line under it
	tabTop     = unit.Dp(6)
	tabMaxW    = unit.Dp(232)
	tabMinW    = unit.Dp(76)
	tabRadius  = unit.Dp(10)
	stripBtn   = unit.Dp(28) // tab search and +
	toolPitch  = unit.Dp(36) // from one toolbar button to the next
	toolSize   = unit.Dp(34)
	fieldLeft  = unit.Dp(121) // with three buttons before it
	fieldRight = unit.Dp(85)
	fieldH     = unit.Dp(34)

	addressSize = unit.Sp(14) // and of the suggestions
)

// pick is the palette: Chromium's dark or light one, whichever the
// desktop's style is.
func pick(th *material.Theme) palette {
	l := panel.Look(th)
	if int(l.Page.R)+int(l.Page.G)+int(l.Page.B) > 3*0x80 {
		return palette{light: true,
			page: rgb(0xffffff), bar: rgb(0xffffff), strip: rgb(0xd3e3fd), stripIdle: rgb(0xdde3e9), field: rgb(0xedf2fa), chip: rgb(0xffffff),
			ink: rgb(0x1f1f1f), icon: rgb(0x3c4043), dim: rgb(0x5f6368), off: rgb(0xababab), rule: rgb(0xe1e3e1), ruleStrong: rgb(0xc4c7c5),
			head: rgb(0xedf2fa), accent: rgb(0x0b57d0), link: rgb(0x0b57d0), chosen: rgb(0xd3e3fd), code: house.Bad, body: rgb(0x202124)}
	}
	return darkPalette()
}

func darkPalette() palette {
	return palette{
		page: rgb(0x363840), bar: rgb(0x363840), strip: rgb(0x1c1e22), stripIdle: rgb(0x26282e), field: rgb(0x22242a), chip: rgb(0x363840),
		ink: rgb(0xe8eaed), icon: rgb(0xdadbe5), dim: rgb(0xc2c3cc), off: rgb(0x74757e), rule: rgb(0x44474e), ruleStrong: rgb(0x5d5f68),
		head: rgb(0x44474e), accent: rgb(0xa8c7fa), link: rgb(0xa8c7fa), chosen: rgb(0x004a77), code: house.Bad, body: rgb(0xe8eaed)}
}

// onAccent is the color of text on accent.
func (p palette) onAccent() color.NRGBA {
	if p.light {
		return rgb(0xffffff)
	}
	return rgb(0x000000)
}

func (w *Window) label(gtx layout.Context, s string, size unit.Sp, c color.NRGBA) layout.Dimensions {
	return w.labelIn(gtx, prose, s, size, c)
}

func (w *Window) labelIn(gtx layout.Context, face font.Font, s string, size unit.Sp, c color.NRGBA) layout.Dimensions {
	l := material.Label(w.th, size, s)
	l.Font, l.Color, l.MaxLines = face, c, 1
	gtx.Constraints.Min = image.Point{}
	return l.Layout(gtx)
}

// textDrop is how far below the middle of its line text is set, so that its
// capitals and digits are in the middle, level with the icons beside them.
const textDrop = unit.Dp(1)

// labelMid draws s on one line, clipped to r and centered in its height.
func (w *Window) labelMid(gtx layout.Context, s string, size unit.Sp, c color.NRGBA, r image.Rectangle) {
	w.labelMidIn(gtx, prose, s, size, c, r)
}

func (w *Window) labelMidIn(gtx layout.Context, face font.Font, s string, size unit.Sp, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, r.Dy())}
	m := op.Record(gtx.Ops)
	d := w.labelIn(gtx, face, s, size, c)
	call := m.Stop()
	defer op.Offset(image.Pt(r.Min.X, r.Min.Y+(r.Dy()-d.Size.Y)/2+gtx.Dp(textDrop))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// labelWidth is how wide labelMid draws s.
func (w *Window) labelWidth(gtx layout.Context, s string, size unit.Sp) int {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	defer m.Stop()
	return w.label(gtx, s, size, w.pal.ink).Size.X
}

// iconButton is a round (or r-cornered) button at r with an icon in it.
func (w *Window) iconButton(gtx layout.Context, c *widget.Clickable, r image.Rectangle, name string, px unit.Dp, rad int, bg, col color.NRGBA, enabled bool) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if bg.A > 0 {
			rrect(gtx, r.Size(), rad, bg)
		}
		if enabled && c.Hovered() {
			under := bg
			if bg.A < 255 {
				under = w.pal.page
			}
			rrect(gtx, r.Size(), rad, over(under, w.pal.ink, 0x14))
		}
		if enabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		drawIcon(gtx, name, r.Size().Div(2), gtx.Dp(px), col)
		return layout.Dimensions{Size: r.Size()}
	})
}

// ---- the tab strip

// strip is the tab strip. Tabs share the width, between tabMinW and
// tabMaxW; the shown one joins the toolbar below it.
func (w *Window) strip(gtx layout.Context) layout.Dimensions {
	h, width := gtx.Dp(stripH), gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.stripColor(), image.Pt(width, h))
	btn, top := gtx.Dp(stripBtn), gtx.Dp(tabTop)
	f, start, end, spare := w.opt.Frame, 0, width, gtx.Dp(8)
	if f != nil {
		area := clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops)
		system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
		area.Pop()
		left, right := f.room(gtx)
		start, end, spare = left, width-right, gtx.Dp(grabW)
		if f.Buttons {
			if !f.maximized() {
				w.topLine(gtx)
			}
			w.caption(gtx)
		}
	}
	w.searchAt = image.Rect(0, 0, btn, btn).Add(image.Pt(start+gtx.Dp(6), top))
	w.iconButton(gtx, &w.searchBtn, w.searchAt, "tabsearch", 18, gtx.Dp(10), w.pal.bar, w.pal.icon, true)
	w.hint(&w.searchBtn, "Search Tabs")

	left, gap := start+gtx.Dp(40), gtx.Dp(6)
	room := max(0, end-left-gap-btn-spare)
	pins, small := w.pinned(), gtx.Dp(pinnedW)
	pins = min(pins, room/small)
	room -= pins * small
	n := len(w.tabs) - pins
	tw := min(gtx.Dp(tabMaxW), max(gtx.Dp(tabMinW), room/max(1, n)))
	// The tabs that fit, always with the shown one: + never goes off the
	// right edge or under a tab.
	first, last := visibleTabs(n, max(0, w.cur-pins), max(1, room/tw))
	x := left
	var over *Tab
	overAt, overW := 0, 0
	for i := range w.tabs {
		tw := tw
		if i < pins {
			tw = small
		} else if i < pins+first || i >= pins+last {
			continue
		}
		// A line between two tabs neither of which is shown.
		if x > left && i != w.cur && i-1 != w.cur {
			fillAt(gtx, w.pal.ruleStrong, image.Rect(x, gtx.Dp(12), x+max(1, gtx.Dp(1)), gtx.Dp(28)))
		}
		st := op.Offset(image.Pt(x, top)).Push(gtx.Ops)
		w.tabButton(gtx, w.tabs[i], i == w.cur, image.Pt(tw, h-top))
		st.Pop()
		w.tabs[i].other.layout(gtx, image.Rect(x, top, x+tw, h))
		if c, d := w.picks[w.tabs[i]], w.closes[w.tabs[i]]; c != nil && c.Hovered() || d != nil && d.Hovered() {
			over, overAt, overW = w.tabs[i], x, tw
		}
		x += tw
	}
	w.card.see(gtx, over, overAt, overW)
	at := image.Pt(min(x+gap, max(0, end-btn-spare)), top)
	w.plusRect = image.Rect(0, 0, btn, btn).Add(at)
	w.iconButton(gtx, &w.newBtn, w.plusRect, "add", 16, btn/2, color.NRGBA{}, w.pal.icon, true)
	w.hint(&w.newBtn, "New tab")
	if f != nil && f.Free != nil {
		f.Free(image.Rect(w.plusRect.Max.X, 0, end, h))
	}
	return layout.Dimensions{Size: image.Pt(width, h)}
}

// tabShape is a shown tab: rounded on top, flaring into the toolbar.
func tabShape(ops *op.Ops, sz image.Point, r float32) clip.PathSpec {
	const k = 0.5523
	w, h := float32(sz.X), float32(sz.Y)
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(-r, h))
	p.CubeTo(f32.Pt(-r+k*r, h), f32.Pt(0, h-r+k*r), f32.Pt(0, h-r))
	p.LineTo(f32.Pt(0, r))
	p.CubeTo(f32.Pt(0, r-k*r), f32.Pt(r-k*r, 0), f32.Pt(r, 0))
	p.LineTo(f32.Pt(w-r, 0))
	p.CubeTo(f32.Pt(w-r+k*r, 0), f32.Pt(w, r-k*r), f32.Pt(w, r))
	p.LineTo(f32.Pt(w, h-r))
	p.CubeTo(f32.Pt(w, h-r+k*r), f32.Pt(w+r-k*r, h), f32.Pt(w+r, h))
	p.Close()
	return p.End()
}

func (w *Window) tabButton(gtx layout.Context, t *Tab, active bool, sz image.Point) {
	pickC, closeC := clickable(w.picks, t), clickable(w.closes, t)
	if active {
		paint.FillShape(gtx.Ops, w.pal.bar, clip.Outline{Path: tabShape(gtx.Ops, sz, float32(gtx.Dp(tabRadius)))}.Op())
	}
	pgtx := gtx
	pgtx.Constraints = layout.Exact(sz)
	up := 0
	if w.opt.Frame.maximized() { // also from the upper edge of the screen
		up = gtx.Dp(tabTop)
		pgtx.Constraints = layout.Exact(sz.Add(image.Pt(0, up)))
	}
	area := op.Offset(image.Pt(0, -up)).Push(gtx.Ops)
	pickC.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		if !active && pickC.Hovered() {
			st := op.Offset(image.Pt(0, up)).Push(gtx.Ops)
			rrect(gtx, image.Pt(sz.X, sz.Y-gtx.Dp(6)), gtx.Dp(8), withAlpha(w.pal.ink, 0x14))
			st.Pop()
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	area.Pop()
	mid := gtx.Dp(14) // the strip's row is centered on y 20
	x := gtx.Dp(12)
	sound := t.soundIcon(gtx)
	if t.pinned && sound != "" { // there is room for one of them
		drawIcon(gtx, sound, image.Pt(sz.X/2, mid), gtx.Dp(16), w.pal.icon)
		return
	}
	if isHomeURL(t.currentURL()) {
		drawIcon(gtx, w.pageIcon(HomeURL), image.Pt(gtx.Dp(16), mid), gtx.Dp(16), w.pal.dim)
		x = gtx.Dp(32)
	}
	col := w.pal.dim
	if active {
		col = w.pal.ink
	}
	title := t.title()
	if t.loading && !isHomeURL(t.currentURL()) {
		box := gtx.Dp(16)
		w.throbber(gtx, t, image.Pt(x, mid-box/2), box)
		x = gtx.Dp(32)
	} else if !isHomeURL(t.currentURL()) && t.currentURL() != "" {
		box := gtx.Dp(16)
		w.siteIcon(gtx, t, image.Pt(x, mid-box/2), box)
		x = gtx.Dp(32)
	}
	box := gtx.Dp(16)
	cl := image.Rect(0, 0, box, box).Add(image.Pt(sz.X-gtx.Dp(23), mid-box/2))
	if t.wantsLook() {
		dot := op.Offset(image.Pt(x-gtx.Dp(8), mid+gtx.Dp(3))).Push(gtx.Ops)
		rrect(gtx, image.Pt(gtx.Dp(6), gtx.Dp(6)), gtx.Dp(3), w.pal.accent)
		dot.Pop()
	}
	if t.pinned {
		return
	}
	end := cl.Min.X
	if sound != "" {
		end -= gtx.Dp(6) + box
		drawIcon(gtx, sound, image.Pt(end+box/2, mid), box, w.pal.icon)
	}
	w.labelMid(gtx, title, 12, col, image.Rect(x, 0, max(x, end-gtx.Dp(6)), 2*mid))
	w.iconButton(gtx, closeC, cl, "close", 16, box/2, color.NRGBA{}, w.pal.icon, true)
}

// ---- the toolbar

// toolHints say what the buttons are for, by icon.
var toolHints = map[string]string{
	"back":         "Click to go back, hold to see history",
	"forward":      "Click to go forward, hold to see history",
	"reload":       "Reload this page",
	"close":        "Stop loading this page",
	"home":         "Open the home page",
	"account":      "Your Gomium",
	"more":         "Customize and control Gomium",
	"menudownload": "Downloads",
}

func (w *Tab) topBar(gtx layout.Context) layout.Dimensions {
	h, width := gtx.Dp(barH), gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.win.stripColor(), image.Pt(width, gtx.Dp(barCorner)))
	corners := clip.RRect{Rect: image.Rectangle{Max: gtx.Constraints.Max}, NW: gtx.Dp(barCorner), NE: gtx.Dp(barCorner)}.Push(gtx.Ops)
	fill(gtx, w.pal.bar, gtx.Constraints.Max)
	corners.Pop()
	hline(gtx, w.pal.rule, h-1, width)
	mid := gtx.Dp(23)
	hold := (*holdButton)(nil) // of the next button
	button := func(c *widget.Clickable, cx int, name string, on bool) {
		s := gtx.Dp(toolSize)
		col := w.pal.icon
		if name == "account" && w.pal.light {
			col = rgb(0x0952c8)
		}
		if !on {
			col = w.pal.off
		}
		r, bg := image.Rect(0, 0, s, s).Add(image.Pt(cx-s/2, mid-s/2)), color.NRGBA{}
		if m := &w.win.menu; hold != nil && m.of == hold && len(m.items) > 0 {
			bg = over(w.pal.bar, w.pal.ink, 0x14)
		}
		w.win.iconButton(gtx, c, r, name, 20, s/2, bg, col, on)
		if hold != nil {
			hold.layout(gtx, r)
			hold = nil
		}
		w.win.hint(c, toolHints[name])
	}
	hold = &w.backHold
	button(&w.backBtn, gtx.Dp(23), "back", w.can(-1))
	m := w.win.ensureFetcher().Mode()
	next := unit.Dp(23 + toolPitch)
	if m.Bool(showForward) {
		hold = &w.fwdHold
		button(&w.fwdBtn, gtx.Dp(next), "forward", w.can(1))
		next += toolPitch
	}
	reload := "reload"
	if w.loading {
		reload = "close"
	}
	button(&w.reloadBtn, gtx.Dp(next), reload, true)
	if m.Bool(showHome) {
		next += toolPitch
		button(&w.homeBtn, gtx.Dp(next), "home", true)
	}
	button(&w.menuBtn, width-gtx.Dp(23), "more", true)
	end, wider := gtx.Dp(fieldRight), 0
	if w.win.incognito() {
		wider = w.incognitoPill(gtx, width-gtx.Dp(45), mid) - gtx.Dp(28)
		end += wider
	} else {
		button(&w.accountBtn, width-gtx.Dp(23+toolPitch), "account", true)
	}
	if l := &w.win.loads; l.buttonShown(gtx) {
		cx := width - gtx.Dp(23+2*toolPitch) - wider
		end += gtx.Dp(toolPitch)
		button(&l.btn, cx, "menudownload", true)
		if l.active(gtx) { // PinnedActionToolbarButton's line under the icon
			fillAt(gtx, w.pal.accent, image.Rect(cx-gtx.Dp(8), mid+gtx.Dp(14), cx+gtx.Dp(8), mid+gtx.Dp(16)))
		}
	}
	x := gtx.Dp(next + fieldLeft - 23 - 2*toolPitch)
	origin := image.Pt(x, mid-gtx.Dp(fieldH)/2)
	sz := image.Pt(max(gtx.Dp(80), width-x-end), gtx.Dp(fieldH))
	w.omni.rect = image.Rectangle{Min: origin, Max: origin.Add(sz)}
	st := op.Offset(origin).Push(gtx.Ops)
	w.field(gtx, sz)
	st.Pop()
	return layout.Dimensions{Size: image.Pt(width, h)}
}

// field is the address field: what is typed there is opened or searched.
func (w *Tab) field(gtx layout.Context, sz image.Point) {
	w.ac.anchorX, w.ac.anchorW = w.omni.rect.Min.X, sz.X
	w.omniboxEvents(gtx)
	r := sz.Y / 2
	focused := gtx.Focused(&w.bar)
	fillc := w.omniboxFill(focused)
	if focused && w.bar.Len() > 0 {
		rrect(gtx, sz, r, w.pal.accent)
		in := op.Offset(image.Pt(2, 2)).Push(gtx.Ops)
		rrect(gtx, sz.Sub(image.Pt(4, 4)), r-2, fillc)
		in.Pop()
	} else {
		rrect(gtx, sz, r, fillc)
	}
	w.omni.left = w.siteChip(gtx, sz.Y)
	left := w.omni.left + gtx.Dp(8)
	if siteOf(w.currentURL()) != "" {
		left = w.useSign(gtx, left, sz.Y)
		if w.info.inUse != "" {
			w.omni.left = left
		}
	}

	// From the right: the bookmark star and, for a table, its rows.
	right := sz.X - gtx.Dp(starRight)
	if u := w.currentURL(); u != "" && !isBuiltInURL(u) {
		name, col, says := "star", w.pal.icon, "Bookmark this tab"
		if w.IsBookmarked() {
			name, col, says = "starred", w.pal.accent, "Edit bookmark for this tab"
		}
		b := gtx.Dp(24)
		w.win.iconButton(gtx, &w.starBtn, image.Rect(0, 0, b, b).Add(image.Pt(right-b, (sz.Y-b)/2)), name, 20, b/2, fillc, col, true)
		w.win.hint(&w.starBtn, says)
		right -= b + gtx.Dp(4)
	}
	right = w.blockedIcons(gtx, right, sz.Y)
	pill := func(s string, col color.NRGBA, btn *widget.Clickable) {
		m := op.Record(gtx.Ops)
		pgtx := gtx
		pgtx.Constraints = layout.Constraints{Max: sz}
		var d layout.Dimensions
		if btn != nil {
			d = btn.Layout(pgtx, func(gtx layout.Context) layout.Dimensions { return w.pill(gtx, s, col) })
		} else {
			d = w.pill(pgtx, s, col)
		}
		call := m.Stop()
		st := op.Offset(image.Pt(right-d.Size.X, (sz.Y-d.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		right -= d.Size.X + gtx.Dp(6)
	}
	if pct := w.ZoomPercent(); pct != 100 {
		pill(fmt.Sprintf("%d%%", pct), w.pal.accent, &w.zoomBtn)
		w.win.hint(&w.zoomBtn, fmt.Sprintf("Zoom: %d%%", pct))
	}

	host, rest := w.shownAddress(focused)
	w.omni.right = right
	switch {
	case gtx.Focused(&w.bar):
		if !w.omni.told {
			w.omni.told = true
			w.focusedBar()
		}
		w.omni.focused = true
		w.omni.focusAsked = false
	case !w.omni.focusAsked:
		w.omni.told = false
		w.omni.focused = false
	}
	func() {
		defer clip.Rect{Min: image.Pt(left, 0), Max: image.Pt(max(left, right), sz.Y)}.Push(gtx.Ops).Pop()
		egtx := gtx
		egtx.Constraints = layout.Exact(image.Pt(max(0, right-left), sz.Y))
		if host != "" {
			w.restingAddress(gtx, host, rest, image.Rect(left, 0, max(left, right), sz.Y))
		}
		defer op.Offset(image.Pt(left, gtx.Dp(textDrop))).Push(gtx.Ops).Pop()
		layout.W.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0 // W centers only what is free to be lower
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			e := material.Editor(w.th, &w.bar, searchHint(w.win.engine()))
			e.Font, e.TextSize = prose, addressSize
			e.Color, e.HintColor, e.SelectionColor = w.pal.ink, w.pal.ink, w.pal.accent
			if host != "" { // drawn already
				e.Color = color.NRGBA{}
			}
			d := e.Layout(gtx)
			m := op.Record(gtx.Ops)
			paint.ColorOp{Color: w.pal.onAccent()}.Add(gtx.Ops)
			w.bar.PaintSelected(gtx, m.Stop())
			top := gtx.Dp(textDrop) + (sz.Y-d.Size.Y)/2
			w.omni.editor = image.Rect(left, top, left+d.Size.X, top+d.Size.Y)
			return d
		})
	}()
	w.omniboxSettle(gtx)
	w.omniboxInput(gtx, sz)
}

// newTab opens Chromium's new tab: the start page, with the address field
// ready to type in.
func (w *Window) newTab(gtx layout.Context) {
	w.openTab(HomeURL, true)
	gtx.Execute(key.FocusCmd{Tag: &w.tab().bar})
	w.tab().bar.SetCaret(w.tab().bar.Len(), 0)
}
