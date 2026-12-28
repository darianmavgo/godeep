package gomiumgio

import (
	"cmp"
	"image"
	"image/color"
	"net/url"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/darianmavgo/gomium/web/content"
)

// How the menu under ⋮ looks (ActionAppMenu, Chromium's kAppMenuGlowUp): a field
// to search in, buttons, two cards with rows, and a line of small buttons below.
// The sizes are those of ChromeLayoutProvider.

// menuPart is where in it an item is.
type menuPart uint8

const (
	partRow   menuPart = iota // of an ordinary menu
	partBlock                 // a button at the top
	partYours                 // the first card
	partTools                 // the second one
	partFoot                  // at the bottom
)

const (
	appMenuW     = unit.Dp(322)
	appSide      = unit.Dp(12) // of the cards
	appIconX     = unit.Dp(24 + 12)
	appTextX     = unit.Dp(60)
	appKeysX     = unit.Dp(26) // from the right
	appArrowX    = unit.Dp(32)
	appFieldH    = unit.Dp(43)
	appBlockY    = unit.Dp(53)
	appBlockH    = unit.Dp(52)
	appProfileH  = unit.Dp(44)
	appRowH      = unit.Dp(30)
	appZoomH     = unit.Dp(40)
	appFootH     = unit.Dp(39)
	appFoundH    = unit.Dp(36)
	appFoundTwoH = unit.Dp(48) // with a second line
	appRound     = unit.Dp(12)
	appHeadH     = unit.Dp(30)
)

type appMenuColors struct {
	bg, card, edge, blue, yours, round, line color.NRGBA
}

func (w *Window) appColors() appMenuColors {
	if w.pal.light {
		return appMenuColors{bg: rgb(0xffffff), card: rgb(0xf2f5fb), edge: rgb(0xa8c7fa), blue: rgb(0x0b57d0), yours: rgb(0x041e49), round: rgb(0xffffff), line: rgb(0xc7c7c7)}
	}
	return appMenuColors{bg: rgb(0x191b1f), card: rgb(0x22242a), edge: rgb(0x047db7), blue: rgb(0xa8c7fa), yours: rgb(0xc2e7ff), round: rgb(0x363840), line: rgb(0x656773)}
}

// showApp opens it.
func (w *Window) showApp(gtx layout.Context) {
	m := &w.menu
	m.show(image.Pt(-gtx.Dp(5), gtx.Dp(stripH+barH-9)), 0, w.appMenu())
	m.cards, m.all, m.found = true, m.items, false
	m.input = widget.Editor{SingleLine: true, Submit: true, MaxLen: 200}
}

// put replaces the items and keeps the rest.
func (m *menuState) put(items []menuItem) {
	at, still := m.at, m.still
	m.fill(items)
	m.at, m.still = at, still
}

// appFieldEvents is what is typed in the field; take chooses the marked item.
func (w *Window) appFieldEvents(gtx layout.Context, take func(i int), shut func()) {
	m := &w.menu
	find := func() {
		q := m.input.Text()
		if len(content.Fold(q)) == 0 {
			if m.found {
				m.found = false
				m.put(m.all)
			}
		} else if items, ok := w.appSearch(q); ok {
			m.found = true
			m.put(items)
		}
	}
	for len(m.items) > 0 {
		var fs []event.Filter
		for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameEscape, key.NameReturn, key.NameEnter} {
			fs = append(fs, key.Filter{Focus: &m.input, Name: n})
		}
		ev, ok := gtx.Event(fs...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameUpArrow:
			m.step(max(m.hot, 0), -1)
		case key.NameDownArrow:
			m.step(m.hot, 1)
		case key.NameEscape:
			if m.input.Len() == 0 {
				shut()
				return
			}
			m.input.SetText("")
			find()
		default:
			if m.hot >= 0 {
				if take(m.hot); m.child != nil {
					m.child.step(-1, 1)
				}
			}
		}
	}
	for {
		ev, ok := m.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			find()
		}
	}
	if m.wipe.Clicked(gtx) {
		m.input.SetText("")
		find()
		gtx.Execute(key.FocusCmd{Tag: &m.input})
	}
}

// blockLines is the label of a button at the top, in lines that fit in it.
func (w *Window) blockLines(gtx layout.Context, label string, wide int) (lines []string) {
	for _, word := range strings.Fields(label) {
		if n := len(lines) - 1; n >= 0 && w.labelWidth(gtx, lines[n]+" "+word, 11) <= wide-gtx.Dp(8) {
			lines[n] += " " + word
		} else {
			lines = append(lines, word)
		}
	}
	return lines
}

// layoutCards draws it.
func (w *Window) layoutCards(gtx layout.Context, m *menuState) {
	col, room := w.appColors(), gtx.Constraints.Max
	dp := gtx.Dp
	wide := dp(appMenuW)
	if !m.found {
		for _, it := range m.items {
			if it.part == partYours || it.part == partTools {
				label, _ := mnemonic(it.label)
				need := dp(appTextX) + w.labelWidth(gtx, label, 12) + dp(16+appKeysX)
				if it.keys != "" {
					need += w.labelWidth(gtx, keysText(it.keys), 12)
				}
				wide = max(wide, need)
			}
		}
	}
	wide = min(wide, room.X)

	// Where everything is, from the top of the part that can be scrolled.
	at := make([]image.Rectangle, len(m.items))
	var cards []image.Rectangle
	y, foot, headY, cut := 0, 0, -1, -1
	blocks := 0
	for _, it := range m.items {
		if it.part == partBlock {
			blocks++
		}
	}
	blockH := dp(appBlockH)
	for _, it := range m.items {
		if one := (wide - 2*dp(appSide) - (blocks-1)*dp(8)) / max(blocks, 1); it.part == partBlock && len(w.blockLines(gtx, it.blockLabel(), one)) > 1 {
			blockH = dp(appBlockH + 14)
		}
	}
	card := func(high int) {
		cards = append(cards, image.Rect(dp(appSide), y, wide-dp(appSide), y+high))
	}
	last, nth := partRow, 0
	for i, it := range m.items {
		first := i == 0 || it.part != last
		last = it.part
		switch {
		case m.found:
			high := dp(appFoundH)
			if it.second != "" {
				high = dp(appFoundTwoH)
			}
			if i == 0 {
				y = dp(8)
			}
			if it.title {
				high = dp(appHeadH)
			}
			at[i] = image.Rect(0, y, wide, y+high)
			y += high
		case it.part == partBlock:
			gap := dp(8)
			one := (wide - 2*dp(appSide) - (blocks-1)*gap) / blocks
			x := dp(appSide) + nth*(one+gap)
			nth++
			at[i] = image.Rect(x, dp(appBlockY-appFieldH), x+one, dp(appBlockY-appFieldH)+blockH)
			y = at[i].Max.Y + dp(10)
		case it.part == partFoot:
		case it.tall:
			card(dp(appProfileH))
			at[i] = cards[len(cards)-1]
			y += dp(appProfileH)
			cut = y
			y += dp(2)
		case it.zoom:
			y += dp(9)
			headY = y
			y += dp(16 + 5)
			card(dp(appZoomH))
			at[i] = cards[len(cards)-1]
			y += dp(appZoomH + 4)
		default:
			begins := first || m.items[i-1].tall || m.items[i-1].zoom
			if begins {
				if !m.items[max(i-1, 0)].tall && !m.items[max(i-1, 0)].zoom && i > 0 && m.items[i-1].part != partBlock {
					y += dp(10)
				}
				card(0)
				y += dp(4)
			}
			c := &cards[len(cards)-1]
			at[i] = image.Rect(c.Min.X, y, c.Max.X, y+dp(appRowH))
			y += dp(appRowH)
			c.Max.Y = y
			if i+1 == len(m.items) || m.items[i+1].part != it.part {
				y += dp(4)
				c.Max.Y = y
			}
		}
		if it.part == partFoot && !m.found {
			foot = dp(appFootH)
		}
	}
	if m.found {
		y += dp(8)
	}
	top := dp(appFieldH)
	size := image.Pt(wide, min(top+y+foot, room.Y))
	view := size.Y - top - foot
	m.scroll = max(0, min(m.scroll, y-view))
	corner := image.Pt(m.at.X+room.X-wide, m.at.Y)
	corner.X, corner.Y = max(0, min(corner.X, room.X-wide)), max(0, min(corner.Y, room.Y-size.Y))
	m.area = image.Rectangle{Min: corner, Max: corner.Add(size)}

	defer op.Offset(corner).Push(gtx.Ops).Pop()
	softShadow(gtx, size, dp(appRound))
	rrect(gtx, size, dp(appRound), col.bg)
	defer clip.UniformRRect(image.Rectangle{Max: size}, dp(appRound)).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, m) // clicks between the items do nothing
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: m, Kinds: pointer.Press}); !ok {
			break
		}
	}
	w.appField(gtx, m, wide)
	fillAt(gtx, col.edge, image.Rect(0, top-1, wide, top))

	func() {
		defer clip.Rect(image.Rect(0, top, wide, top+view)).Push(gtx.Ops).Pop()
		from := top - m.scroll
		defer op.Offset(image.Pt(0, from)).Push(gtx.Ops).Pop()
		for i, c := range cards {
			round := dp(appRound)
			st := clip.UniformRRect(c, round)
			if cut >= 0 && (c.Max.Y == cut || i > 0 && cards[i-1].Max.Y == cut) { // two halves of one card
				if c.Max.Y == cut {
					st.SE, st.SW = dp(2), dp(2)
				} else {
					st.NE, st.NW = dp(2), dp(2)
				}
			}
			area := st.Push(gtx.Ops)
			fillAt(gtx, col.card, c)
			area.Pop()
		}
		if headY >= 0 {
			st := op.Offset(image.Pt(dp(appSide), headY)).Push(gtx.Ops)
			w.weighed(gtx, "Tools and actions", 12, font.Medium, w.pal.ink)
			st.Pop()
		}
		for i := range m.items {
			if m.items[i].part == partFoot && !m.found {
				continue
			}
			m.rows[i] = at[i].Add(corner).Add(image.Pt(0, from))
			if m.reveal && m.hot == i {
				m.reveal = false
				if over := at[i].Max.Y + dp(8) - m.scroll - view; over > 0 {
					m.scroll += over
					gtx.Execute(op.InvalidateCmd{})
				} else if under := at[i].Min.Y - dp(8) - m.scroll; under < 0 {
					m.scroll += under
					gtx.Execute(op.InvalidateCmd{})
				}
			}
			w.appItem(gtx, m, i, at[i], col)
		}
		wheel := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.wheel)
		wheel.Pop()
	}()
	if foot > 0 {
		x := dp(appSide)
		for i := range m.items {
			if m.items[i].part != partFoot {
				continue
			}
			label, _ := mnemonic(m.items[i].label)
			r := image.Rect(x, size.Y-foot+dp(8), x+dp(8+16+8+8)+w.weighedWidth(gtx, label, 12, font.Medium), size.Y-foot+dp(8+24))
			x = r.Max.X + dp(12)
			m.rows[i] = r.Add(corner)
			w.appItem(gtx, m, i, r, col)
		}
	}
}

func (w *Window) appField(gtx layout.Context, m *menuState, wide int) {
	dp, mid := gtx.Dp, gtx.Dp(appFieldH)/2
	drawIcon(gtx, "search", image.Pt(dp(24+8), mid-dp(1)), dp(16), w.pal.icon)
	r := image.Rect(dp(48), dp(7), wide-dp(48), dp(7+28))
	field := op.Offset(r.Min).Push(gtx.Ops)
	area := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
	igtx := gtx
	igtx.Constraints = layout.Exact(r.Size())
	pointer.CursorText.Add(gtx.Ops)
	macro := op.Record(gtx.Ops)
	e := material.Editor(w.th, &m.input, "Search Gomium features and actions")
	e.Font, e.TextSize, e.Color, e.HintColor = prose, 12, w.pal.ink, w.pal.dim
	e.SelectionColor = withAlpha(w.pal.accent, 0x60)
	igtx.Constraints.Min.Y = 0
	d := e.Layout(igtx)
	drawn := macro.Stop()
	st := op.Offset(image.Pt(0, (r.Dy()-d.Size.Y)/2)).Push(gtx.Ops)
	drawn.Add(gtx.Ops)
	st.Pop()
	area.Pop()
	field.Pop()
	if m.input.Len() > 0 {
		x := wide - dp(24+8)
		w.iconButton(gtx, &m.wipe, image.Rect(x-dp(12), mid-dp(13), x+dp(12), mid+dp(11)), "closesmall", 16, dp(12), color.NRGBA{}, w.pal.icon, true)
	}
}

// appItem draws the i-th item in r.
func (w *Window) appItem(gtx layout.Context, m *menuState, i int, r image.Rectangle, col appMenuColors) {
	it, dp, size := &m.items[i], gtx.Dp, r.Size()
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	igtx := gtx
	igtx.Constraints = layout.Exact(size)
	label, _ := mnemonic(it.label)
	if it.zoom {
		w.appZoom(igtx, m, i, col)
		return
	}
	hover := color.NRGBA{}
	if m.hot == i && !it.dead() {
		hover = over(col.bg, w.pal.ink, overRow)
		if it.part == partYours || it.part == partTools {
			hover = over(col.card, w.pal.ink, overRow)
		}
	}
	m.clicks[i].Layout(igtx, func(gtx layout.Context) layout.Dimensions {
		faint := func(c color.NRGBA) color.NRGBA {
			if it.off && !it.title {
				return withAlpha(c, 0x61)
			}
			return c
		}
		done := layout.Dimensions{Size: size}
		switch {
		case m.found:
			fill(gtx, hover, size)
			mid := size.Y / 2
			if it.title {
				st := op.Offset(image.Pt(dp(24), mid-dp(8))).Push(gtx.Ops)
				w.weighed(gtx, label, 12, font.Medium, w.pal.ink)
				st.Pop()
				return done
			}
			keys := 0
			if it.keys != "" {
				keys = w.labelWidth(gtx, keysText(it.keys), 12)
				w.labelMid(gtx, keysText(it.keys), 12, w.pal.dim, image.Rect(size.X-dp(24)-keys, 0, size.X-dp(24), size.Y))
				keys += dp(16)
			}
			first, left := mid, size.X-dp(24)-keys-dp(appTextX)
			if it.second != "" {
				first = dp(16)
				w.marked(gtx, op.Offset(image.Pt(dp(appTextX), dp(24))), it.second, 11, font.Normal, w.pal.dim, nil, left)
			}
			if it.icon != "" {
				drawIcon(gtx, it.icon, image.Pt(dp(24+8), first), dp(16), w.pal.dim)
			} else if it.site != "" {
				w.drawSite(gtx, &m.icons[i], w.barIcon(it.site), image.Pt(dp(24), first-dp(8)), dp(16))
			}
			w.marked(gtx, op.Offset(image.Pt(dp(appTextX), first-dp(8))), label, 12, font.Normal, faint(w.pal.ink), it.bold, left)
		case it.part == partBlock:
			rrect(gtx, size, dp(appRound), col.edge)
			in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
			rrect(gtx, size.Sub(image.Pt(2, 2)), dp(appRound)-1, col.bg)
			if hover.A > 0 {
				rrect(gtx, size.Sub(image.Pt(2, 2)), dp(appRound)-1, hover)
			}
			in.Pop()
			drawIcon(gtx, it.icon, image.Pt(size.X/2, dp(17)), dp(20), faint(col.blue))
			for i, line := range w.blockLines(gtx, it.blockLabel(), size.X) {
				text, top := w.labelWidth(gtx, line, 11), dp(28)+i*dp(14)
				w.labelMid(gtx, line, 11, faint(col.blue), image.Rect((size.X-text)/2, top, size.X, top+dp(18)))
			}
		case it.part == partFoot:
			if hover.A > 0 {
				rrect(gtx, size, size.Y/2, hover)
			}
			drawIcon(gtx, it.icon, image.Pt(dp(8+8), size.Y/2), dp(16), col.blue)
			st := op.Offset(image.Pt(dp(8+16+8), size.Y/2-dp(8))).Push(gtx.Ops)
			w.weighed(gtx, label, 12, font.Medium, col.blue)
			st.Pop()
		default:
			if it.tall {
				area := clip.RRect{Rect: image.Rectangle{Max: size}, NW: dp(appRound), NE: dp(appRound), SE: dp(2), SW: dp(2)}.Push(gtx.Ops)
				fill(gtx, hover, size)
				area.Pop()
			} else {
				fill(gtx, hover, size)
			}
			ink, dim := w.pal.ink, w.pal.icon
			if it.part == partYours {
				ink, dim = col.yours, col.yours
			}
			x, box := dp(appTextX-appSide), 16
			if it.tall {
				box = 20
				st := op.Offset(image.Pt(x, size.Y/2-dp(9))).Push(gtx.Ops)
				w.weighed(gtx, label, 13, font.Medium, ink)
				st.Pop()
			} else {
				w.labelMid(gtx, label, 12, faint(ink), image.Rect(x, 0, size.X, size.Y))
			}
			if it.icon == "incognitodisc" {
				st := op.Offset(image.Pt(dp(appIconX-appSide)-dp(10), size.Y/2-dp(10))).Push(gtx.Ops)
				rrect(gtx, image.Pt(dp(20), dp(20)), dp(10), rgb(0xdadce0))
				st.Pop()
				drawIcon(gtx, "incognito", image.Pt(dp(appIconX-appSide), size.Y/2), dp(14), rgb(0x202124))
			} else {
				drawIcon(gtx, it.icon, image.Pt(dp(appIconX-appSide), size.Y/2), dp(unit.Dp(box)), faint(dim))
			}
			if it.sub != nil {
				drawIcon(gtx, "arrow", image.Pt(size.X-dp(appArrowX-appSide), size.Y/2), dp(16), w.pal.dim)
			} else if it.keys != "" {
				end := size.X - dp(appKeysX-appSide)
				w.labelMid(gtx, keysText(it.keys), 12, faint(w.pal.dim), image.Rect(end-w.labelWidth(gtx, keysText(it.keys), 12), 0, end, size.Y))
			}
		}
		if !it.dead() {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return done
	})
}

// appZoom is AppMenuZoomView.
func (w *Window) appZoom(gtx layout.Context, m *menuState, i int, col appMenuColors) {
	size, dp, t := gtx.Constraints.Max, gtx.Dp, w.tab()
	steps, now := w.zoomSteps(), t.Zoom()
	label, _ := mnemonic(m.items[i].label)
	drawIcon(gtx, m.items[i].icon, image.Pt(dp(appIconX-appSide), size.Y/2), dp(16), w.pal.icon)
	w.labelMid(gtx, label, 12, w.pal.ink, image.Rect(dp(appTextX-appSide), 0, size.X, size.Y))
	round := func(k int, icon string, fromRight unit.Dp, on bool) {
		c, ink := image.Pt(size.X-dp(fromRight), size.Y/2), w.pal.ink
		if !on {
			ink = withAlpha(ink, 0x61)
		}
		w.iconButton(gtx, &m.zoomBtn[k], image.Rect(c.X-dp(14), c.Y-dp(14), c.X+dp(14), c.Y+dp(14)), icon, 16, dp(14), col.round, ink, on)
	}
	round(0, "remove", 188-appSide, now > steps[0]+0.001)
	text := strconv.Itoa(t.ZoomPercent()) + "%"
	mid := size.X - dp(144-appSide)
	w.labelMid(gtx, text, 12, w.pal.ink, image.Rect(mid-w.labelWidth(gtx, text, 12)/2, 0, size.X, size.Y))
	round(1, "add", 98-appSide, now < steps[len(steps)-1]-0.001)
	x := size.X - dp(68-appSide)
	fillAt(gtx, col.line, image.Rect(x, size.Y/2-dp(12), x+1, size.Y/2+dp(12)))
	round(2, "fullscreen", 38-appSide, w.opt.Fullscreen != nil)
}

func (w *Window) weighed(gtx layout.Context, s string, size unit.Sp, weight font.Weight, c color.NRGBA) int {
	return w.marked(gtx, op.Offset(image.Point{}), s, size, weight, c, nil, 1<<20)
}

func (w *Window) weighedWidth(gtx layout.Context, s string, size unit.Sp, weight font.Weight) int {
	macro := op.Record(gtx.Ops)
	defer macro.Stop()
	return w.weighed(gtx, s, size, weight, w.pal.ink)
}

// The most that the search shows of each kind.
const (
	foundActions = 6
	foundOthers  = 3
)

// appSearch is what the menu shows for q; not ok leaves what is there.
func (w *Window) appSearch(q string) (found []menuItem, ok bool) {
	if !longEnough(strings.TrimSpace(q)) {
		return nil, false
	}
	const (
		actions = iota
		marks
		recent
	)
	var (
		all   []menuItem
		words []fuzzyItem
		kinds []int
	)
	add := func(it menuItem, kind int, second string) {
		label, _ := mnemonic(it.label)
		it.second, it.line = second, false
		all = append(all, it)
		words = append(words, fuzzyItem{label, second, it.also})
		kinds = append(kinds, kind)
	}
	var walk func(items []menuItem, kind int, in string)
	walk = func(items []menuItem, kind int, in string) {
		for _, it := range items {
			label, _ := mnemonic(it.label)
			below := kind
			switch label {
			case "Bookmarks and lists":
				below = marks
			case "History":
				below = recent
			}
			switch {
			case it.off || it.title:
			case it.zoom:
				t := w.tab()
				for _, z := range []menuItem{
					{label: "Make text smaller", icon: "remove", keys: keysFor(cmdZoomOut), act: func(layout.Context) { t.ZoomOut() },
						also: "zoom out, shrink, smaller, reduce, decrease, scale down, page zoom"},
					{label: "Make text larger", icon: "add", keys: keysFor(cmdZoomIn), act: func(layout.Context) { t.ZoomIn() },
						also: "zoom in, magnify, enlarge, bigger, larger, increase, scale up, page zoom"},
				} {
					add(z, actions, label)
				}
				if w.opt.Fullscreen != nil {
					add(menuItem{label: "Full screen", icon: "fullscreen", keys: keysFor(cmdFullScreen), act: func(layout.Context) { w.toggleFull() },
						also: "fullscreen, full-screen, maximize, maximise, immersive, hide toolbar, presentation, F11"}, actions, label)
				}
			case it.sub != nil:
				walk(it.sub(), below, label)
			case it.site != "" && kind != actions:
				add(it, kind, shownHost(it.site))
			default:
				add(it, actions, in)
			}
		}
	}
	walk(w.appMenu(), actions, "")
	var parts [3][]menuItem
	for _, h := range fuzzyFind(q, words) {
		k := kinds[h.at]
		if most := []int{foundActions, foundOthers, foundOthers}[k]; len(parts[k]) < most {
			it := all[h.at]
			it.bold = h.bold
			parts[k] = append(parts[k], it)
		}
	}
	for k, name := range []string{"", "Bookmarks", "Recent history"} {
		if len(parts[k]) > 0 && name != "" {
			found = append(found, menuItem{label: name, title: true})
		}
		found = append(found, parts[k]...)
	}
	if len(found) == 0 {
		found = []menuItem{{label: "No search results found", off: true}}
	}
	return found, true
}

// shownHost is at as a second line has it.
func shownHost(at string) string {
	u, err := url.Parse(at)
	if err != nil || u.Host == "" {
		return at
	}
	return strings.TrimPrefix(u.Host, "www.")
}

// blockLabel is the label of a block without the sign of its letter.
func (it *menuItem) blockLabel() string {
	return strings.ReplaceAll(cmp.Or(it.short, it.label), "&", "")
}
