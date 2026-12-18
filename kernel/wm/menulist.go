package wm

import (
	"context"
	"image"
	"image/color"

	"godeep/kernel/font"
	"godeep/kernel/style"
)

// Item menus: a menu hanging from the bar (macOS mode) or a list in the
// middle of the screen with what was typed above it (Omarchy mode). The
// desktop owns the menu's tree, its keyboard and what an item does; this
// draws one level of it and reports clicks (Options.OverlayClick with the
// item's index).

// MenuItem is a line of an item menu.
type MenuItem struct {
	Icon  string // a Nerd Font glyph; "" leaves its column out unless another item has one
	Label string
	Key   string // the shortcut, at the right
	Sub   bool   // opens another menu
	Check bool
	Off   bool // can't be chosen: what a dropdown says about itself
	Rule  bool // a line between groups; nothing else is drawn
}

// Menu is one level of an item menu.
type Menu struct {
	Title  string // above the items, if the menu is centered; also its name
	Typed  string // what filters the items
	Filter bool   // show a field with Typed in it
	Items  []MenuItem
	Sel    int    // the chosen item, or -1
	Anchor string // the bar command it hangs from; "": centered
	Here   bool        // a right click's menu: it opens at At, on the screen
	At     image.Point
}

type menuList struct {
	Menu
	top int // the first item shown, when they don't all fit
}

// SetItems shows an item menu.
func (m *Manager) SetItems(ctx context.Context, menu Menu) error {
	return m.do(ctx, func() {
		top := 0
		if o := m.overlayMenu; o != nil && o.Title == menu.Title {
			top = o.top
		}
		m.overlayMenu = &menuList{Menu: menu, top: top}
		m.overlayTitle = menu.Title
		if m.overlayTitle == "" {
			m.overlayTitle = "Menu"
		}
		m.overlayLines, m.overlayHot, m.overlayOver = nil, nil, -1
		m.overlayAnchor = menu.Anchor
		m.damage = m.all()
	})
}

// dropAt is where a menu of width w goes to hang from r in the bar.
func (m *Manager) dropAt(r image.Rectangle, w int) image.Point {
	pad := 4 * m.th.Scale
	return image.Pt(max(pad, min(r.Min.X, m.size.X-w-pad)), m.barHeight()+pad)
}

type itemPlace struct {
	i int
	r image.Rectangle
}

// place lays the menu out: its box, the field, and the items shown.
func (l *menuList) place(m *Manager) (box, field image.Rectangle, items []itemPlace) {
	s := m.th.Scale
	from := m.barAnchor(l.Anchor)
	pad, row, rule := 6*s, m.lineH()+8*s, 9*s
	w, icons := 0, l.iconWidth(m)
	for _, it := range l.Items {
		n := m.textWidth(it.Label) + icons
		if it.Key != "" {
			n += m.textWidth(it.Key) + 28*s
		}
		w = max(w, n)
	}
	w += 2*pad + 2*style.CardInset*s + 2*m.textWidth("✓ ")
	least, head := 200*s, 0
	if from.Empty() && !l.Here {
		least, pad, head = 380*s, 10*s, m.lineH()+16*s
		row += 4 * s
	}
	w = min(max(w, least), m.size.X-16*s)
	height := func(i int) int {
		if l.Items[i].Rule {
			return rule
		}
		return row
	}
	room := m.size.Y - m.barHeight() - 24*s - 2*pad - head
	if from.Empty() && !l.Here {
		room = min(room, 14*row)
	}
	// Keep the chosen item among those shown.
	l.top = max(0, min(l.top, len(l.Items)-1))
	if l.Sel >= 0 && l.Sel < l.top {
		l.top = l.Sel
	}
	for l.Sel >= l.top && l.Sel < len(l.Items) {
		h := 0
		for i := l.top; i <= l.Sel; i++ {
			h += height(i)
		}
		if h <= room || l.top == l.Sel {
			break
		}
		l.top++
	}
	h, last := 0, l.top
	for last < len(l.Items) && h+height(last) <= room {
		h += height(last)
		last++
	}
	for l.top > 0 && h+height(l.top-1) <= room { // no room left empty below
		l.top--
		h += height(l.top)
	}
	total := 2*pad + head + h
	at := image.Pt((m.size.X-w)/2, m.barHeight()+(m.size.Y-m.barHeight()-total)/3)
	switch {
	case l.Here: // its corner at the pointer, as on a Mac, moved in if it doesn't fit
		at = l.At
		if at.X+w > m.size.X-pad {
			at.X = max(pad, at.X-w)
		}
		if at.Y+total > m.size.Y-pad {
			at.Y = max(m.barHeight()+pad, m.size.Y-pad-total)
		}
		at.Y = max(at.Y, m.barHeight()+pad)
	case !from.Empty():
		at = m.dropAt(from, w)
	}
	box = image.Rectangle{Min: at, Max: at.Add(image.Pt(w, total))}
	if head > 0 {
		field = image.Rect(box.Min.X+pad, box.Min.Y+pad, box.Max.X-pad, box.Min.Y+pad+head-6*s)
	}
	y := box.Min.Y + pad + head
	for i := l.top; i < last; i++ {
		items = append(items, itemPlace{i, image.Rect(box.Min.X+pad, y, box.Max.X-pad, y+height(i))})
		y += height(i)
	}
	return box, field, items
}

func (l *menuList) iconWidth(m *Manager) int {
	for _, it := range l.Items {
		if it.Icon != "" {
			return m.textWidth("MMM")
		}
	}
	return 0
}

func (l *menuList) can(i int) bool {
	return i >= 0 && i < len(l.Items) && !l.Items[i].Off && !l.Items[i].Rule
}

// click is what OverlayClick gets for p: the item, -1 outside the menu, -2
// for a place in it that does nothing.
func (l *menuList) click(m *Manager, p image.Point) int {
	box, _, items := l.place(m)
	if !p.In(box) {
		return -1
	}
	for _, it := range items {
		if p.In(it.r) && l.can(it.i) {
			return it.i
		}
	}
	return -2
}

func (l *menuList) hover(m *Manager, p image.Point) {
	if i := l.click(m, p); i >= 0 && i != l.Sel {
		box, _, _ := l.place(m)
		l.Sel = i
		m.damage = m.damage.Union(box)
	}
}

// MenuSel is the item chosen now: the pointer moves it as the keys do.
func (m *Manager) MenuSel(ctx context.Context) int {
	sel := -1
	_ = m.do(ctx, func() {
		if m.overlayMenu != nil {
			sel = m.overlayMenu.Sel
		}
	})
	return sel
}

func (l *menuList) draw(m *Manager, clip image.Rectangle) {
	box, field, items := l.place(m)
	if !box.Overlaps(clip) {
		return
	}
	th, s := m.th, m.th.Scale
	look := th.look()
	clip = m.menuBox(box, clip)
	text, muted, accent := color.RGBA(look.Text), color.RGBA(look.Muted), color.RGBA(look.Accent)
	inset := style.CardInset * s
	if !field.Empty() {
		m.card(field, clip)
		str, c := l.Title, muted
		if l.Typed != "" {
			str, c = l.Typed, text
		} else if l.Filter {
			str += "…"
		}
		y := field.Min.Y + (field.Dy()-m.lineH())/2
		m.drawBarText(field.Min.X+inset, y, fitText(str, field.Dx()-2*inset, m.textWidth), c, clip)
		if l.Filter && l.Typed != "" {
			x := field.Min.X + inset + m.textWidth(l.Typed) + s
			m.fillRounded(image.Rect(x, y, x+2*s, y+m.lineH()), image.Rect(x, y, x+2*s, y+m.lineH()), clip, 0, accent)
		}
	}
	icons, tick := l.iconWidth(m), 0
	if field.Empty() { // a dropdown keeps a column for ✓, as macOS does
		tick = m.textWidth("✓ ")
	}
	for _, p := range items {
		it, r := l.Items[p.i], p.r
		if !r.Overlaps(clip) {
			continue
		}
		if it.Rule {
			y := (r.Min.Y + r.Max.Y) / 2
			line := image.Rect(r.Min.X+inset, y, r.Max.X-inset, y+max(1, s))
			m.fillRounded(line, line, clip, 0, color.RGBA(look.Edge))
			continue
		}
		fg, side := text, muted
		if it.Off {
			fg = muted
		}
		if p.i == l.Sel && l.can(p.i) {
			m.fillRounded(r, r, clip, style.ButtonRadius*s, accent)
			fg, side = color.RGBA(look.OnAccent), color.RGBA(look.OnAccent)
		}
		x, y := r.Min.X+inset, r.Min.Y+(r.Dy()-m.lineH())/2
		right := r.Max.X - inset
		mark := it.Key
		if it.Sub {
			mark = "›"
		}
		if it.Check && tick > 0 {
			m.drawBarText(x, y, "✓", fg, clip)
		} else if it.Check {
			mark = "✓"
		}
		x += tick
		if it.Icon != "" {
			m.drawIcon(x, y, it.Icon, fg, clip)
		}
		x += icons
		if mark != "" {
			right -= m.textWidth(mark)
			m.drawBarText(right, y, mark, side, clip)
			right -= 2 * s
		}
		m.drawBarText(x, y, fitText(it.Label, right-x, m.textWidth), fg, clip)
	}
}

// drawIcon draws a glyph, if the font has it.
func (m *Manager) drawIcon(x, y int, icon string, c color.RGBA, clip image.Rectangle) {
	if f := m.th.Font; f != nil && f.Has([]rune(icon)[0]) {
		f.String(m.screen.Pix(), m.screen.Stride(), clip, x, y, icon, font.Regular, c)
	}
}
