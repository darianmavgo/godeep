package sh

import (
	"context"
	"image"
	"strconv"
	"strings"
	"time"

	"godeep/apps/deskmode"
	"godeep/kernel/input"
	"godeep/kernel/wm"
)

// The mode's menus: one opened from the bar hangs under its title, as in
// macOS; one with a title of its own is a list in the middle of the screen
// that typing narrows down, as in Omarchy. The compositor draws a level
// (wm.Menu); which level, what is chosen and what was typed is kept here.

// menuKeyEcho is how long a key a menu took may take to come in as a typed
// byte too (from the same keyboard, by the terminal's way).
const menuKeyEcho = 80 * time.Millisecond

type menuItem struct {
	deskmode.Item
	key   string // the shortcut as the menu writes it
	check bool
	off   bool
}

func (i menuItem) can() bool { return !i.Rule && !i.off }

type menuLevel struct {
	title string
	items []menuItem
	typed string
	sel   int // in shown()
}

type openMenu struct {
	id         string
	anchor     string // the bar command it hangs from; "": centered, with typing
	searchable bool   // Help menu: typing searches searchPool (or items if nil)
	searchPool []menuItem
	levels     []menuLevel
	expand     func(deskmode.Item) []menuItem // an item's own menu

	// A right click's menu (rightclick.go): it opens at the pointer, and its
	// items' actions go to run instead of the desktop, if it is set.
	here bool
	at   image.Point
	run  func(action string)
}

func (m *openMenu) top() *menuLevel { return &m.levels[len(m.levels)-1] }

// shown are the top level's items: all of them, or what matches what was
// typed, wherever it is below this level.
func (m *openMenu) shown() []menuItem {
	l := m.top()
	words := strings.Fields(strings.ToLower(l.typed))
	if len(words) == 0 {
		return l.items
	}
	src := l.items
	if m.searchable && len(m.searchPool) > 0 {
		src = m.searchPool
	}
	var out []menuItem
	var walk func(items []menuItem, path string)
	walk = func(items []menuItem, path string) {
		for _, it := range items {
			if !it.can() {
				continue
			}
			name := strings.ToLower(path + it.Label)
			all := true
			for _, w := range words {
				all = all && strings.Contains(name, w)
			}
			if all {
				out = append(out, it)
			}
			if it.Action == "" && m.expand != nil {
				walk(m.expand(it.Item), path+it.Label+" ")
			}
		}
	}
	walk(src, "")
	return out
}

// point chooses item i of those shown, if it can be chosen.
func (m *openMenu) point(i int) {
	if s := m.shown(); i >= 0 && i < len(s) && s[i].can() {
		m.top().sel = i
	}
}

// step moves the choice by d, over what can't be chosen and round the end.
func (m *openMenu) step(d int) {
	s, l := m.shown(), m.top()
	i := l.sel
	if i < 0 && d < 0 {
		i = 0
	}
	for range s {
		i = (i + d + len(s)) % len(s)
		if s[i].can() {
			l.sel = i
			return
		}
	}
}

// choose is Return or a click: the action of the chosen item, or "" after
// opening its menu.
func (m *openMenu) choose() string {
	s, l := m.shown(), m.top()
	if l.sel < 0 || l.sel >= len(s) || !s[l.sel].can() {
		return ""
	}
	it := s[l.sel]
	if it.Action != "" {
		return it.Action
	}
	m.levels = append(m.levels, menuLevel{title: it.Label, items: m.expand(it.Item), sel: -1})
	m.step(1)
	return ""
}

func (m *openMenu) back() bool {
	if len(m.levels) == 1 {
		return false
	}
	m.levels = m.levels[:len(m.levels)-1]
	return true
}

// menuEsc is what key returns when the menu goes away without doing anything.
const menuEsc = "\x1b"

// key takes a key press: do is the action it chose (menuEsc: close), beside
// -1 or 1 for the menu to the left or right in the bar.
func (m *openMenu) key(e input.Event) (do string, beside int) {
	drop := (m.anchor != "" || m.here) && !m.searchable
	switch e.Code {
	case 0x29: // Esc
		return menuEsc, 0
	case 0x28, 0x58: // Return, Enter
		return m.choose(), 0
	case 0x52:
		m.step(-1)
	case 0x51:
		m.step(1)
	case 0x2b: // Tab
		if e.Mods&(input.ModLShift|input.ModRShift) != 0 {
			m.step(-1)
		} else {
			m.step(1)
		}
	case 0x50: // Left
		if !m.back() && drop {
			return "", -1
		}
	case 0x4f: // Right
		if s, l := m.shown(), m.top(); l.sel >= 0 && l.sel < len(s) && s[l.sel].can() && s[l.sel].Action == "" {
			return m.choose(), 0
		}
		if drop {
			return "", 1
		}
	case 0x2a: // Backspace
		l := m.top()
		if r := []rune(l.typed); len(r) > 0 {
			m.typed(string(r[:len(r)-1]))
		} else {
			m.back()
		}
	default:
		text := e.Text
		if !e.Typed {
			text = string(input.Translate(byte(e.Code), e.Mods, false))
		}
		if text == "" || text[0] < ' ' || text[0] == 0x7f || heldKinds(e.Mods)&(input.ModLCtrl|input.ModLAlt) != 0 {
			break
		}
		if drop { // the next item that starts with it
			if text == " " {
				return m.choose(), 0
			}
			s, l := m.shown(), m.top()
			for i := range s {
				j := (l.sel + 1 + i) % len(s)
				if s[j].can() && strings.HasPrefix(strings.ToLower(s[j].Label), strings.ToLower(text)) {
					l.sel = j
					break
				}
			}
			break
		}
		m.typed(m.top().typed + text)
	}
	return "", 0
}

func (m *openMenu) typed(s string) {
	l := m.top()
	l.typed, l.sel = s, -1
	m.step(1)
}

// view is the top level for the compositor.
func (m *openMenu) view() wm.Menu {
	l := m.top()
	v := wm.Menu{Title: l.title, Typed: l.typed, Filter: (m.anchor == "" && !m.here && m.expand != nil) || m.searchable, Sel: l.sel, Anchor: m.anchor, Here: m.here, At: m.at}
	for _, it := range m.shown() {
		v.Items = append(v.Items, wm.MenuItem{Icon: it.Icon, Label: it.Label, Key: it.key, Check: it.check, Off: it.off,
			Rule: it.Rule, Sub: !it.Rule && !it.off && it.Action == ""})
	}
	if len(v.Items) == 0 {
		v.Items = []wm.MenuItem{{Label: "Nothing matches", Off: true}}
	}
	return v
}

// askMenu asks before something that can't be undone.
func askMenu(question, yes, action string) *openMenu {
	return &openMenu{id: "ask", levels: []menuLevel{{title: question, sel: 1, items: []menuItem{
		{Item: deskmode.Item{Label: yes, Action: action}},
		{Item: deskmode.Item{Label: "Cancel", Action: "none"}},
	}}}}
}

// barMenus are the menus the mode lists in the bar.
func barMenus(m *deskmode.Mode) []wm.BarMenu {
	var out []wm.BarMenu
	for _, u := range m.Menus {
		if u.Label != "" {
			out = append(out, wm.BarMenu{ID: u.ID, Label: u.Label})
		}
	}
	return out
}

// newMenu is the mode's (or active app's) menu called id, ready to show; nil if it has none.
func (dk *desktop) newMenu(ctx context.Context, id string) *openMenu {
	mode := dk.mode.Load()
	app := ""
	if w := dk.m.Focused(ctx); w != nil {
		app = appName(w.TitleNow())
	} else {
		app = appName("")
	}
	u := menuByIDForApp(&mode.Mode, app, id)
	if u == nil {
		dk.logf("mode %s has no menu %q", mode.Name, id)
		return nil
	}
	dk.listed = dk.windowsOf(ctx, "")
	var fill func(items []deskmode.Item) []menuItem
	expand := func(it deskmode.Item) []menuItem {
		if it.List != "" {
			return dk.menuList(ctx, it.List)
		}
		return fill(it.Items)
	}
	fill = func(items []deskmode.Item) []menuItem {
		var out []menuItem
		for _, it := range items {
			if it.Inline {
				out = append(out, dk.menuList(ctx, it.List)...)
				continue
			}
			it.Label = strings.ReplaceAll(it.Label, "{app}", app)
			m := menuItem{Item: it}
			if it.Action != "" {
				m.key = mode.Shortcut(it.Action)
			}
			out = append(out, m)
		}
		return out
	}
	m := &openMenu{id: id, expand: expand}
	if u.Title == "" {
		m.anchor = "menu " + id
	}
	if id == "help" && mode.Name == "macos" {
		m.searchable = true
		m.searchPool = append(fill(u.Items), helpSearchItems(&mode.Mode, app)...)
	}
	title := u.Title
	if title == "" {
		if title = u.Label; title == "" {
			title = app
		}
	}
	m.levels = []menuLevel{{title: title, items: fill(u.Items), sel: -1}}
	if m.anchor == "" {
		m.step(1)
	}
	return m
}

// besideMenu is the menu to the left or right of id in the bar.
func (dk *desktop) besideMenu(ctx context.Context, id string, d int) *openMenu {
	app := ""
	if w := dk.m.Focused(ctx); w != nil {
		app = appName(w.TitleNow())
	} else {
		app = appName("")
	}
	var ids []string
	at := 0
	for _, bm := range barMenusForApp(&dk.mode.Load().Mode, app) {
		if bm.ID == id {
			at = len(ids)
		}
		ids = append(ids, bm.ID)
	}
	if len(ids) < 2 {
		return nil
	}
	m := dk.newMenu(ctx, ids[(at+d+len(ids))%len(ids)])
	if m != nil {
		m.step(1)
	}
	return m
}

// menuList is one of the lists a menu can have.
func (dk *desktop) menuList(ctx context.Context, name string) []menuItem {
	var out []menuItem
	add := func(label, action string, check bool) {
		out = append(out, menuItem{Item: deskmode.Item{Label: label, Action: action}, check: check})
	}
	switch name {
	case "apps":
		for _, a := range menuApps {
			add(a.name, "app:"+a.name, false)
		}
	case "windows":
		front := dk.m.Focused(ctx)
		for i, w := range dk.listed {
			add(w.TitleNow(), "window:"+strconv.Itoa(i), w == front)
		}
		if len(out) == 0 {
			out = append(out, menuItem{Item: deskmode.Item{Label: "No windows"}, off: true})
		}
	case "styles":
		dk.styling.Lock()
		cur := dk.look_.name
		dk.styling.Unlock()
		for _, s := range styleNames(ctx, dk.env) {
			add(s, "style:"+s, s == cur)
		}
	case "modes":
		st, err := godeepDB(ctx, dk.env)
		if err != nil {
			st = nil
		}
		all, _ := deskmode.List(ctx, st)
		for _, m := range all {
			add(m.Label, "mode:"+m.Name, m.Name == dk.mode.Load().Name)
		}
	}
	return out
}

// showItems draws the open menu as it is now; the narrator says what is new.
func (dk *desktop) showItems(ctx context.Context) {
	v := dk.items.view()
	say := v.Title
	if v.Sel >= 0 && v.Sel < len(v.Items) {
		it := v.Items[v.Sel]
		if v.Title == dk.menuTitle {
			say = it.Label
		} else {
			say += ". " + it.Label
		}
	}
	dk.menuTitle = v.Title
	dk.house.voice.say(say)
	_ = dk.m.SetItems(ctx, v)
}
