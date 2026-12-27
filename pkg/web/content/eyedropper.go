package content

import (
	"context"
	"fmt"
	"image/color"
)

// openDropper has the person pick a color for the script's EyeDropper number id.
func (p *Page) openDropper(id int) {
	ctx, end := context.WithCancel(p.ctxOrBG())
	p.dropper = end
	p.spawn(func(context.Context) {
		defer end()
		text, why := "", ""
		if p.asks == nil || p.asks.PickColor == nil {
			why = "EyeDropper is not available."
		} else if c, ok := p.asks.PickColor(ctx); ok {
			text = hexOf(c)
		}
		p.post(func() { _, _ = p.Runtime.Call("__eyeDropped", id, text, why) })
	})
}

// shutDropper ends that.
func (p *Page) shutDropper() {
	if p.dropper != nil {
		p.dropper()
		p.dropper = nil
	}
}

func hexOf(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
