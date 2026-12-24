package content

import (
	"encoding/json"
	"math"

	"godeep/pkg/web/dom"
)

// WheelHeard says who hears of the wheel at a point of a page.
type WheelHeard uint8

const (
	WheelUnheard WheelHeard = iota
	WheelTold               // scripts want to know, and can't keep the page from scrolling
	WheelAsked              // a script may keep it from that
)

func (p *Page) hearWheel(id, how int) {
	var n *dom.Node
	if id != 0 {
		if n = p.JSDOM.Node(id); n == nil {
			return
		}
	}
	if how == 0 {
		delete(p.wheelHeard, n)
		return
	}
	if p.wheelHeard == nil {
		p.wheelHeard = map[*dom.Node]WheelHeard{}
	}
	p.wheelHeard[n] = WheelHeard(how)
}

// HearsWheel is who hears of the wheel at a point of the document.
func (p *Page) HearsWheel(docX, docY float64) WheelHeard {
	if p == nil || p.Doc == nil || p.Runtime == nil || p.JSDOM == nil {
		return WheelUnheard
	}
	if _, f, x, y := p.frameAt(docX, docY); f != nil {
		return f.page.HearsWheel(x, y)
	}
	if len(p.wheelHeard) == 0 {
		return WheelUnheard
	}
	return p.wheelHeardFrom(p.under(docX, docY))
}

func (p *Page) wheelHeardFrom(n *dom.Node) WheelHeard {
	how := p.wheelHeard[nil]
	for ; n != nil; n = n.Up() {
		how = max(how, p.wheelHeard[n])
	}
	return how
}

// HearsWheelHere is who hears of the wheel where the mouse last was.
func (p *Page) HearsWheelHere() WheelHeard {
	if p == nil || !p.pointer.known {
		return WheelUnheard
	}
	if f := p.frames[p.pointer.hover]; f != nil && f.page != nil {
		return f.page.HearsWheelHere()
	}
	if len(p.wheelHeard) == 0 {
		return WheelUnheard
	}
	return p.wheelHeardFrom(p.pointer.hover)
}

// WheelEvent tells the page that the wheel wants to scroll by dx, dy at a point
// of the document. ClickResult.Default is false if a script keeps it from that,
// which none can if told is set: it has scrolled.
func (p *Page) WheelEvent(docX, docY, dx, dy float64, told bool) (res ClickResult) {
	res.Default = true
	if p == nil || p.Doc == nil || p.Runtime == nil || p.JSDOM == nil {
		return res
	}
	if n, f, x, y := p.frameAt(docX, docY); f != nil {
		f.page.Held = p.Held
		in := f.page.WheelEvent(x, y, dx, dy, told)
		p.frameResult(n, f, in, &res)
		res.Default = in.Default
		return res
	}
	target := p.under(docX, docY)
	how := p.wheelHeardFrom(target)
	if target == nil || how == WheelUnheard {
		return res
	}
	init := p.mouseInit(target, docX, docY, 0, 0, 0)
	if p.press.held {
		init["buttons"] = 1
	}
	init["cancelable"], init["which"], init["movementX"], init["movementY"] = how == WheelAsked && !told, 0, 0, 0
	init["deltaX"], init["deltaY"] = dx, dy
	// A notch is 120 of the old units, and scrolls by 100.
	init["wheelDeltaX"], init["wheelDeltaY"] = -math.Round(dx*1.2), -math.Round(dy*1.2)
	b, _ := json.Marshal(init)
	v, _ := p.Runtime.Call("__wheel", p.JSDOM.ID(target), string(b))
	res.Default = v != true
	res.Changed = p.ConsumeDOMChanged()
	p.consumePending(&res)
	return res
}
