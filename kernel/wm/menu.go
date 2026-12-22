package wm

import (
	"context"
	"image"
	"image/color"
	"strings"

	"godeep/kernel/font"
	"godeep/kernel/style"
)

// Menus (the system panel, the bar's menus, the cheat sheet, quit) look
// like a page of the Settings window: a bold title, the lines in rounded
// cards, a heading over a card, the line under the pointer tinted when a
// click on it does something. The look is kernel/style's (look.go).
//
// A menu is lines of text. An empty line starts another card; a tab splits
// a line into two columns; a line that ends in a colon, or the first of a
// later group that isn't clickable, is the heading of what follows.

// look is the house look in the theme's colors.
func (t *Theme) look() style.Look {
	return style.LookOf(color.NRGBA(t.Background), color.NRGBA(t.TextFocus), color.NRGBA(t.BarAccent))
}

// card paints a card: its edge and its surface.
func (m *Manager) card(b, clip image.Rectangle) {
	l, s := m.th.look(), m.th.Scale
	rad, line := style.CardRadius*s, max(1, s)
	m.fillRounded(b, b, clip, rad, color.RGBA(l.Edge))
	in := b.Inset(line)
	m.fillRounded(in, in, clip, rad-line, color.RGBA(l.Card))
}

// drawStrong is drawBarText in bold.
func (m *Manager) drawStrong(x, y int, str string, c color.RGBA, clip image.Rectangle) {
	if m.th.Font == nil {
		drawText(m.screen, x, y, str, c, clip)
		return
	}
	m.th.Font.String(m.screen.Pix(), m.screen.Stride(), clip, x, y, str, font.Bold, c)
}

// SetOverlay shows a menu nothing is known about: no line is tinted.
func (m *Manager) SetOverlay(ctx context.Context, title string, lines []string) error {
	return m.SetMenu(ctx, title, lines, nil)
}

// SetMenu shows a menu, centered. hot says which lines a click does
// something on (Options.OverlayClick gets any of them).
func (m *Manager) SetMenu(ctx context.Context, title string, lines []string, hot []bool) error {
	return m.SetMenuAt(ctx, "", title, lines, hot)
}

// SetMenuAt is SetMenu hanging from the bar, under the thing whose click
// command is anchor; centered if the bar has none.
func (m *Manager) SetMenuAt(ctx context.Context, anchor, title string, lines []string, hot []bool) error {
	return m.do(ctx, func() {
		m.overlayMenu, m.overlayAnchor = nil, anchor
		m.overlayTitle = title
		m.overlayLines = append([]string(nil), lines...)
		m.overlayHot = append([]bool(nil), hot...)
		m.overlayOver = -1
		if m.ptrOn {
			m.overlayOver = m.overlayLayout().hot(m, m.ptr)
		}
		m.damage = m.all()
	})
}

type menuRowKind int

const (
	menuItem menuRowKind = iota
	menuHead
	menuNote // a line on its own, not in a card
)

type menuRow struct {
	kind        menuRowKind
	line        int // in overlayLines
	left, right string
	r           image.Rectangle
}

// menuLayout is where everything of the open menu is.
type menuLayout struct {
	box   image.Rectangle
	cards []image.Rectangle
	rows  []menuRow
}

// menuGroups splits a menu's lines at its empty ones. Spaces every line of
// a group starts with are only layout, and go.
func menuGroups(lines []string, hot func(int) bool) [][]menuRow {
	var out [][]menuRow
	var g []menuRow
	end := func() {
		if len(g) == 0 {
			return
		}
		if len(g) == 1 && g[0].right == "" && !hot(g[0].line) {
			g[0].kind = menuNote
		}
		for i := range g {
			r := &g[i]
			first := i == 0 && len(out) > 0 && len(g) > 1
			if !hot(r.line) && r.right == "" && r.kind == menuItem && (strings.HasSuffix(r.left, ":") || first) {
				r.kind, r.left = menuHead, strings.TrimSuffix(r.left, ":")
			}
		}
		indent := -1
		for _, r := range g {
			if n := len(r.left) - len(strings.TrimLeft(r.left, " ")); r.kind == menuItem && n < len(r.left) && (indent < 0 || n < indent) {
				indent = n
			}
		}
		for i := range g {
			if r := &g[i]; r.kind == menuItem {
				r.left = r.left[min(max(0, indent), len(r.left)):]
			} else {
				r.left = strings.TrimSpace(r.left)
			}
		}
		out, g = append(out, g), nil
	}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			end()
			continue
		}
		left, right, _ := strings.Cut(l, "\t")
		g = append(g, menuRow{line: i, left: left, right: right})
	}
	end()
	return out
}

const (
	menuWidth = 720 // dp, one column
	dropWidth = 460 // the same under the bar
)

// BigSize is a page title's size, times the text's.
const BigSize = 1.5

// titleFont is what a menu's title is set in.
func (t *Theme) titleFont() *font.Face {
	if t.Big != nil {
		return t.Big
	}
	return t.Font
}

// overlayLayout places the open menu in the middle of the screen: in one
// column of cards, or in two when one is too tall. What still doesn't fit
// is left out.
func (m *Manager) overlayLayout() menuLayout {
	s := m.th.Scale
	pad, gap := style.PageInset*s, style.RowGap*s
	groups := menuGroups(m.overlayLines, m.overlayIsHot)
	maxH := m.size.Y - m.barHeight() - 24*s
	titleH := m.lineH() + 12*s
	if f := m.th.titleFont(); f != nil {
		titleH = f.Height + 10*s
	}
	headH := m.lineH() + 10*s
	rowH := m.lineH() + 8*s
	inset := 6 * s // above and below a card's rows

	height := func(g []menuRow) int {
		h, items := 0, 0
		for _, r := range g {
			if r.kind == menuHead {
				h += headH
			} else {
				h += rowH
				items++
			}
		}
		if items > 0 {
			h += 2*inset + gap
		}
		return h
	}
	total := 0
	for _, g := range groups {
		total += height(g)
	}
	from := m.barAnchor(m.overlayAnchor)
	colW := min(menuWidth*s, m.size.X-40*s)
	if !from.Empty() {
		colW = min(dropWidth*s, colW)
	}
	cols := 1
	for rowH > m.lineH()+2*s { // closer together before wider
		total = 0
		for _, g := range groups {
			total += height(g)
		}
		if 2*pad+titleH+total <= maxH {
			break
		}
		if cols == 1 && len(groups) > 1 && 2*colW+3*pad <= m.size.X {
			cols = 2
			break
		}
		rowH -= s
	}
	// Two columns: the split that leaves the taller one shortest.
	split, tall := len(groups), total
	if cols == 2 {
		for rowH > m.lineH()+2*s {
			tall, total = 1<<30, 0
			for _, g := range groups {
				total += height(g)
			}
			left := 0
			for i, g := range groups {
				left += height(g)
				if h := max(left, total-left); h < tall {
					split, tall = i+1, h
				}
			}
			if 2*pad+titleH+tall <= maxH {
				break
			}
			rowH -= s
		}
	}
	w := cols*colW + (cols-1)*pad
	if cols == 1 {
		w = colW
	}
	h := min(maxH, 2*pad+titleH+max(0, tall-gap))
	at := image.Pt((m.size.X-w)/2, m.barHeight()+(m.size.Y-m.barHeight()-h)/2)
	if !from.Empty() {
		at = m.dropAt(from, w)
	}
	out := menuLayout{box: image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}}
	x0, x1 := out.box.Min.X+pad, out.box.Max.X-pad
	if cols == 2 {
		x1 = x0 + (w-3*pad)/2
	}
	y := out.box.Min.Y + pad + titleH
	for i, g := range groups {
		if cols == 2 && i == split {
			x0, x1 = x1+pad, out.box.Max.X-pad
			y = out.box.Min.Y + pad + titleH
		}
		card := image.Rectangle{}
		finish := func() {
			if !card.Empty() {
				card.Max.Y = y + inset
				out.cards = append(out.cards, card)
				y, card = card.Max.Y, image.Rectangle{}
			}
		}
		for _, r := range g {
			rh := rowH
			if r.kind == menuHead {
				finish()
				rh = headH
			} else if r.kind == menuItem && card.Empty() {
				card = image.Rect(x0, y, x1, y+1)
				y += inset
			}
			if y+rh > out.box.Max.Y-pad/2 {
				break
			}
			r.r = image.Rect(x0, y, x1, y+rh)
			out.rows = append(out.rows, r)
			y += rh
		}
		finish()
		y += gap
	}
	return out
}

func (m *Manager) overlayIsHot(line int) bool { return line < len(m.overlayHot) && m.overlayHot[line] }

// at is the line at p, or -1.
func (l menuLayout) at(p image.Point) int {
	for _, r := range l.rows {
		if p.In(r.r) {
			return r.line
		}
	}
	return -1
}

// hot is the clickable line at p, or -1.
func (l menuLayout) hot(m *Manager, p image.Point) int {
	if i := l.at(p); i >= 0 && m.overlayIsHot(i) {
		return i
	}
	return -1
}

// overlayHover follows the pointer over the open menu.
func (m *Manager) overlayHover(p image.Point) {
	if m.overlayMenu != nil {
		m.overlayMenu.hover(m, p)
		return
	}
	if m.overlayTitle == "" || len(m.overlayHot) == 0 {
		return
	}
	l := m.overlayLayout()
	over := l.hot(m, p)
	if over == m.overlayOver {
		return
	}
	for _, r := range l.rows {
		if r.line == over || r.line == m.overlayOver {
			m.damage = m.damage.Union(r.r)
		}
	}
	m.overlayOver = over
}

func (m *Manager) handleOverlayClick(p image.Point) {
	if m.opt.OverlayClick == nil {
		return
	}
	if m.overlayMenu != nil {
		m.opt.OverlayClick(m.overlayMenu.click(m, p))
		return
	}
	l := m.overlayLayout()
	if !p.In(l.box) {
		m.opt.OverlayClick(-1)
	} else if i := l.at(p); i >= 0 {
		m.opt.OverlayClick(i)
	}
}

// menuBox paints a menu's box, a window's border and corners round a page,
// and returns what of clip is inside it.
func (m *Manager) menuBox(box, clip image.Rectangle) image.Rectangle {
	th := m.th
	rad, bd := max(th.CornerRadius, style.CardRadius*th.Scale), max(1, th.BorderW)
	focus2 := th.BorderFocus2
	if focus2.A == 0 {
		focus2 = th.BorderFocus
	}
	m.fillGradientRounded(box, clip, th.BorderFocus, focus2, rad)
	in := box.Inset(bd)
	m.fillRounded(in, in, clip, rad-bd, color.RGBA(th.look().Page))
	return clip.Intersect(in)
}

func (m *Manager) drawOverlay(clip image.Rectangle) {
	if m.overlayMenu != nil {
		m.overlayMenu.draw(m, clip)
		return
	}
	th, s := m.th, m.th.Scale
	l := m.overlayLayout()
	if !l.box.Overlaps(clip) {
		return
	}
	look := th.look()
	clip = m.menuBox(l.box, clip)

	pad, inset := style.PageInset*s, style.CardInset*s
	text, muted := color.RGBA(look.Text), color.RGBA(look.Muted)
	if f := th.titleFont(); f != nil {
		f.String(m.screen.Pix(), m.screen.Stride(), clip, l.box.Min.X+pad, l.box.Min.Y+pad,
			fitText(m.overlayTitle, l.box.Dx()-2*pad, f.Width), font.Bold, text)
	} else {
		m.drawStrong(l.box.Min.X+pad, l.box.Min.Y+pad, fitText(m.overlayTitle, l.box.Dx()-2*pad, m.textWidth), text, clip)
	}
	for _, c := range l.cards {
		m.card(c, clip)
	}
	for _, r := range l.rows {
		if !r.r.Overlaps(clip) {
			continue
		}
		y := r.r.Min.Y + (r.r.Dy()-m.lineH())/2
		switch r.kind {
		case menuHead:
			m.drawStrong(r.r.Min.X, r.r.Max.Y-m.lineH()-2*s, fitText(strings.ToUpper(r.left), r.r.Dx(), m.textWidth), muted, clip)
			continue
		case menuNote:
			m.drawBarText(r.r.Min.X+2*s, y, fitText(r.left, r.r.Dx(), m.textWidth), muted, clip)
			continue
		}
		if r.line == m.overlayOver {
			b := image.Rect(r.r.Min.X+4*s, r.r.Min.Y, r.r.Max.X-4*s, r.r.Max.Y)
			m.fillRounded(b, b, clip, style.ButtonRadius*s, color.RGBA(look.Tint))
		}
		x, w := r.r.Min.X+inset, r.r.Dx()-2*inset
		if r.right == "" {
			m.drawBarText(x, y, fitText(r.left, w, m.textWidth), text, clip)
			continue
		}
		col := w * 38 / 100
		if over := m.textWidth(r.left) + 2*m.textWidth(" "); over > col { // a long name pushes its details along
			col = min(over, w*7/10)
		}
		m.drawBarText(x, y, fitText(r.left, col-m.textWidth(" "), m.textWidth), text, clip)
		m.drawBarText(x+col, y, fitText(r.right, w-col, m.textWidth), muted, clip)
	}
}
