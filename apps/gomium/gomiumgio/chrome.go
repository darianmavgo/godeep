package gomiumgio

import (
	"fmt"
	"image"
	"image/color"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/event"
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
	l := material.Label(w.th, size, s)
	l.Font, l.Color, l.MaxLines = prose, c, 1
	gtx.Constraints.Min = image.Point{}
	return l.Layout(gtx)
}

// textDrop is how far below the middle of its line text is set, so that its
// capitals and digits are in the middle, level with the icons beside them.
const textDrop = unit.Dp(1)

// labelMid draws s on one line, clipped to r and centered in its height.
func (w *Window) labelMid(gtx layout.Context, s string, size unit.Sp, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, r.Dy())}
	m := op.Record(gtx.Ops)
	d := w.label(gtx, s, size, c)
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
			rrect(gtx, r.Size(), rad, withAlpha(w.pal.ink, 0x18))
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
	w.iconButton(gtx, &w.searchBtn, image.Rect(0, 0, btn, btn).Add(image.Pt(start+gtx.Dp(6), top)), "tabsearch", 18, gtx.Dp(10), w.pal.bar, w.pal.icon, true)

	left, gap := start+gtx.Dp(40), gtx.Dp(6)
	room := max(0, end-left-gap-btn-spare)
	n := len(w.tabs)
	tw := min(gtx.Dp(tabMaxW), max(gtx.Dp(tabMinW), room/n))
	// The tabs that fit, always with the shown one: + never goes off the
	// right edge or under a tab.
	first, last := visibleTabs(n, w.cur, max(1, room/tw))
	x := left
	for i := first; i < last; i++ {
		// A line between two tabs neither of which is shown.
		if i > first && i != w.cur && i-1 != w.cur {
			fillAt(gtx, w.pal.ruleStrong, image.Rect(x, gtx.Dp(12), x+max(1, gtx.Dp(1)), gtx.Dp(28)))
		}
		st := op.Offset(image.Pt(x, top)).Push(gtx.Ops)
		w.tabButton(gtx, w.tabs[i], i == w.cur, image.Pt(tw, h-top))
		st.Pop()
		w.tabs[i].other.layout(gtx, image.Rect(x, top, x+tw, h))
		x += tw
	}
	at := image.Pt(min(x+gap, max(0, end-btn-spare)), top)
	w.plusRect = image.Rect(0, 0, btn, btn).Add(at)
	w.iconButton(gtx, &w.newBtn, w.plusRect, "add", 16, btn/2, color.NRGBA{}, w.pal.icon, true)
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
	if isHomeURL(t.currentURL()) {
		drawIcon(gtx, "product", image.Pt(gtx.Dp(16), mid), gtx.Dp(16), w.pal.dim)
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
	w.labelMid(gtx, title, 12, col, image.Rect(x, 0, max(x, cl.Min.X-gtx.Dp(6)), 2*mid))
	w.iconButton(gtx, closeC, cl, "close", 16, box/2, color.NRGBA{}, w.pal.icon, true)
}

// ---- the toolbar

func (w *Tab) topBar(gtx layout.Context) layout.Dimensions {
	h, width := gtx.Dp(barH), gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.win.stripColor(), image.Pt(width, gtx.Dp(barCorner)))
	corners := clip.RRect{Rect: image.Rectangle{Max: gtx.Constraints.Max}, NW: gtx.Dp(barCorner), NE: gtx.Dp(barCorner)}.Push(gtx.Ops)
	fill(gtx, w.pal.bar, gtx.Constraints.Max)
	corners.Pop()
	hline(gtx, w.pal.rule, h-1, width)
	mid := gtx.Dp(23)
	button := func(c *widget.Clickable, cx int, name string, on bool) {
		s := gtx.Dp(toolSize)
		col := w.pal.icon
		if name == "account" && w.pal.light {
			col = rgb(0x0952c8)
		}
		if !on {
			col = w.pal.off
		}
		w.win.iconButton(gtx, c, image.Rect(0, 0, s, s).Add(image.Pt(cx-s/2, mid-s/2)), name, 20, s/2, color.NRGBA{}, col, on)
	}
	button(&w.backBtn, gtx.Dp(23), "back", w.can(-1))
	m := w.win.ensureFetcher().Mode()
	next := unit.Dp(23 + toolPitch)
	if m.Bool(showForward) {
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
	button(&w.accountBtn, width-gtx.Dp(23+toolPitch), "account", true)
	button(&w.menuBtn, width-gtx.Dp(23), "more", true)
	x := gtx.Dp(next + fieldLeft - 23 - 2*toolPitch)
	origin := image.Pt(x, mid-gtx.Dp(fieldH)/2)
	sz := image.Pt(max(gtx.Dp(80), width-x-gtx.Dp(fieldRight)), gtx.Dp(fieldH))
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
	chip := gtx.Dp(24)
	c := image.Pt(gtx.Dp(17), sz.Y/2)
	st := op.Offset(c.Sub(image.Pt(chip/2, chip/2))).Push(gtx.Ops)
	rrect(gtx, image.Pt(chip, chip), chip/2, w.pal.chip)
	st.Pop()
	left := gtx.Dp(37)
	w.omni.left = 0
	if siteOf(w.currentURL()) != "" { // what the site may use is behind it
		w.win.iconButton(gtx, &w.info.btn, image.Rect(0, 0, chip, chip).Add(c.Sub(image.Pt(chip/2, chip/2))), "search", 16, chip/2, color.NRGBA{}, w.pal.icon, true)
		left = w.useSign(gtx, left, sz.Y)
		w.omni.left = c.X + chip/2
		if w.info.inUse != "" {
			w.omni.left = left
		}
	} else {
		drawIcon(gtx, "search", c, gtx.Dp(16), w.pal.icon)
	}

	// From the right: the bookmark star and, for a table, its rows.
	right := sz.X - gtx.Dp(8)
	if u := w.currentURL(); u != "" && !isBuiltInURL(u) {
		name, col := "star", w.pal.icon
		if w.IsBookmarked() {
			name, col = "starred", w.pal.accent
		}
		b := gtx.Dp(24)
		w.win.iconButton(gtx, &w.starBtn, image.Rect(0, 0, b, b).Add(image.Pt(right-b, (sz.Y-b)/2)), name, 16, b/2, color.NRGBA{}, col, true)
		right -= b + gtx.Dp(4)
	}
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

// ---- menus: tab search, the account and ⋮

type menuItem struct {
	label string // & is before its letter
	keys  string // the shortcut, as Windows has it
	line  bool   // a line above it
	off   bool   // it does nothing now
	check bool   // it can have a tick
	on    bool   // it has it
	own   bool   // the label has a page's words, which keep their case
	act   func(gtx layout.Context)
}

// menuState is the open menu, none when items is empty.
type menuState struct {
	items  []menuItem
	clicks []widget.Clickable
	at     image.Point // its top left corner; X < 0: from the right edge
	w      unit.Dp     // 0: as wide as its items
	scrim  int         // the tag of everything around it
	hot    int         // the item that keys have marked, or -1
	still  func() bool // if set, whether what the menu is for is still there
	area   image.Rectangle
}

func (m *menuState) show(at image.Point, w unit.Dp, items []menuItem) {
	m.items, m.at, m.w, m.hot, m.still = items, at, w, -1, nil
	m.clicks = make([]widget.Clickable, len(items))
}

// step marks the next item that does something, from from on.
func (m *menuState) step(from, by int) {
	n := len(m.items)
	for i := 1; i <= n; i++ {
		if k := ((from+i*by)%n + n) % n; !m.items[k].off {
			m.hot = k
			return
		}
	}
}

// onMac is whether shortcuts have the Command key, and menus a Mac's capitals.
const onMac = key.ModShortcut == key.ModCommand

var altName = map[bool]string{true: "Option+", false: "Alt+"}[onMac]

func keysText(keys string) string {
	if onMac {
		keys = strings.Replace(keys, "Ctrl+", "Cmd+", 1)
	}
	return keys
}

// menuCase is label as the system's menus write it: on a Mac each word begins
// with a capital, but for the small ones.
func menuCase(label string) string {
	if runtime.GOOS != "darwin" {
		return label
	}
	words := strings.Split(label, " ")
	for i, w := range words {
		if i > 0 && slices.Contains([]string{"in", "to", "for"}, w) {
			continue
		}
		for j, r := range w {
			if r != '&' {
				words[i] = w[:j] + string(unicode.ToUpper(r)) + w[j+utf8.RuneLen(r):]
				break
			}
		}
	}
	return strings.Join(words, " ")
}

func (w *Window) menuEvents(gtx layout.Context) {
	t := w.tab()
	if w.searchBtn.Clicked(gtx) {
		var items []menuItem
		for i, tb := range w.tabs {
			items = append(items, menuItem{label: strings.ReplaceAll(tb.title(), "&", "&&"), act: func(layout.Context) { w.selectTab(i) }})
		}
		w.menu.show(image.Pt(gtx.Dp(6), gtx.Dp(38)), 320, items)
	}
	if t.accountBtn.Clicked(gtx) {
		w.menu.show(image.Pt(-gtx.Dp(44), gtx.Dp(stripH+barH-4)), 260, []menuItem{
			{label: "Sign in to Google", act: func(layout.Context) { w.openTab("https://accounts.google.com/", true) }},
			{label: "Bookmarks", keys: keysFor(cmdBookmarks), act: func(layout.Context) { t.navigate(BookmarksURL, true) }},
			{label: "History", keys: keysFor(cmdHistory), act: func(layout.Context) { t.navigate(HistoryURL, true) }},
		})
	}
	if t.menuBtn.Clicked(gtx) {
		items := []menuItem{
			{label: "New &tab", keys: keysFor(cmdNewTab), act: w.newTab},
			{label: "&New window", keys: keysFor(cmdNewWindow), off: w.opt.NewWindow == nil, act: func(layout.Context) { w.newWindow() }},
			{label: "&History", keys: keysFor(cmdHistory), line: true, act: func(layout.Context) { t.navigate(HistoryURL, true) }},
			w.reopenItem(),
			{label: "&Downloads", keys: keysFor(cmdDownloads), act: func(layout.Context) { w.showOwn(DownloadsURL) }},
			{label: "Bookmarks", keys: keysFor(cmdBookmarks), act: func(layout.Context) { t.navigate(BookmarksURL, true) }},
			{label: "&Passwords", act: func(layout.Context) { w.showOwn(PasswordsURL) }},
			{label: "&Delete browsing data...", keys: keysFor(cmdClearData), act: func(layout.Context) { w.showOwn(clearDataURL) }},
			{label: "Zoom in", keys: keysFor(cmdZoomIn), line: true, act: func(layout.Context) { t.ZoomIn() }},
			{label: "Zoom out", keys: keysFor(cmdZoomOut), act: func(layout.Context) { t.ZoomOut() }},
			{label: "Find…", keys: keysFor(cmdFind), line: true, act: t.OpenFind},
			{label: "Developer tools", keys: keysFor(cmdDevTools), act: t.ToggleDevTools},
			{label: "Settings", keys: keysFor(cmdSettings), line: true, act: func(layout.Context) { w.openTab(SettingsURL, true) }},
		}
		w.menu.show(image.Pt(-gtx.Dp(8), gtx.Dp(stripH+barH-4)), 280, items)
	}
	m := &w.menu
	if len(m.items) == 0 {
		return
	}
	defer func() {
		if len(m.items) == 0 && gtx.Focused(&m.scrim) {
			gtx.Execute(key.FocusCmd{Tag: &w.tab().web.viewTag})
		}
	}()
	if m.still != nil && !m.still() {
		m.items = nil
		return
	}
	if m.still != nil && !gtx.Focused(&m.scrim) {
		gtx.Execute(key.FocusCmd{Tag: &m.scrim}) // what is typed isn't for the page now
	}
	take := func(i int) {
		it := m.items[i]
		m.items = nil
		it.act(gtx)
	}
	mods := key.ModShift | key.ModCtrl | key.ModAlt | key.ModCommand | key.ModSuper
	for len(m.items) > 0 {
		// While it is open, all keys are the menu's.
		ev, ok := gtx.Event(pointer.Filter{Target: &m.scrim, Kinds: pointer.Press}, key.FocusFilter{Target: &m.scrim}, key.Filter{Optional: mods}, key.Filter{Name: key.NameTab, Optional: mods})
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			m.items = nil
			if e.Buttons.Contain(pointer.ButtonSecondary) { // it opens another
				t.repost(gtx, e.Position.Round(), e.Modifiers)
				return
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameEscape:
				m.items = nil
			case key.NameDownArrow:
				m.step(m.hot, 1)
			case key.NameUpArrow:
				m.step(max(m.hot, 0), -1)
			case key.NameHome:
				m.step(-1, 1)
			case key.NameEnd:
				m.step(0, -1)
			case key.NameReturn, key.NameEnter, key.NameSpace:
				if m.hot >= 0 {
					take(m.hot)
				}
			default:
				m.letter(e.Name, take)
			}
		}
	}
	for i := range m.items {
		if m.clicks[i].Clicked(gtx) && !m.items[i].off {
			take(i)
			return
		}
	}
}

// letter does what the item with that letter does. If there are more, it marks
// the next of them.
func (m *menuState) letter(name key.Name, take func(int)) {
	var with []int
	for i, it := range m.items {
		if _, l := mnemonic(it.label); l != 0 && !it.off && strings.ToLower(string(name)) == string(l) {
			with = append(with, i)
		}
	}
	switch len(with) {
	case 0:
	case 1:
		take(with[0])
	default:
		was := m.hot
		m.hot = with[0]
		for _, i := range with {
			if i > was {
				m.hot = i
				break
			}
		}
	}
}

// layoutMenu draws the open menu with the sizes of Chromium's MenuConfig.
func (w *Window) layoutMenu(gtx layout.Context) {
	m := &w.menu
	if len(m.items) == 0 {
		return
	}
	all := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.scrim)
	all.Pop()
	row, pad, line, side := gtx.Dp(32), gtx.Dp(8), gtx.Dp(17), gtx.Dp(20)
	left, keys, text := side, 0, 0
	sz := image.Pt(0, 2*pad)
	for _, it := range m.items {
		if it.keys != "" {
			keys = max(keys, w.labelWidth(gtx, keysText(it.keys), 13)+gtx.Dp(16))
		}
		if it.check {
			left = side + gtx.Dp(16+8)
		}
		label, _ := mnemonic(it.label)
		text = max(text, w.labelWidth(gtx, label, 13))
		sz.Y += row
		if it.line {
			sz.Y += line
		}
	}
	if sz.X = gtx.Dp(m.w); m.w == 0 {
		sz.X = left + text + keys + side
	}
	room := gtx.Constraints.Max
	sz.X = min(sz.X, room.X)
	at := m.at
	if at.X < 0 {
		at.X += room.X - sz.X
	}
	// Where there is no room below the mouse it opens above it, and it never
	// leaves the window.
	if m.w == 0 && at.Y+sz.Y > room.Y && at.Y >= sz.Y {
		at.Y -= sz.Y
	}
	at.X = max(0, min(at.X, room.X-sz.X))
	at.Y = max(0, min(at.Y, room.Y-sz.Y))
	m.area = image.Rectangle{Min: at, Max: at.Add(sz)}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	rrect(gtx, sz, gtx.Dp(8), w.pal.ruleStrong)
	in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	bg := w.pal.strip
	if w.pal.light {
		bg = w.pal.page
	}
	rrect(gtx, sz.Sub(image.Pt(2, 2)), gtx.Dp(7), bg)
	in.Pop()
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	y, right := pad, sz.X-side
	for i, it := range m.items {
		if it.line {
			fillAt(gtx, w.pal.rule, image.Rect(0, y+line/2, sz.X, y+line/2+1))
			y += line
		}
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		igtx := gtx
		igtx.Constraints = layout.Exact(image.Pt(sz.X, row))
		m.clicks[i].Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			ink, dim := w.pal.ink, w.pal.dim
			if it.off {
				ink = withAlpha(ink, 0x61) // 38 %
				dim = ink
			}
			if over := m.clicks[i].Hovered(); over && it.off {
				m.hot = -1
			} else if over || m.hot == i {
				fill(gtx, withAlpha(w.pal.ink, 0x16), gtx.Constraints.Max)
			}
			if it.on {
				drawIcon(gtx, "check", image.Pt(side+gtx.Dp(8), row/2), gtx.Dp(16), ink)
			}
			label, _ := mnemonic(it.label)
			w.labelMid(gtx, label, 13, ink, image.Rect(left, 0, right-keys+gtx.Dp(8), row))
			if it.keys != "" {
				keys := w.labelWidth(gtx, keysText(it.keys), 13)
				w.labelMid(gtx, keysText(it.keys), 13, dim, image.Rect(right-keys, 0, right, row))
			}
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
		st.Pop()
		y += row
	}
}

// newTab opens Chromium's new tab: the start page, with the address field
// ready to type in.
func (w *Window) newTab(gtx layout.Context) {
	w.openTab(HomeURL, true)
	gtx.Execute(key.FocusCmd{Tag: &w.tab().bar})
	w.tab().bar.SetCaret(w.tab().bar.Len(), 0)
}
