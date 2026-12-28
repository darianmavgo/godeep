package content

import (
	"math"
	"strconv"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// hoverPlayer has the controls that the mouse is over show it: the part it is
// on, and the slider for the volume beside the mute button. n is nil if it is
// over nothing. It reports whether something changed.
func (p *Page) hoverPlayer(n *dom.Node, docX, docY float64) (changed bool) {
	if !layout.HasControls(n) {
		n = nil
	}
	if was := p.playerHot; was != nil && was != n {
		p.playerPanel = false
		p.showControls(was, 0)
		changed = p.heat(was, "", p.playerFocus.opens(was))
	}
	if p.playerHot = n; n == nil {
		return changed
	}
	b := layout.FindBox(p.lastBox, n)
	if b == nil {
		return changed
	}
	x, y := docX-b.X, docY-b.Y-p.boxIndex().ShownAt(n, p.view())
	p.playerPanel = b.MediaPanelAt(y)
	if at := p.pointer; !at.known || at.x != docX || at.y != docY { // else something moved under it
		p.showControls(n, controlsStay)
	}
	kind, _ := b.MediaPartAt(x, y)
	return p.heat(n, kind, n.Media != nil && n.Media.Sound && (b.MediaVolumeAt(x, y) || p.playerFocus.opens(n))) || changed
}

// controlsStay is how long the controls of a playing video stay after the mouse
// has moved.
const controlsStay = 3 * time.Second

// showControls keeps the controls of n for that long.
func (p *Page) showControls(n *dom.Node, long time.Duration) {
	if p.mediaEls == nil || p.JSDOM == nil {
		return
	}
	if pl := p.mediaEls.players[p.JSDOM.ID(n)]; pl != nil {
		pl.showUntil = time.Now().Add(long)
		p.tellControls(pl)
	}
}

// controlsAway reports whether the controls of a video are out of the way of
// its picture: while it plays and nobody uses them.
func (p *Page) controlsAway(pl *mediaPlayer) bool {
	n := pl.node
	return n.Tag == "video" && pl.pic != nil && !pl.paused && (!pl.seeking || n.HasAttr("loop") && pl.where() == 0) && time.Now().After(pl.showUntil) &&
		!(p.playerHot == n && p.playerPanel) && p.press.player != n && (p.player == nil || p.player.at != n) &&
		n.State&dom.FocusVisible == 0
}

func (p *Page) heat(n *dom.Node, part string, slider bool) bool {
	m := n.Media
	if m == nil || m.Hot == part && m.Slider == slider {
		return false
	}
	now := *m
	now.Hot, now.Slider = part, slider
	n.Media = &now
	if m.Slider != slider {
		p.tellWatchers()
	}
	if !p.redrawn(n) {
		p.frameDirty = true
	}
	return true
}

// playerPart is a part of the controls of n: play, mute and so on (layout.MediaPart).
type playerPart struct {
	n    *dom.Node
	kind string
}

// opens reports whether the slider for the volume of n stays open: it or the
// mute button has the focus.
func (f playerPart) opens(n *dom.Node) bool {
	return f.n == n && (f.kind == "volume" || f.kind == "mute")
}

// focusPlayer gives the focus to a part of the controls, or to none.
func (p *Page) focusPlayer(part playerPart) {
	was := p.playerFocus
	p.playerFocus = part
	if n := was.n; n != nil && n.Media != nil && was.opens(n) && !part.opens(n) && p.playerHot != n {
		p.heat(n, "", false)
	}
}

// playerPartAt is the part of n's controls at a point of the document, and
// whether the controls keep what is done there from the page.
func (p *Page) playerPartAt(n *dom.Node, docX, docY float64) (part playerPart, keeps bool) {
	if !layout.HasControls(n) || p.mediaEls == nil {
		return part, false
	}
	b := layout.FindBox(p.lastBox, n)
	if b == nil || n.Media != nil && n.Media.Away {
		return part, false
	}
	x, y := docX-b.X, docY-b.Y-p.boxIndex().ShownAt(n, p.view())
	if keeps = b.MediaKeeps(x, y); keeps {
		if kind, _ := b.MediaPartAt(x, y); kind != "" {
			part = playerPart{n, kind}
		}
	}
	return part, keeps
}

// usePlayer does what a click on a part of the controls does.
func (p *Page) usePlayer(part playerPart, res *ClickResult) {
	if part.n == nil || p.Runtime == nil || p.JSDOM == nil {
		return
	}
	_, _ = p.Runtime.Call("__usePlayer", p.JSDOM.ID(part.n), part.kind)
	res.Changed = p.ConsumeDOMChanged() || res.Changed
	p.consumePending(res)
}

// keyKept handles a key while a part of the controls has the focus: the page
// hears nothing of it. Up is whether the key comes up again.
func (p *Page) keyKept(focused *dom.Node, ev KeyInputEvent, up bool, res *ClickResult) bool {
	part := p.playerFocus
	if part.n == nil || part.n != focused {
		return false
	}
	res.Handled, res.Focus = true, focused
	slides := part.kind == "timeline" || part.kind == "volume"
	switch {
	case slides && !up:
		switch ev.Key {
		case "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End":
			p.tellPlayer(focused, "key", part.kind+" "+ev.Key+" 1")
			res.Changed = p.ConsumeDOMChanged()
			p.consumePending(res)
		}
	case slides, ev.Again:
	case ev.Key == "Enter" && !up, ev.Text == " " && up:
		p.usePlayer(part, res)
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
		pl.showUntil = time.Now().Add(controlsStay)
		p.tellControls(pl) // at once, for what is held to follow
	}
}
