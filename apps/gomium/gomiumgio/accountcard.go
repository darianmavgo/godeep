package gomiumgio

import (
	"context"
	"image"
	"net/url"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"godeep/pkg/settings"
)

// The card of the profile, under its button (ProfileMenuView). Of Chromium's
// rows it has those that do something here: there is one profile, and an account
// is one of a site, not of the browser.
const (
	accountW      = unit.Dp(328)
	accountMargin = unit.Dp(12)
	accountRowH   = unit.Dp(28)
	accountFace   = unit.Dp(56)
)

// signInURL is where a person signs in to Google.
const signInURL = "https://accounts.google.com/"

const (
	gomiumPrefsNS    = "godeep/apps/gomium/gomiumgio"
	googleAccountKey = "google_account"
)

type googleAccountPref struct {
	Email string `json:"email"`
}

func googleAccountEmail(ctx context.Context, st *settings.Store) string {
	if st == nil {
		return ""
	}
	var p googleAccountPref
	if ok, err := st.Get(ctx, gomiumPrefsNS, googleAccountKey, &p); err == nil && ok {
		return p.Email
	}
	return ""
}

func googleSignInURL(email string) string {
	if email == "" {
		return signInURL
	}
	return "https://accounts.google.com/AccountChooser?Email=" + url.QueryEscape(email)
}

func (w *Window) googleEmail() string {
	if w == nil || w.incognito() || w.saved == nil {
		return ""
	}
	return googleAccountEmail(context.Background(), w.saved)
}

type accountCard struct {
	tab         *Tab // nil: it is not shown
	email       string
	signIn, pws widget.Clickable

	// In an incognito window:
	about         string // what the bubble says
	close, cancel widget.Clickable
	right, wide   int // the button

	tag  bool
	at   map[string]image.Rectangle // for tests, below the tab strip
	area image.Rectangle
}

// accountEvents opens and closes it by its button.
func (w *Tab) accountEvents(gtx layout.Context) {
	if c := &w.win.account; w.accountBtn.Clicked(gtx) {
		if c.tab == w {
			c.tab = nil
		} else {
			c.tab, c.about, c.email = w, aboutIncognito, w.win.googleEmail()
		}
	}
}

// accountOverlay draws the card and does what is clicked in it.
func (w *Tab) accountOverlay(gtx layout.Context) {
	c := &w.win.account
	button := image.Rect(0, 0, gtx.Dp(toolSize), gtx.Dp(barH)).Add(image.Pt(gtx.Constraints.Max.X-gtx.Dp(23+toolPitch)-gtx.Dp(toolSize)/2, 0))
	inside := w.accountInside
	if w.win.incognito() {
		inside = w.incognitoInside
		button = image.Rect(c.right-c.wide, 0, c.right, gtx.Dp(barH))
	}
	if c.tab != w {
		c.tab = nil // it goes with its tab
		return
	}
	if w.incognitoEvents(gtx) {
		return
	}
	switch {
	case c.signIn.Clicked(gtx):
		email := c.email
		c.tab = nil
		w.win.openTab(googleSignInURL(email), true)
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
	c.area = w.bubbleAt(gtx, button.Max.X-gtx.Dp(accountW), &c.at, accountW, inside)
}

func (w *Tab) accountInside(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	c, m := &w.win.account, gtx.Dp(accountMargin)
	face, high := gtx.Dp(accountFace), gtx.Dp(36)
	box := image.Rect(m, m, width-m, m+gtx.Dp(125)+high)
	card, round := w.win.shade(0x0c), w.pal.page
	if !w.pal.light {
		card, round = rgb(0x2d3138), rgb(0x1d1e23)
	}
	st := op.Offset(box.Min).Push(gtx.Ops)
	rrect(gtx, box.Size(), gtx.Dp(8), card)
	st.Pop()
	y := m + gtx.Dp(12)
	st = op.Offset(image.Pt((width-face)/2, y)).Push(gtx.Ops)
	rrect(gtx, image.Pt(face, face), face/2, round)
	st.Pop()
	drawIcon(gtx, "account", image.Pt(width/2, y+face/2), gtx.Dp(28), w.pal.icon)
	name, mid := "Your Gomium", gtx.Dp(99)
	if c.email != "" {
		name = c.email
	}
	x := (width - w.win.weighedWidth(gtx, name, 13, font.Medium)) / 2
	w.win.labelMidIn(gtx, medium, name, 13, w.pal.ink, image.Rect(max(m, x), mid-gtx.Dp(10), width-m, mid+gtx.Dp(10)))
	y = mid + gtx.Dp(10+12)
	says := "Sign in to Google"
	if c.email != "" {
		says = "Google Account"
	}
	wide := w.win.weighedWidth(gtx, says, 13, font.Medium) + gtx.Dp(32)
	at["sign in"] = image.Rect((width-wide)/2, y, (width+wide)/2, y+high)
	w.textButton(gtx, &c.signIn, at["sign in"], says, w.pal.accent, w.pal.onAccent())

	y = box.Max.Y + m
	row := gtx.Dp(accountRowH)
	at["passwords"] = image.Rect(0, y, width, y+row)
	w.hoverRow(gtx, &c.pws, at["passwords"], func(gtx layout.Context) {
		drawIcon(gtx, "passwords", image.Pt(gtx.Dp(37), row/2), gtx.Dp(16), w.pal.icon)
		w.win.labelMid(gtx, "Passwords and autofill", 12, w.pal.ink, image.Rect(gtx.Dp(57), 0, width-m, row))
	})
	return y + row + gtx.Dp(10)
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
