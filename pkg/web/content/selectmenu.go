package content

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// openMenu is the list of a drop-down that is open. It lies over the page.
type openMenu struct {
	sel   *dom.Node
	hot   *dom.Node // the marked option
	first int       // the first row in view
	at    *dom.Node // for a list of accounts: the field it is at
	pick  func(row *dom.Node)
	*layout.Menu
}

// typeahead is what has been typed to find an option.
type typeahead struct {
	text string
	at   time.Time
}

// MenuOpen reports whether a drop-down's list or a player's menu is open.
func (p *Page) MenuOpen() bool { return p != nil && (p.menu != nil || p.player != nil) }

// MenuRect is where the open list of a select is in the document, and nothing without one.
func (p *Page) MenuRect() (x, y, w, h float64) {
	if p == nil || p.menu == nil || p.menu.Menu == nil {
		return 0, 0, 0, 0
	}
	b := p.menu.Box
	return b.X, b.Y, b.W, b.H
}

// TakesArrows reports whether the arrow keys are for n and not for the page.
func (p *Page) TakesArrows(n *dom.Node) bool {
	if f := p.frames[n]; f != nil && f.page != nil {
		return f.page.TakesArrows(f.focus)
	}
	return p.MenuOpen() || n != nil && (n.Tag == "select" || isRange(n))
}

// CloseMenu closes the list that is open and reports whether there was one.
func (p *Page) CloseMenu() bool {
	if !p.MenuOpen() {
		return false
	}
	p.closePlayerMenu()
	p.menu = nil
	p.boxDirty, p.frameDirty = true, true
	return true
}

func (p *Page) openMenu(sel *dom.Node) {
	p.menu = &openMenu{sel: sel, hot: layout.Chosen(sel)}
	p.menu.first = max(0, layout.MenuIndex(sel, p.menu.hot)-10)
	p.boxDirty, p.frameDirty = true, true
}

// placeMenu puts the open list in the layout that was just made.
func (p *Page) placeMenu() {
	m := p.menu
	if m == nil {
		return
	}
	at := m.sel
	if m.at != nil {
		at = m.at
	}
	b := layout.FindBox(p.lastBox, at)
	if b == nil || b.Style == nil || at.HasAttr("disabled") {
		p.menu = nil
		return
	}
	vh := p.viewportH
	if vh <= 0 {
		vh = css.DefaultViewportH
	}
	y := b.Y + layout.NewIndex(p.lastBox).ShownAt(at, p.view())
	top := p.scrollY
	if y+b.H <= top || y >= top+vh { // the window doesn't show it: the developer tools have a part elsewhere (devtools.RoomTop)
		top = y
	}
	m.Menu = layout.NewMenu(m.sel, b.Style, p.fonts, b.X, y, b.W, b.H, top, top+vh, m.first, m.hot, p.Styles)
	p.lastBox.Children = append(p.lastBox.Children, m.Box)
	layout.Stack(p.lastBox)
}

// menuAt is the row of the open list at a point, and whether the point is in
// the list.
func (p *Page) menuAt(x, y float64) (row *dom.Node, in bool) {
	if p.menu == nil || p.menu.Menu == nil {
		return nil, false
	}
	b := p.menu.Box
	if x < b.X || x >= b.X+b.W || y < b.Y || y >= b.Y+b.H {
		return nil, false
	}
	for _, r := range p.menu.Rows {
		if y >= r.Y && y < r.Y+r.H {
			return r.Node, true
		}
	}
	return nil, true
}

// clickMenu handles a click while a list is open. As in Chrome, the page
// isn't told of it.
func (p *Page) clickMenu(x, y float64) (res ClickResult) {
	res.Handled = true
	row, in := p.menuAt(x, y)
	if in && (row == nil || layout.Disabled(row)) {
		return res
	}
	sel, pick := p.menu.sel, p.menu.pick
	p.CloseMenu()
	res.Changed = true
	if in && pick != nil {
		pick(row)
		p.consumePending(&res)
	} else if in {
		p.choose(sel, row, &res)
	}
	return res
}

// hoverMenu marks the option at a point. in is false if there is no list there.
func (p *Page) hoverMenu(x, y float64) (changed, in bool) {
	row, in := p.menuAt(x, y)
	if !in || row == nil || layout.Disabled(row) || row == p.menu.hot {
		return false, in
	}
	p.menu.hot = row
	p.boxDirty, p.frameDirty = true, true
	return true, true
}

// ScrollMenu scrolls the open list if the point is in it, and closes it if
// it isn't: the page scrolls then.
func (p *Page) ScrollMenu(x, y, dy float64) (took bool) {
	if p.player != nil {
		return p.scrollPlayerMenu(x, y, dy)
	}
	if _, in := p.menuAt(x, y); !in {
		p.CloseMenu()
		return false
	}
	step := 3
	if dy < 0 {
		step = -3
	}
	all := layout.MenuIndex(p.menu.sel, p.menu.Rows[len(p.menu.Rows)-1].Node) + 1
	first := layout.MenuIndex(p.menu.sel, p.menu.Rows[0].Node) + step
	if step > 0 && all == layout.MenuLen(p.menu.sel) {
		return true
	}
	p.menu.first = max(0, first)
	p.boxDirty, p.frameDirty = true, true
	return true
}

// choose makes opt the option of sel, and tells the page if it wasn't.
func (p *Page) choose(sel, opt *dom.Node, res *ClickResult) {
	was := layout.Chosen(sel)
	sel.Choose(opt)
	p.showChosen(sel)
	p.Changed()
	res.Changed = true
	if opt == was {
		return
	}
	p.dispatchSimpleEvent(sel, "input", true)
	p.dispatchSimpleEvent(sel, "change", true)
	p.consumePending(res)
}

// keySelect handles a key for a drop-down that has the focus.
func (p *Page) keySelect(sel *dom.Node, ev KeyInputEvent, res *ClickResult) {
	open := p.menu != nil
	at := layout.Chosen(sel)
	if open {
		at = p.menu.hot
	}
	var opts []*dom.Node
	i := -1
	for _, o := range layout.Options(sel) {
		if o == at {
			i = len(opts)
		}
		if !layout.Disabled(o) {
			opts = append(opts, o)
		}
	}
	if len(opts) == 0 {
		return
	}
	next := i
	switch ev.Key {
	case "ArrowDown", "ArrowRight":
		next++
	case "ArrowUp", "ArrowLeft":
		next--
	case "PageDown":
		next += 10
	case "PageUp":
		next -= 10
	case "Home":
		next = 0
	case "End":
		next = len(opts) - 1
	case "Enter":
		if open {
			hot, pick := p.menu.hot, p.menu.pick
			p.CloseMenu()
			res.Changed = true
			if pick != nil {
				pick(hot)
				p.consumePending(res)
				return
			}
			if hot != nil {
				p.choose(sel, hot, res)
			}
			return
		}
		if layout.IsMenu(sel) {
			p.openMenu(sel)
			res.Changed = true
		}
		return
	default:
		text := ev.Text
		if text == "" && utf8.RuneCountInString(ev.Key) == 1 {
			text = ev.Key
		}
		if text == "" {
			return
		}
		if time.Since(p.typed.at) > time.Second {
			p.typed.text = ""
		}
		if text == " " && p.typed.text == "" {
			ev.Key, ev.Text = "Enter", ""
			p.keySelect(sel, ev, res)
			return
		}
		p.typed.text += strings.ToLower(text)
		p.typed.at = time.Now()
		from := i
		if utf8.RuneCountInString(p.typed.text) == 1 {
			from++ // the next one with that letter
		}
		for k := range opts {
			j := (max(0, from) + k) % len(opts)
			if strings.HasPrefix(strings.ToLower(layout.OptionLabel(opts[j])), p.typed.text) {
				next = j
				break
			}
		}
	}
	next = max(0, min(next, len(opts)-1))
	if next == i {
		return
	}
	if !open {
		p.choose(sel, opts[next], res)
		return
	}
	p.menu.hot = opts[next]
	row, shown := layout.MenuIndex(sel, opts[next]), 1
	if p.menu.Menu != nil {
		shown = len(p.menu.Rows)
	}
	p.menu.first = max(row-shown+1, min(p.menu.first, row))
	p.boxDirty, p.frameDirty = true, true
	res.Changed = true
}
