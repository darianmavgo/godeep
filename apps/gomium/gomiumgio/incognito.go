package gomiumgio

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// Incognito windows have a profile of their own (Profiles.UseIncognito), whose
// store is in memory and ends with the last of them. Of the person's store they
// read what Chromium shows there too: bookmarks, passwords to fill in, the
// search engine, zoom levels, suggestions, and which sites are told no. They
// write only bookmarks, and settings that the person changes.

// incognito reports whether nothing of what w does is kept.
func (w *Window) incognito() bool { return w.profile.incognito }

// IncognitoTitle is what the system calls an incognito window.
const IncognitoTitle = "Gomium (Incognito)"

// Incognito reports whether p is that of incognito windows.
func (p *Profile) Incognito() bool { return p != nil && p.incognito }

// inherited are the kinds of answers to sites that count in incognito windows as
// they are. The others do only if they say no (INHERIT_IF_LESS_PERMISSIVE).
var inherited = []string{content.JavaScript, content.Popups, siteSound, automaticDownloads}

const (
	learnIncognitoURL = "https://support.google.com/chrome?p=incognito"
	allowCookiesURL   = "https://support.google.com/chrome?p=pause_protections"
)

var (
	// Copied from Chromium (BSD-style license, The Chromium Authors).
	//go:embed ntp/incognito.html
	incognitoHTML string
	//go:embed ntp/incognito_splash.svg
	splashSVG string
	//go:embed ntp/incognito_hat.png
	hatPNG []byte

	hat = sync.OnceValue(func() paint.ImageOp {
		img, err := png.Decode(bytes.NewReader(hatPNG))
		if err != nil {
			img = image.NewNRGBA(image.Rect(0, 0, 1, 1))
		}
		return paint.NewImageOp(img)
	})
)

// incognitoPageHTML is the new tab page of an incognito window. blocked: sites
// can't use the cookies of others.
func incognitoPageHTML(blocked bool) string {
	hides := "hidden"
	if blocked {
		hides = ""
	}
	return strings.NewReplacer("SPLASH", splashSVG, "LEARN", learnIncognitoURL, "HELP", allowCookiesURL, " COOKIES", " "+hides).Replace(incognitoHTML)
}

// onlyInNormal reports whether target is a page of the browser that an incognito
// window hands to a normal one (IsURLAllowedInIncognito).
func onlyInNormal(target string) bool {
	at := builtInURL(strings.TrimSpace(target))
	if !isBuiltInURL(at) || isHomeURL(at) || strings.HasPrefix(at, HomeURL+"/") || isBookmarks(at) || at == DownloadsURL {
		return false
	}
	_, history := historyQuery(at)
	return history || isSettings(at) || isSitePage(at) || isPasswords(at)
}

// elsewhere opens target in a normal window if it can't be in this one.
func (w *Window) elsewhere(target string) bool {
	if !w.incognito() || !onlyInNormal(target) {
		return false
	}
	if !w.profile.normal().hand(builtInURL(strings.TrimSpace(target))) && w.opt.NewWindow != nil {
		w.opt.NewWindow(target, false, nil)
	}
	return true
}

// newIncognito is Ctrl+Shift+N.
func (w *Window) newIncognito() {
	if w.opt.NewWindow != nil {
		w.opt.NewWindow(HomeURL, true, nil)
	}
}

// openIncognito opens a page's link in a new incognito window. The site isn't
// told where it was, as in Chromium.
func (w *Window) openIncognito(target string) {
	if w.opt.NewWindow != nil && fetch.SchemeOf(target) != "javascript" {
		w.opt.NewWindow(target, true, nil)
	}
}

// inWindows is how many windows the profile has open.
func (p *Profile) inWindows() int {
	p.winMu.Lock()
	defer p.winMu.Unlock()
	return len(p.windows)
}

// closeIncognito closes all incognito windows, without asking their pages.
func (w *Window) closeIncognito() { w.profile.quitNow() }

// What the bubble under the button of an incognito window is about.
const (
	aboutIncognito = ""
	aboutClearing  = "clear"
	aboutHistory   = "history"
)

func (w *Window) closeIncognitoLabel() string {
	if n := w.profile.inWindows(); n > 1 {
		return "Close Incognito (" + strconv.Itoa(n) + " windows)"
	}
	return "Close Incognito"
}

// tellIncognito shows the bubble that says why something isn't there.
func (w *Tab) tellIncognito(about string) {
	c := &w.win.account
	c.tab, c.about, c.close, c.cancel = w, about, widget.Clickable{}, widget.Clickable{}
}

const incognitoPillH = unit.Dp(34)

// incognitoPill is the button that an incognito window has instead of the
// account's, with its right end at right. It returns its width.
func (w *Tab) incognitoPill(gtx layout.Context, right, mid int) int {
	says := "Incognito"
	if n := w.win.profile.inWindows(); n > 1 {
		says += " (" + strconv.Itoa(n) + ")"
	}
	high := gtx.Dp(incognitoPillH)
	size := image.Pt(gtx.Dp(11+18+7+11)+w.win.labelWidth(gtx, says, 12), high)
	bg := w.pal.field
	if w.accountBtn.Hovered() || w.win.account.tab == w {
		bg = over(bg, w.pal.ink, 0x18)
	}
	st := op.Offset(image.Pt(right-size.X, mid-high/2)).Push(gtx.Ops)
	gtx.Constraints = layout.Exact(size)
	w.accountBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rrect(gtx, size, high/2, bg)
		drawIcon(gtx, "incognito", image.Pt(gtx.Dp(11+9), high/2), gtx.Dp(18), w.pal.ink)
		w.win.labelMid(gtx, says, 12, w.pal.ink, image.Rect(gtx.Dp(11+18+7), 0, size.X, high))
		pointer.CursorDefault.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
	st.Pop()
	w.win.hint(&w.accountBtn, "You're Incognito")
	w.win.account.right, w.win.account.wide = right, size.X
	return size.X
}

// incognitoInside is IncognitoMenuView, or IncognitoClearBrowsingDataDialog.
func (w *Tab) incognitoInside(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	c := &w.win.account
	if c.about != aboutIncognito {
		return w.incognitoSays(gtx, width, at)
	}
	m, face := gtx.Dp(accountMargin), gtx.Dp(accountFace)
	box := image.Rect(m, m, width-m, m+gtx.Dp(132))
	st := op.Offset(box.Min).Push(gtx.Ops)
	rrect(gtx, box.Size(), gtx.Dp(8), rgb(0x2d3138))
	st.Pop()
	y := m + gtx.Dp(24)
	st = op.Offset(image.Pt((width-face)/2, y)).Push(gtx.Ops)
	rrect(gtx, image.Pt(face, face), face/2, rgb(0x1d1e23))
	st.Pop()
	drawIcon(gtx, "incognito", image.Pt(width/2, y+face/2), gtx.Dp(28), w.pal.icon)
	name, mid := "Incognito", gtx.Dp(111)
	x := (width - w.win.weighedWidth(gtx, name, 13, font.Medium)) / 2
	w.win.labelMidIn(gtx, medium, name, 13, w.pal.ink, image.Rect(x, mid-gtx.Dp(10), width-m, mid+gtx.Dp(10)))

	y = box.Max.Y + m
	row := gtx.Dp(accountRowH)
	at["close"] = image.Rect(0, y, width, y+row)
	w.hoverRow(gtx, &c.close, at["close"], func(gtx layout.Context) {
		drawIcon(gtx, "close", image.Pt(gtx.Dp(37), row/2), gtx.Dp(18), w.pal.icon)
		w.win.labelMid(gtx, w.win.closeIncognitoLabel(), 12, w.pal.ink, image.Rect(gtx.Dp(57), 0, width-m, row))
	})
	return y + row + gtx.Dp(10)
}

func (w *Tab) incognitoSays(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	c, pad := &w.win.account, gtx.Dp(20)
	img := hat()
	size := image.Pt(gtx.Dp(unit.Dp(img.Size().X)), gtx.Dp(unit.Dp(img.Size().Y)))
	pic := gtx
	pic.Constraints = layout.Exact(size)
	st := op.Offset(image.Pt((width-size.X)/2, pad)).Push(gtx.Ops)
	widget.Image{Src: img, Fit: widget.Fill}.Layout(pic)
	st.Pop()

	first, second := "To delete data, close all Incognito windows", "This only affects Incognito windows"
	names, buttons := []string{"Close windows", "Cancel"}, []*widget.Clickable{&c.close, &c.cancel}
	if c.about == aboutHistory {
		first = "Sites you visit aren’t saved in Incognito"
		second = "To delete Incognito browsing history from your device, close all Incognito tabs"
		names, buttons = []string{"Got it", "Close Incognito"}, []*widget.Clickable{&c.cancel, &c.close}
	}
	y := pad + size.Y + gtx.Dp(12)
	y += w.wrapped(gtx, first, 13, image.Pt(pad, y), width-2*pad) + gtx.Dp(8)
	y += w.wrapped(gtx, second, 12, image.Pt(pad, y), width-2*pad) + gtx.Dp(20)
	okFirst := runtime.GOOS == "windows" // PlatformStyle::kIsOkButtonLeading
	if !okFirst {
		slices.Reverse(names)
		slices.Reverse(buttons)
	}
	bg, ink := w.tonal()
	high, x := gtx.Dp(36), width-pad
	for i, name := range slices.Backward(names) {
		wide := w.win.weighedWidth(gtx, name, 13, font.Medium) + 2*gtx.Dp(16)
		at[name] = image.Rect(x-wide, y, x, y+high)
		if (i == 0) == okFirst { // what OK is
			w.textButton(gtx, buttons[i], at[name], name, w.pal.accent, w.pal.onAccent())
		} else {
			w.textButton(gtx, buttons[i], at[name], name, bg, ink)
		}
		x -= wide + gtx.Dp(8)
	}
	return y + high + pad
}

// incognitoEvents does what is clicked in the bubble, and reports whether it was.
func (w *Tab) incognitoEvents(gtx layout.Context) bool {
	c := &w.win.account
	switch {
	case c.close.Clicked(gtx):
		w.win.closeIncognito()
	case c.cancel.Clicked(gtx):
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
	default:
		return false
	}
	c.tab = nil
	return true
}
