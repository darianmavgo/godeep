package gomiumgio

import (
	"image"
	"io"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
)

// ContextMenus tells the desktop that the browser opens the menus of the right
// button itself (apps/sh/rightclick.go); otherwise it never hears of that button.
func (w *Window) ContextMenus() {}

// addressMenu opens the menu of the address field, for a right click at a place
// in it. As in Chromium the field gets the focus, and all of it is marked if it
// had none. Undo, "Paste and go" and the search engines are missing.
func (w *Tab) addressMenu(gtx layout.Context, at image.Point) {
	o := &w.omni
	if !o.focused {
		o.focused, o.focusAsked = true, true
		gtx.Execute(key.FocusCmd{Tag: &w.bar})
		w.bar.SetCaret(w.bar.Len(), 0)
	}
	w.ac.dismiss()
	marked := w.bar.SelectionLen() > 0
	drop := func() {
		w.bar.Insert("")
		w.typed = true
	}
	copyOut := func(gtx layout.Context) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(w.bar.SelectedText()))})
	}
	items := []menuItem{
		{label: "Cu&t", keys: "Ctrl+X", off: !marked, act: func(gtx layout.Context) { copyOut(gtx); drop() }},
		{label: "&Copy", keys: "Ctrl+C", off: !marked, act: copyOut},
		{label: "&Paste", keys: "Ctrl+V", act: func(gtx layout.Context) { gtx.Execute(clipboard.ReadCmd{Tag: &w.bar}) }},
		{label: "&Delete", off: !marked, act: func(layout.Context) { drop() }},
		{label: "Select &all", keys: "Ctrl+A", line: true, off: w.bar.Len() == 0, act: func(layout.Context) { w.bar.SetCaret(w.bar.Len(), 0) }},
	}
	for i := range items {
		items[i].label = menuCase(items[i].label)
	}
	w.win.menu.show(at.Add(o.rect.Min).Add(image.Pt(0, gtx.Dp(stripH))), 0, items)
	w.poke()
}
