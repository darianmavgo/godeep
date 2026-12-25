package gomiumgio

import (
	"io"
	"slices"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Keys that are held with others, and those others, are the page's first, as in
// Chromium: a script that prevents Ctrl+F has a search of its own. The window
// does what they do in it after that. Those for tabs are the window's alone.

const allMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModCommand | key.ModSuper

// modifierNames are what events call the keys that are held with others.
var modifierNames = map[key.Name]string{key.NameShift: "Shift", key.NameCtrl: "Control", key.NameAlt: "Alt", key.NameCommand: "Meta", key.NameSuper: "Meta"}

// chordFilters are for all keys with any others, for tag or for a window where
// nothing has the focus. The system's own are left to it.
func chordFilters(tag event.Tag) []event.Filter {
	var fs []event.Filter
	add := func(n key.Name, mods key.Modifiers) {
		fs = append(fs, key.Filter{Focus: tag, Name: n, Optional: mods})
	}
	for n := range modifierNames {
		add(n, allMods)
	}
	for n := range pageNames {
		if n == key.NameTab { // it goes through the tabs
			add(n, key.ModShift)
		} else {
			add(n, allMods)
		}
	}
	add(key.NameSpace, allMods&^(key.ModCommand|key.ModSuper))
	for c := '!'; c <= '~'; c++ {
		switch mods := allMods; {
		case c >= 'a' && c <= 'z':
		case strings.ContainsRune("QWMHNT`", c): // to end, hide and change windows
			add(key.Name(c), mods&^(key.ModCommand|key.ModSuper))
		default:
			add(key.Name(c), mods)
		}
	}
	return fs
}

// isChord reports whether e is held with other keys than Shift, for something
// else than a character.
func isChord(e key.Event) bool {
	switch e.Modifiers &^ key.ModShift {
	case 0:
		return false
	case key.ModCtrl | key.ModAlt: // AltGr
		return key.ModShortcut != key.ModCtrl
	case key.ModAlt: // on a Mac it types
		return key.ModShortcut == key.ModCtrl || pageNames[e.Name] != ""
	}
	return true
}

// chordKey is e for the page's events.
func chordKey(e key.Event) content.KeyInputEvent {
	ev := content.KeyInputEvent{Key: pageNames[e.Name], Held: held(e.Modifiers), Down: true}
	if name := modifierNames[e.Name]; name != "" {
		ev.Key = name
		if e.State == key.Press { // not every system counts it in
			switch name {
			case "Shift":
				ev.Held.Shift = true
			case "Control":
				ev.Held.Ctrl = true
			case "Alt":
				ev.Held.Alt = true
			case "Meta":
				ev.Held.Meta = true
			}
		}
	} else if ev.Key == "" {
		plain := e
		plain.Modifiers &= key.ModShift
		ev.Text = printableKeyText(plain)
	}
	return ev
}

// tellKey gives the page such a key, and has the window do what it does if no
// script minds.
func (w *Tab) tellKey(gtx layout.Context, e key.Event) {
	ws := &w.web
	ev := chordKey(e)
	if ev.Key == "" && ev.Text == "" || isReserved(e) {
		return
	}
	_, ev.Again = ws.down[e.Name]
	w.keyIsDown(e.Name, ev)
	if modifierNames[e.Name] == "" {
		ws.used = true
	}
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.Shortcut(focused, ev)
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		if res.Default && modifierNames[e.Name] == "" {
			ws.shortcuts = append(ws.shortcuts, e)
			w.poke()
		}
	})
	w.runShortcuts(gtx)
}

// runShortcuts does what the page has left to the window.
func (w *Tab) runShortcuts(gtx layout.Context) {
	ws := &w.web
	if ws.copied != "" {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(ws.copied))})
		ws.copied = ""
	}
	if b := w.copiedPicture.Swap(nil); b != nil {
		gtx.Execute(clipboard.WriteCmd{Type: "image/png", Data: io.NopCloser(b)})
	}
	for len(ws.shortcuts) > 0 && ws.page != nil {
		e := ws.shortcuts[0]
		ws.shortcuts = ws.shortcuts[1:]
		w.shortcut(gtx, e)
	}
}

func (w *Tab) shortcut(gtx layout.Context, e key.Event) {
	ws := &w.web
	if do := commandIn(shortcuts(), e); do != cmdNone { // Ctrl+Shift+A isn't Ctrl+A
		w.command(gtx, do)
		return
	}
	if e.Modifiers.Contain(key.ModShortcut) {
		switch e.Name {
		case "C", "X":
			w.copyOut(gtx, map[key.Name]string{"C": "copy", "X": "cut"}[e.Name])
			return
		case "V":
			gtx.Execute(clipboard.ReadCmd{Tag: &ws.viewTag})
			return
		case "A":
			ws.page.SelectAll()
			ws.dirtyPaint = true
			return
		}
	}
	if slices.Contains([]key.Name{key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown}, e.Name) {
		ws.scrollKeys = append(ws.scrollKeys, e)
		w.runScrollKeys(gtx, ws.viewH)
	}
}

// isReserved reports whether e is for windows and tabs, of which no page hears
// in Chromium either (IsReservedCommandOrKey), also of those that do nothing here.
func isReserved(e key.Event) bool {
	if commandIn(shortcuts(), e) >= cmdNewTab {
		return true
	}
	if !e.Modifiers.Contain(key.ModShortcut) {
		return e.Name == key.NameTab && e.Modifiers.Contain(key.ModCtrl)
	}
	switch e.Name {
	case "T", "W", "N", key.NameF4, key.NameTab:
		return e.Modifiers&^(key.ModShortcut|key.ModShift) == 0
	}
	return false
}

func isFunctionKey(n key.Name) bool { return len(n) > 1 && n[0] == 'F' && n[1] >= '1' && n[1] <= '9' }

// editPage is Cut, Copy or Paste of the window's menu, for the page.
func (w *Tab) editPage(gtx layout.Context, typ string) {
	gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
	if typ == "paste" {
		gtx.Execute(clipboard.ReadCmd{Tag: &w.web.viewTag})
		return
	}
	w.hover = "" // that is for a link under the mouse
	w.copyOut(gtx, typ)
}

// copyOut puts on the clipboard what is selected, or what a script says.
func (w *Tab) copyOut(gtx layout.Context, typ string) {
	ws := &w.web
	link := w.hover
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		put, stopped, res := p.Clip(focused, typ, "")
		if stopped {
			ws.copied = put
			return res
		}
		ws.copied = p.SelectedText()
		inText := p.Typing(focused)
		if ws.copied == "" && !inText {
			ws.copied = link
		}
		if ws.copied != "" && inText && typ == "cut" {
			res = p.KeyInput(focused, content.KeyInputEvent{Key: "Cut", Told: true})
			res.Changed = true
		}
		return res
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		w.poke()
	})
	if ws.page != nil {
		w.runShortcuts(gtx)
	}
}

// pasteIn gives the page what is on the clipboard.
func (w *Tab) pasteIn(text string) {
	ws := &w.web
	if ws.takesText(ws.focused) {
		w.webKeyInput(content.KeyInputEvent{Text: text, Paste: true, Told: true})
		return
	}
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		_, _, res := p.Clip(focused, "paste", text)
		return res
	}, func(res content.ClickResult) { w.applyWebResult(res, 0) })
}

// pressInput gives the page a key that a field or a list takes, and KeyUp when
// it goes up.
func (w *Tab) pressInput(e key.Event, ev content.KeyInputEvent) {
	ev.Held, ev.Down = held(e.Modifiers), true
	if ev.Name = pageNames[e.Name]; ev.Name == ev.Key {
		ev.Name = ""
	}
	_, ev.Again = w.web.down[e.Name]
	w.keyIsDown(e.Name, ev)
	w.webKeyInput(ev)
}

// typeKeyText gives the page the text of the key that has just gone down.
func (w *Tab) typeKeyText(text string) {
	ws := &w.web
	e := ws.typedKey
	ws.typedKey = key.Event{}
	if e.Name == "" || len([]rune(text)) != 1 || ws.page == nil || ws.focused == nil {
		w.typeText(text)
		return
	}
	ev := content.KeyInputEvent{Text: text, Held: held(e.Modifiers), Down: true}
	_, ev.Again = ws.down[e.Name]
	w.keyIsDown(e.Name, ev)
	w.webKeyInput(ev)
}

// hangs reports whether the page's scripts have been running for so long that
// the window no longer waits for them before it does what a key says.
func (w *Tab) hangs() bool {
	a := w.web.away
	return a != nil && time.Since(a.since) > time.Second
}
