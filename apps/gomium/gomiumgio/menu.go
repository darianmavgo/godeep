package gomiumgio

import (
	"image"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The menus of the window, as views::MenuController has them.

type menuItem struct {
	label string   // & is before its letter
	keys  string   // the shortcut, as Windows has it
	icon  string   // of chromeicons.go
	site  string   // the address whose site's icon it has
	line  bool     // a line above it
	off   bool     // it does nothing now
	check bool     // it can have a tick
	on    bool     // it has it
	own   bool     // the label has a page's words, which keep their case
	title bool     // a heading over the next ones
	zoom  bool     // the row with the zoom and the full screen
	part  menuPart // where it is in the menu under ⋮
	tall  bool     // the first row there
	also  string   // other words that find it, with commas
	short string   // the label of a block in the menu under ⋮, if another

	second string   // what is found has a second line,
	bold   [][2]int // and parts of the label in bold

	sub func() []menuItem // it opens these beside it
	act func(gtx layout.Context)
}

// dead is whether nothing happens when it is chosen.
func (it *menuItem) dead() bool { return it.off || it.title || it.zoom }

// menuState is the open menu, none when items is empty.
type menuState struct {
	items  []menuItem
	clicks []widget.Clickable
	at     image.Point   // its top left corner; X < 0: from the right edge
	w      unit.Dp       // 0: as wide as its items
	scrim  int           // the tag of everything around it
	hot    int           // the item that keys or the mouse have marked, or -1
	chosen int           // the item that the mouse was let go on, and 1
	mods   key.Modifiers // that the item was chosen with
	of     *holdButton   // it is open for that
	still  func() bool   // if set, whether what the menu is for is still there
	area   image.Rectangle
	gone   func() // if set, hears once that the menu is shut

	child *menuState // the menu that is open beside the item from
	from  int
	over  int       // the item under the mouse, or -1
	since time.Time // since when; zero once it was heeded

	icons   []tabIcon
	rows    []image.Rectangle // of the items, in the window
	wheel   int
	scroll  int // how far a menu that is taller than the window is moved
	reveal  bool
	zoomBtn [3]widget.Clickable // smaller, larger, full screen

	cards bool       // it is that under ⋮ (appmenulook.go)
	all   []menuItem // of which, while something is searched for, items has not all
	found bool       // items is what was found
	input widget.Editor
	wipe  widget.Clickable
}

const (
	subMenuDelay   = 400 * time.Millisecond // MenuConfig::show_delay
	subMenuOverlap = unit.Dp(3)             // submenu_horizontal_overlap
	overRow        = 0x1c                   // the alpha of the row under the mouse
	menuPad        = unit.Dp(13)
)

func (m *menuState) show(at image.Point, w unit.Dp, items []menuItem) {
	m.shut()
	m.fill(items)
	m.at, m.w, m.still, m.of, m.mods, m.cards = at, w, nil, nil, 0, false
}

func (m *menuState) fill(items []menuItem) {
	for i := range items {
		if !items[i].own {
			items[i].label = menuCase(items[i].label)
		}
	}
	m.items, m.hot, m.over, m.child, m.scroll, m.chosen = items, -1, -1, nil, 0, 0
	m.clicks = make([]widget.Clickable, len(items))
	m.icons = make([]tabIcon, len(items))
	m.rows = make([]image.Rectangle, len(items))
}

func (m *menuState) shut() {
	m.items, m.child = nil, nil
	if gone := m.gone; gone != nil {
		m.gone = nil
		gone()
	}
}

// last is the innermost open menu: keys are for it.
func (m *menuState) last() *menuState {
	for m.child != nil {
		m = m.child
	}
	return m
}

// open shows the menu of the i-th item beside it.
func (m *menuState) open(i int) {
	if m.child != nil && m.from == i {
		return
	}
	items := m.items[i].sub()
	if len(items) == 0 {
		items = []menuItem{{label: "(empty)", off: true}}
	}
	m.child, m.from, m.hot = &menuState{}, i, i
	m.child.fill(items)
}

// step marks the next item that does something, from from on.
func (m *menuState) step(from, by int) {
	n := len(m.items)
	for i := 1; i <= n; i++ {
		if k := ((from+i*by)%n + n) % n; !m.items[k].dead() {
			m.hot, m.reveal = k, true
			return
		}
	}
}

// rest heeds where the mouse is: an item under it is marked, and when the
// mouse has rested there its menu opens and that of another closes.
func (m *menuState) rest(gtx layout.Context) {
	over := -1
	for i := range m.clicks {
		if m.clicks[i].Hovered() {
			over = i
		}
	}
	if over != m.over {
		m.over, m.since = over, gtx.Now
		switch {
		case over >= 0 && !m.items[over].dead():
			m.hot = over
		case m.child != nil:
			m.hot = m.from
		default:
			m.hot = -1
		}
	}
	if over < 0 || m.since.IsZero() || (m.child == nil || m.from == over) && m.items[over].sub == nil {
		return
	}
	if at := m.since.Add(subMenuDelay); gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
		return
	}
	m.since = time.Time{}
	if m.child != nil && m.from != over {
		m.child = nil
	}
	if it := &m.items[over]; it.sub != nil && !it.off {
		m.open(over)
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
		if i > 0 && slices.Contains([]string{"in", "to", "for", "and"}, w) {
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
		if w.finder.open {
			w.finder.open = false
		} else {
			w.showFinder()
		}
	}
	if t.menuBtn.Clicked(gtx) {
		w.showApp(gtx)
		w.menu.still = func() bool { return w.tab() == t }
	}
	m := &w.menu
	if len(m.items) == 0 {
		return
	}
	shut := func() { // before what the item does, which may give the focus to something else
		m.shut()
		if gtx.Focused(&m.scrim) || m.cards && gtx.Focused(&m.input) {
			gtx.Execute(key.FocusCmd{Tag: &w.tab().web.viewTag})
		}
	}
	if m.still != nil && !m.still() {
		shut()
		return
	}
	inField := m.cards && gtx.Focused(&m.input)
	if m.still != nil && !gtx.Focused(&m.scrim) && !inField {
		gtx.Execute(key.FocusCmd{Tag: &m.scrim}) // what is typed isn't for the page now
	}
	take := func(l *menuState, i int) {
		it := l.items[i]
		if it.sub != nil {
			l.open(i)
			return
		}
		shut()
		it.act(gtx)
	}
	if m.cards {
		w.appFieldEvents(gtx, func(i int) { take(m, i) }, shut)
	}
	if i := m.chosen - 1; i >= 0 {
		m.chosen, m.mods = 0, 0
		take(m, i)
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
			shut()
			if e.Buttons.Contain(pointer.ButtonSecondary) { // it opens another
				t.repost(gtx, e.Position.Round(), e.Modifiers)
				return
			}
		case key.Event:
			if e.State != key.Press || inField {
				continue
			}
			l := m.last()
			enter := func(i int) {
				if take(l, i); l.child != nil {
					l.child.step(-1, 1)
				}
			}
			switch e.Name {
			case key.NameEscape:
				if l == m {
					shut()
				} else {
					m.back()
				}
			case key.NameLeftArrow:
				if l != m {
					m.back()
				}
			case key.NameRightArrow:
				if l.hot >= 0 && l.items[l.hot].sub != nil {
					enter(l.hot)
				}
			case key.NameDownArrow:
				l.step(l.hot, 1)
			case key.NameUpArrow:
				l.step(max(l.hot, 0), -1)
			case key.NameHome:
				l.step(-1, 1)
			case key.NameEnd:
				l.step(0, -1)
			case key.NameReturn, key.NameEnter, key.NameSpace:
				if l.hot >= 0 {
					m.mods = e.Modifiers
					enter(l.hot)
				}
			default:
				l.letter(e.Name, enter)
			}
		}
	}
	for l := m; l != nil && len(m.items) > 0; l = l.child {
		for i := range l.items {
			if c, ok := l.clicks[i].Update(gtx); ok && !l.items[i].dead() {
				m.mods = c.Modifiers
				if take(l, i); len(m.items) == 0 {
					return
				}
			}
		}
		if l.zoomBtn[0].Clicked(gtx) {
			t.ZoomOut()
		}
		if l.zoomBtn[1].Clicked(gtx) {
			t.ZoomIn()
		}
		if l.zoomBtn[2].Clicked(gtx) {
			shut()
			w.toggleFull()
			return
		}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &l.wheel, Kinds: pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok && e.Scroll.Y != 0 && l.child == nil {
				l.scroll += int(e.Scroll.Y)
			}
		}
		l.rest(gtx)
	}
}

// back closes the innermost menu.
func (m *menuState) back() {
	for m.child != nil && m.child.child != nil {
		m = m.child
	}
	m.child, m.hot = nil, m.from
	m.since = time.Time{} // the mouse that rests there doesn't open it again
}

// letter does what the item with that letter does. If there are more, it marks
// the next of them.
func (m *menuState) letter(name key.Name, take func(int)) {
	var with []int
	for i, it := range m.items {
		if _, l := mnemonic(it.label); l != 0 && !it.dead() && strings.ToLower(string(name)) == string(l) {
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

// layoutMenu draws the open menus with the sizes of Chromium's MenuConfig.
func (w *Window) layoutMenu(gtx layout.Context) {
	m := &w.menu
	if len(m.items) == 0 {
		return
	}
	all := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.scrim)
	all.Pop()
	if !m.cards {
		w.layoutLevel(gtx, m, nil)
		return
	}
	w.layoutCards(gtx, m)
	if m.child != nil {
		w.layoutLevel(gtx, m.child, m)
	}
}

func (w *Window) layoutLevel(gtx layout.Context, m, parent *menuState) {
	row, pad, line, side, gap, box := gtx.Dp(28), gtx.Dp(menuPad), gtx.Dp(17), gtx.Dp(22), gtx.Dp(14), gtx.Dp(16)
	if parent != nil && w.menu.cards {
		row, side, gap = gtx.Dp(appRowH), gtx.Dp(20), gtx.Dp(12)
	}
	left, keys, text := side, 0, 0
	sz := image.Pt(0, 2*pad)
	for _, it := range m.items {
		if it.keys != "" {
			keys = max(keys, w.labelWidth(gtx, keysText(it.keys), 12)+gtx.Dp(16))
		}
		if it.sub != nil {
			keys = max(keys, box+gtx.Dp(8))
		}
		if it.check || it.icon != "" || it.site != "" {
			left = side + box + gap
		}
		label, _ := mnemonic(it.label)
		text = max(text, w.labelWidth(gtx, label, 12))
		sz.Y += row
		if it.line {
			sz.Y += line
		}
	}
	if sz.X = gtx.Dp(m.w); m.w == 0 {
		sz.X = left + text + keys + side + gtx.Dp(8)
	}
	room := gtx.Constraints.Max
	sz.X = min(sz.X, room.X)
	tall := sz.Y
	sz.Y = min(sz.Y, room.Y)
	m.scroll = max(0, min(m.scroll, tall-sz.Y))
	at := m.at
	if parent != nil { // beside the item, or on the other side if there is no room
		lap := gtx.Dp(subMenuOverlap)
		at = image.Pt(parent.area.Max.X-lap, parent.rows[parent.from].Min.Y-pad)
		if at.X+sz.X > room.X {
			if to := parent.area.Min.X + lap - sz.X; to >= 0 {
				at.X = to
			}
		}
	} else if at.X < 0 {
		at.X += room.X - sz.X
	}
	// Where there is no room below the mouse it opens above it, and it never
	// leaves the window.
	if parent == nil && m.w == 0 && m.at.X >= 0 && at.Y+sz.Y > room.Y && at.Y >= sz.Y {
		at.Y -= sz.Y
	}
	at.X = max(0, min(at.X, room.X-sz.X))
	at.Y = max(0, min(at.Y, room.Y-sz.Y))
	m.area = image.Rectangle{Min: at, Max: at.Add(sz)}

	place := op.Offset(at).Push(gtx.Ops)
	softShadow(gtx, sz, gtx.Dp(appRound))
	rrect(gtx, sz, gtx.Dp(appRound), w.appColors().bg)
	inside := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(appRound)).Push(gtx.Ops)
	y, right := pad-m.scroll, sz.X-side
	for i, it := range m.items {
		if it.line {
			fillAt(gtx, w.pal.rule, image.Rect(0, y+line/2, sz.X, y+line/2+1))
			y += line
		}
		m.rows[i] = image.Rect(0, y, sz.X, y+row).Add(at)
		if m.reveal && m.hot == i {
			m.reveal = false
			if over := y + row + pad - sz.Y; over > 0 {
				m.scroll += over
				gtx.Execute(op.InvalidateCmd{})
			} else if y < pad {
				m.scroll += y - pad
				gtx.Execute(op.InvalidateCmd{})
			}
		}
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		y += row
		igtx := gtx
		igtx.Constraints = layout.Exact(image.Pt(sz.X, row))
		label, _ := mnemonic(it.label)
		if it.title {
			in := op.Offset(image.Pt(side, row/2-gtx.Dp(8))).Push(gtx.Ops)
			w.weighed(gtx, label, 12, font.Medium, w.pal.ink)
			in.Pop()
			st.Pop()
			continue
		}
		m.clicks[i].Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			ink, dim := w.pal.ink, w.pal.dim
			if it.off {
				ink = withAlpha(ink, 0x61) // 38 %
				dim = ink
			}
			if m.hot == i && !it.dead() {
				fill(gtx, over(w.appColors().bg, w.pal.ink, overRow), gtx.Constraints.Max)
			}
			mid := image.Pt(side+box/2, row/2)
			switch {
			case it.on:
				drawIcon(gtx, "check", mid, box, ink)
			case it.icon != "":
				drawIcon(gtx, it.icon, mid, box, dim)
			case it.site != "":
				w.drawSite(gtx, &m.icons[i], w.barIcon(it.site), image.Pt(side, (row-box)/2), box)
			}
			w.labelMid(gtx, label, 12, ink, image.Rect(left, 0, right-keys+gtx.Dp(8), row))
			if it.sub != nil {
				drawIcon(gtx, "arrow", image.Pt(right-box/2, row/2), box, dim)
			} else if it.keys != "" {
				keys := w.labelWidth(gtx, keysText(it.keys), 12)
				w.labelMid(gtx, keysText(it.keys), 12, dim, image.Rect(right-keys, 0, right, row))
			}
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
		st.Pop()
	}
	wheel := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.wheel)
	wheel.Pop()
	inside.Pop()
	place.Pop()
	if m.child != nil {
		w.layoutLevel(gtx, m.child, m)
	}
}
