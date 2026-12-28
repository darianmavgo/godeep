package content

import (
	_ "embed"
	"encoding/json"
	"html"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// playerMenu is the menu of a video or sound with controls that is open. As
// media.js knows how the element plays, it tells what is in the menu, and is
// told what the person takes.
type playerMenu struct {
	at    *dom.Node
	id    int
	page  *Page // the menu, laid out as a page of its own
	list  *dom.Node
	items []*dom.Node
	hot   int  // the marked item
	keys  bool // it was marked with a key
	fresh bool // the marked item isn't in view yet
}

type playerMenuItem struct {
	Label string // what it says
	Sub   string // in small, below
	Icon  string // before it
	On    bool   // it has a tick
	Value string // what media.js calls it
}

//go:embed playermenu.css
var playerMenuCSS string

var playerMenuIcons = map[string]string{
	"back":     "M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z",
	"speed":    "M13.05 9.79L10 7.5v9l3.05-2.29L16 12l-2.95-2.21zM11 4.07V2.05c-2.01.2-3.84 1-5.32 2.21L7.1 5.69A7.941 7.941 0 0111 4.07zM5.69 7.1L4.26 5.68A9.949 9.949 0 002.05 11h2.02c.18-1.46.76-2.79 1.62-3.9zM4.07 13H2.05c.2 2.01 1 3.84 2.21 5.32l1.43-1.43A7.868 7.868 0 014.07 13zm1.61 6.74A9.981 9.981 0 0011 21.95v-2.02a7.941 7.941 0 01-3.9-1.62l-1.42 1.43zM22 12c0 5.16-3.92 9.42-8.95 9.95v-2.02C16.97 19.41 20 16.05 20 12s-3.03-7.41-6.95-7.93V2.05C18.08 2.58 22 6.84 22 12z",
	"captions": "M19 4H5c-1.11 0-2 .9-2 2v12c0 1.1.89 2 2 2h14c1.1 0 2-.9 2-2V6c0-1.1-.9-2-2-2zm-8 7H9.5v-.5h-2v3h2V13H11v1c0 .55-.45 1-1 1H7c-.55 0-1-.45-1-1v-4c0-.55.45-1 1-1h3c.55 0 1 .45 1 1v1zm7 0h-1.5v-.5h-2v3h2V13H18v1c0 .55-.45 1-1 1h-3c-.55 0-1-.45-1-1v-4c0-.55.45-1 1-1h3c.55 0 1 .45 1 1v1z",
	"float":    "M19 11h-8v6h8v-6zm4 8V4.98C23 3.88 22.1 3 21 3H3c-1.1 0-2 .88-2 1.98V19c0 1.1.9 2 2 2h18c1.1 0 2-.9 2-2zm-2 .02H3V4.97h18v14.05z",
	"tick":     "M9,16.2L4.8,12l-1.4,1.4L9,19L21,7l-1.4-1.4L9,16.2z",
}

func playerMenuIcon(name string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="` + playerMenuIcons[name] + `"/></svg>`
}

// showPlayerMenu opens the menu of n with items, which is JSON. A list to pick
// from has a way back above it.
func (p *Page) showPlayerMenu(n *dom.Node, id int, items string, pick bool) {
	again := p.playerShut == n && !pick
	p.playerShut = nil
	keys := p.player != nil && p.player.keys
	p.closePlayerMenu()
	var list []playerMenuItem
	if n == nil || again || json.Unmarshal([]byte(items), &list) != nil || len(list) == 0 {
		return
	}
	class := n.Tag
	if st := p.Styles[n]; st != nil && st.UsedDarkScheme {
		class += " dark"
	}
	var b strings.Builder
	b.WriteString("<!doctype html><style>" + playerMenuCSS + "</style><body class='" + class + "'><div id=list>")
	hot := 0
	if pick {
		b.WriteString("<div class='item head' data-v=back>" + playerMenuIcon("back") + "Options</div>")
	}
	for i, it := range list {
		label, value := html.EscapeString(it.Label), html.EscapeString(it.Value)
		if pick {
			tick := ""
			if it.On {
				tick, hot = playerMenuIcon("tick"), i+1
			}
			b.WriteString("<div class='item pick' data-v='" + value + "'><span>" + label + "</span><b>" + tick + "</b></div>")
			continue
		}
		two, sub := "", ""
		if it.Sub != "" {
			two, sub = " class=two", "<span class=sub>"+html.EscapeString(it.Sub)+"</span>"
		}
		b.WriteString("<div class='item main' data-v='" + value + "'>" + playerMenuIcon(it.Icon) + "<div" + two + "><span>" + label + "</span>" + sub + "</div></div>")
	}
	page, err := LoadHTMLWithOptions(p.ctxOrBG(), "about:blank", b.String(), Options{ViewportWidth: p.viewportW, ViewportHeight: p.viewportH, NoJS: true})
	if err != nil {
		return
	}
	m := &playerMenu{at: n, id: id, page: page, list: page.Doc.ByID("list"), keys: keys, fresh: true}
	for _, c := range m.list.Children {
		if c.Type == dom.TypeElement {
			m.items = append(m.items, c)
		}
	}
	p.player = m
	m.mark(hot)
	p.boxDirty, p.frameDirty = true, true
}

func (p *Page) closePlayerMenu() bool {
	if p.player == nil {
		return false
	}
	_ = p.player.page.Close()
	p.player = nil
	p.boxDirty, p.frameDirty = true, true
	return true
}

// mark makes the item at i the marked one.
func (m *playerMenu) mark(i int) {
	m.hot = i
	for k, n := range m.items {
		class := strings.TrimSuffix(strings.TrimSuffix(n.Get("class"), " ring"), " hot")
		if k == i {
			if class += " hot"; m.keys {
				class += " ring"
			}
		}
		n.SetAttr("class", class)
	}
}

// placePlayerMenu puts the menu in the layout that was just made: its corner is
// a little inside of the button's.
func (p *Page) placePlayerMenu() {
	m := p.player
	if m == nil {
		return
	}
	at := layout.FindBox(p.lastBox, m.at)
	var button *layout.MediaPart
	if at != nil && layout.HasControls(m.at) {
		for _, part := range at.MediaParts(at.ContentW, at.ContentH) {
			if part.Kind == "menu" {
				button = &part
			}
		}
	}
	if button == nil {
		p.closePlayerMenu()
		return
	}
	const in = 4
	right := at.X + at.BorderW[3] + at.Pad[3] + button.X + button.W - in
	bottom := at.Y + layout.NewIndex(p.lastBox).ShownAt(m.at, p.view()) + at.BorderW[0] + at.Pad[0] + button.Y + button.H - in
	vw := p.viewportW
	m.page.SetViewport(vw, p.viewportH)
	lay := func(left, top float64) *layout.Box {
		num := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
		m.list.SetAttr("style", "left:"+num(left)+"px;top:"+num(top)+"px")
		m.page.RefreshStyles()
		m.page.boxDirty = true
		return layout.NewIndex(m.page.LayoutBox(vw, nil)).Box(m.list)
	}
	box := lay(0, 0)
	if box == nil {
		return
	}
	left, top := right-box.W, bottom-box.H
	if m.fresh { // a list opens with what is picked in its middle
		m.fresh = false
		if _, y, _, h, ok := m.page.Rect(m.items[m.hot]); ok {
			m.page.ScrollElement(m.list, 0, max(0, y+h/2-box.H/2))
		}
	}
	if box = lay(left, top); box != nil {
		layout.PutOver(p.lastBox, box)
	}
}

// itemAt is the item of the menu at a point, or -1, and whether the point is in
// the menu.
func (m *playerMenu) itemAt(x, y float64) (i int, in bool) {
	for n := m.page.HitTest(x, y); n != nil; n = n.Parent {
		for i, it := range m.items {
			if n == it {
				return i, true
			}
		}
		if n == m.list {
			return -1, true
		}
	}
	return -1, false
}

// pressPlayerMenu handles a press of the mouse while the menu is open. One
// outside closes it, and the page gets that too.
func (p *Page) pressPlayerMenu(x, y float64) (res ClickResult, took bool) {
	i, in := p.player.itemAt(x, y)
	if !in {
		p.playerShut = p.player.at
		p.closePlayerMenu()
		return res, false
	}
	res.Handled = true
	if i >= 0 {
		p.takePlayerItem(i, &res)
	}
	return res, true
}

func (p *Page) takePlayerItem(i int, res *ClickResult) {
	m := p.player
	value := m.items[i].Get("data-v")
	keys := m.keys
	p.closePlayerMenu()
	res.Changed = true
	if p.mediaEls == nil {
		return
	}
	p.fireMedia(p.mediaEls, m.id, "menu", value)
	if p.player != nil && keys {
		p.player.keys = true
		p.player.mark(p.player.hot)
	}
	p.ConsumeDOMChanged()
	p.consumePending(res)
}

func (p *Page) hoverPlayerMenu(x, y float64) (changed, in bool) {
	i, in := p.player.itemAt(x, y)
	if i < 0 || i == p.player.hot && !p.player.keys {
		return false, in
	}
	p.player.keys = false
	p.player.mark(i)
	p.boxDirty, p.frameDirty = true, true
	return true, true
}

// scrollPlayerMenu scrolls the menu if the point is in it, and closes it if it
// isn't: the page scrolls then.
func (p *Page) scrollPlayerMenu(x, y, dy float64) bool {
	m := p.player
	if _, in := m.itemAt(x, y); !in {
		p.closePlayerMenu()
		return false
	}
	_, at := m.page.ScrollOffset(m.list)
	m.page.ScrollElement(m.list, 0, max(0, at+dy))
	p.boxDirty, p.frameDirty = true, true
	return true
}

// keyPlayerMenu handles a key while the menu is open.
func (p *Page) keyPlayerMenu(ev KeyInputEvent, res *ClickResult) (took bool) {
	m := p.player
	next := m.hot
	switch key := ev.Key; {
	case key == "Escape":
		p.closePlayerMenu()
		res.Changed = true
		return true
	case key == "ArrowDown", key == "Tab" && !ev.Shift:
		next++
	case key == "ArrowUp", key == "Tab":
		next--
	case key == "Enter", key == " ", ev.Text == " ":
		m.keys = true
		p.takePlayerItem(m.hot, res)
		return true
	default:
		return false
	}
	m.keys = true
	m.mark(max(0, min(next, len(m.items)-1)))
	if _, y, _, h, ok := m.page.Rect(m.items[m.hot]); ok { // into view
		if _, top, _, high, ok := m.page.Rect(m.list); ok {
			_, at := m.page.ScrollOffset(m.list)
			switch {
			case y < top:
				at -= top - y
			case y+h > top+high:
				at += y + h - top - high
			}
			m.page.ScrollElement(m.list, 0, at)
		}
	}
	p.boxDirty, p.frameDirty = true, true
	res.Changed = true
	return true
}
