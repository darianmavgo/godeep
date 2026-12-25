package gomiumgio

import (
	"image"
	"image/color"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The card of the profile, under its button (ProfileMenuView). Of Chromium's
// rows it has those that do something here: there is one profile, and an account
// is one of a site, not of the browser.
const (
	accountW      = unit.Dp(328)
	accountMargin = unit.Dp(12)
	accountRowH   = unit.Dp(40)
	accountFace   = unit.Dp(68) // kIdentityInfoImageSize
)

type accountCard struct {
	tab         *Tab // nil: it is not shown
	signIn, pws widget.Clickable
	tag         bool
	at          map[string]image.Rectangle // for tests, below the tab strip
	area        image.Rectangle
}

// accountEvents opens and closes it by its button.
func (w *Tab) accountEvents(gtx layout.Context) {
	if c := &w.win.account; w.accountBtn.Clicked(gtx) {
		if c.tab == w {
			c.tab = nil
		} else {
			c.tab = w
		}
	}
}

// accountOverlay draws the card and does what is clicked in it.
func (w *Tab) accountOverlay(gtx layout.Context) {
	c := &w.win.account
	button := image.Rect(0, 0, gtx.Dp(toolSize), gtx.Dp(barH)).Add(image.Pt(gtx.Constraints.Max.X-gtx.Dp(23+toolPitch)-gtx.Dp(toolSize)/2, 0))
	if c.tab != w {
		c.tab = nil // it goes with its tab
		return
	}
	switch {
	case c.signIn.Clicked(gtx):
		c.tab = nil
		w.win.openTab("https://accounts.google.com/", true)
		return
	case c.pws.Clicked(gtx):
		c.tab = nil
		w.win.showOwn(PasswordsURL)
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &c.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(c.area) && !e.Position.Round().In(button) {
			c.tab = nil // the press is still what it is there
			return
		}
	}
	func() {
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &c.tag)
	}()
	c.area = w.bubbleAt(gtx, button.Max.X-gtx.Dp(accountW), &c.at, accountW, w.accountInside)
}

func (w *Tab) accountInside(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	c, m := &w.win.account, gtx.Dp(accountMargin)
	middle := func(s string, size unit.Sp, col color.NRGBA, y, high int) {
		x := (width - w.win.labelWidth(gtx, s, size)) / 2
		w.win.labelMid(gtx, s, size, col, image.Rect(max(m, x), y, width-m, y+high))
	}
	face, high := gtx.Dp(accountFace), gtx.Dp(36)
	box := image.Rect(m, m, width-m, m+gtx.Dp(24+8+20+12+28)+face+high)
	st := op.Offset(box.Min).Push(gtx.Ops)
	rrect(gtx, box.Size(), gtx.Dp(16), w.win.shade(0x14))
	st.Pop()
	y := box.Min.Y + gtx.Dp(24)
	drawIcon(gtx, "account", image.Pt(width/2, y+face/2), face, w.pal.icon)
	y += face + gtx.Dp(8)
	middle("Your Gomium", 14, w.pal.ink, y, gtx.Dp(20))
	y += gtx.Dp(20 + 12)
	says := "Sign in to Google"
	wide := w.win.labelWidth(gtx, says, 13) + gtx.Dp(32)
	at["sign in"] = image.Rect((width-wide)/2, y, (width+wide)/2, y+high)
	w.textButton(gtx, &c.signIn, at["sign in"], says, w.pal.accent, w.pal.onAccent())

	y = box.Max.Y + m
	row := gtx.Dp(accountRowH)
	at["passwords"] = image.Rect(0, y, width, y+row)
	w.hoverRow(gtx, &c.pws, at["passwords"], func(gtx layout.Context) {
		x := gtx.Dp(16 + 12)
		drawIcon(gtx, "password", image.Pt(x+gtx.Dp(10), row/2), gtx.Dp(20), w.pal.icon)
		w.win.labelMid(gtx, "Passwords and autofill", 13, w.pal.ink, image.Rect(x+gtx.Dp(20+12), 0, width-m, row))
	})
	return y + row + gtx.Dp(8)
}

// shutAccount closes the card for Escape, and reports whether it was there.
func (w *Tab) shutAccount(gtx layout.Context) bool {
	if w.win.account.tab != w {
		return false
	}
	w.win.account.tab = nil
	gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
	return true
}
