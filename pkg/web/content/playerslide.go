package content

import (
	"math"
	"strconv"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

// hoverPlayer has the controls that the mouse is over show it: the part it is
// on, and the slider for the volume beside the mute button. n is nil if it is
// over nothing. It reports whether something changed.
func (p *Page) hoverPlayer(n *dom.Node, docX, docY float64) (changed bool) {
	if !layout.HasControls(n) {
		n = nil
	}
	if was := p.playerHot; was != nil && was != n {
		changed = p.heat(was, "", false)
	}
	if p.playerHot = n; n == nil {
		return changed
	}
	b := layout.FindBox(p.lastBox, n)
	if b == nil {
		return changed
	}
	x, y := docX-b.X, docY-b.Y-p.boxIndex().ShownAt(n, p.view())
	kind, _ := b.MediaPartAt(x, y)
	return p.heat(n, kind, n.Media != nil && n.Media.Sound && b.MediaVolumeAt(x, y)) || changed
}

func (p *Page) heat(n *dom.Node, part string, slider bool) bool {
	m := n.Media
	if m == nil || m.Hot == part && m.Slider == slider {
		return false
	}
	now := *m
	now.Hot, now.Slider = part, slider
	n.Media = &now
	if !p.redrawn(n) {
		p.frameDirty = true
	}
	return true
}

// grabPlayer takes hold of a slider of n's controls, if there is one at the
// point.
func (p *Page) grabPlayer(n *dom.Node, docX, docY float64) bool {
	b := layout.FindBox(p.lastBox, n)
	if b == nil || n.Media == nil || p.mediaEls == nil {
		return false
	}
	kind, _ := b.MediaPartAt(docX-b.X, docY-b.Y-p.boxIndex().ShownAt(n, p.view()))
	if kind != "volume" && (kind != "timeline" || n.Media.Length <= 0) {
		return false
	}
	p.press.player, p.press.part, p.press.took = n, kind, true
	p.dragPlayer(docX)
	return true
}

func (p *Page) dragPlayer(docX float64) {
	n := p.press.player
	if b := layout.FindBox(p.lastBox, n); b != nil {
		p.tellPlayer(n, "drag", p.press.part+" "+strconv.FormatFloat(b.MediaAlong(p.press.part, docX-b.X), 'f', 6, 64))
	}
}

// wheelPlayer changes the volume by a tenth if the slider for it is open under
// the mouse.
func (p *Page) wheelPlayer(docX, docY, dy float64) bool {
	n := p.playerHot
	if n == nil || n.Media == nil || !n.Media.Slider || dy == 0 {
		return false
	}
	b := layout.FindBox(p.lastBox, n)
	if b == nil || !b.MediaVolumeAt(docX-b.X, docY-b.Y-p.boxIndex().ShownAt(n, p.view())) {
		return false
	}
	to := max(0, min(1, n.Media.Volume-math.Copysign(0.1, dy)))
	p.tellPlayer(n, "drag", "volume "+strconv.FormatFloat(to, 'f', 6, 64))
	return true
}

// tellPlayer has media.js do something with n, if there is something to play.
func (p *Page) tellPlayer(n *dom.Node, what, msg string) {
	if p.mediaEls == nil || p.JSDOM == nil {
		return
	}
	id := p.JSDOM.ID(n)
	if _, ok := p.mediaEls.els[id]; !ok {
		return
	}
	p.fireMedia(p.mediaEls, id, what, msg)
	if pl := p.mediaEls.players[id]; pl != nil {
		p.tellControls(pl) // at once, for what is held to follow
	}
}
