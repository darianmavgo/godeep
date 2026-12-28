package content

import (
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// darkens reports whether automatic dark mode is on, which only the developer tools switch.
func (p *Page) darkens() bool { return p.emu.Emulation != nil && p.emu.Darken }

// shownStyles are the styles to lay out and paint: those that scripts see, but with
// automatic dark mode, which changes colors for the eye only.
func (p *Page) shownStyles() map[*dom.Node]*css.Style {
	if !p.darkens() {
		p.darkened = nil
		return p.Styles
	}
	if p.darkened == nil {
		p.darkened = map[*css.Style]*css.Style{}
	}
	return css.PaintedStyles(p.Styles, p.darkened)
}
