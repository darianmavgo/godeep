package gomiumgio

import (
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// otherButton tells the page of the middle and the right button. It reports
// whether e was for one of them.
func (w *Tab) otherButton(e pointer.Event, docX, docY float64) bool {
	ws := &w.web
	switch e.Kind {
	case pointer.Press:
		if ws.other != 0 {
			return !e.Buttons.Contain(pointer.ButtonPrimary)
		}
		if ws.pressed || ws.page == nil || e.Buttons.Contain(pointer.ButtonPrimary) {
			return false
		}
		n := content.RightButton
		switch {
		case e.Buttons.Contain(pointer.ButtonSecondary):
			ws.other = pointer.ButtonSecondary
		case e.Buttons.Contain(pointer.ButtonTertiary):
			ws.other, n = pointer.ButtonTertiary, content.MiddleButton
		default:
			return false
		}
		ws.used = true
		w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
			p.Held = held(e.Modifiers)
			return p.PressOther(docX, docY, n, focused)
		}, func(res content.ClickResult) { w.applyWebResult(res, e.Modifiers) })
		return true
	case pointer.Release, pointer.Cancel:
		if ws.other == 0 || e.Kind == pointer.Release && e.Buttons.Contain(ws.other) {
			return false
		}
		n, mods := content.RightButton, e.Modifiers
		if ws.other == pointer.ButtonTertiary {
			n, mods = content.MiddleButton, mods|key.ModShortcut // a link opens in a tab of its own
		}
		ws.other = 0
		if ws.page != nil {
			w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
				if e.Kind == pointer.Cancel {
					p.CancelOther()
					return content.ClickResult{}
				}
				p.Held = held(e.Modifiers)
				return p.ReleaseOther(docX, docY, n, focused)
			}, func(res content.ClickResult) {
				w.applyWebResult(res, mods)
				if res.Menu != nil {
					w.openContextMenu(res.Menu, e.Position.Round())
				}
			})
		}
		return !ws.pressed
	}
	return false
}
