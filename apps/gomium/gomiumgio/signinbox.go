package gomiumgio

import (
	"context"
	"image"
	"slices"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/fetch"
)

// The box for the name and the password that a server asks for (login_view.cc,
// login_handler_views.cc). It belongs to its tab, like the dialogs of pages.

type serverAsk struct {
	fetch.SignIn
	done chan struct{}
	// Set before done is closed:
	user, password string
	ok             bool

	waits int // the requests that do
	// Of the window's goroutine:
	since      time.Time
	yes, no    widget.Clickable
	name, pass widget.Editor
	scrim      int // a tag: what is behind it
}

// serverAsks are a tab's. The first is shown.
type serverAsks struct {
	mu   sync.Mutex
	list []*serverAsk
	at   map[string]image.Rectangle // of the box: for tests
}

func (a *serverAsk) like(s fetch.SignIn) bool {
	return a.Origin == s.Origin && a.Realm == s.Realm && a.Scheme == s.Scheme
}

// asksSignIn is what fetch.WithSignIn gets: it is called by requests.
func (w *Tab) asksSignIn(ctx context.Context, q fetch.SignIn) (user, password string, ok bool) {
	s := &w.servers
	s.mu.Lock()
	i := slices.IndexFunc(s.list, func(a *serverAsk) bool { return a.like(q) })
	if i < 0 {
		i = len(s.list)
		s.list = append(s.list, &serverAsk{SignIn: q, done: make(chan struct{})})
	}
	a := s.list[i]
	a.Page = a.Page || q.Page
	a.waits++
	s.mu.Unlock()
	w.poke()
	select {
	case <-a.done:
		return a.user, a.password, a.ok
	case <-ctx.Done():
	case <-w.ctx.Done():
	}
	s.mu.Lock()
	if a.waits--; a.waits == 0 {
		s.list = slices.DeleteFunc(s.list, func(o *serverAsk) bool { return o == a })
	}
	s.mu.Unlock()
	w.poke()
	return "", "", false
}

func (w *Tab) serverAsk() *serverAsk {
	w.servers.mu.Lock()
	defer w.servers.mu.Unlock()
	if len(w.servers.list) == 0 {
		return nil
	}
	return w.servers.list[0]
}

// modal reports whether the tab waits for an answer of the person.
func (w *Tab) modal() bool {
	return w.dialog() != nil || len(w.certs) > 0 || w.serverAsk() != nil || w.passkeyPrompt() != nil || w.tools != nil && w.tools.out.Load() == nil && w.tools.tab.dialog() != nil
}

// signsIn answers a question, in all tabs that have the same one.
func (w *Tab) signsIn(q fetch.SignIn, user, password string, ok bool) {
	for _, t := range w.win.tabs {
		s := &t.servers
		s.mu.Lock()
		s.list = slices.DeleteFunc(s.list, func(a *serverAsk) bool {
			if !a.like(q) {
				return false
			}
			a.user, a.password, a.ok = user, password, ok
			close(a.done)
			return true
		})
		s.mu.Unlock()
	}
}

// signInOverlay draws the box over the page, and takes the answer.
func (w *Tab) signInOverlay(gtx layout.Context) {
	a := w.serverAsk()
	if a == nil || w.dialog() != nil {
		return
	}
	w.hung.since = time.Time{}
	w.web.full = false
	if a.since.IsZero() {
		a.since = gtx.Now
		a.name.SingleLine, a.name.Submit = true, true
		a.pass.SingleLine, a.pass.Submit, a.pass.Mask = true, true, '•'
		gtx.Execute(key.FocusCmd{Tag: &a.name})
	}
	if w.signInAnswered(gtx, a) {
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	bar := gtx.Dp(barH)
	behind := clip.Rect(image.Rect(0, bar, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)).Push(gtx.Ops)
	if a.Page { // the page before is gone, and that of the server not there yet
		paint.Fill(gtx.Ops, rgb(0xffffff))
	}
	paint.Fill(gtx.Ops, withAlpha(rgb(0), 0x99))
	event.Op(gtx.Ops, &a.scrim)
	pointer.CursorDefault.Add(gtx.Ops)
	behind.Pop()

	dp := gtx.Dp
	width, note := min(dp(320), gtx.Constraints.Max.X), 0
	if !fetch.Trustworthy(a.URL) {
		note = dp(16)
	}
	size := image.Pt(width, dp(254)+note)
	left := (gtx.Constraints.Max.X - width) / 2
	defer op.Offset(image.Pt(left, bar-dp(4))).Push(gtx.Ops).Pop()
	bg := w.pal.page
	if !w.pal.light {
		bg = rgb(0x191b1f)
	}
	rrect(gtx, size, dp(12), w.pal.rule)
	in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rrect(gtx, size.Sub(image.Pt(2, 2)), dp(11), bg)
	in.Pop()

	pad := dp(20)
	row := func(y, high int) image.Rectangle { return image.Rect(pad, y, width-pad, y+high) }
	func() {
		defer op.Offset(image.Pt(pad, dp(21))).Push(gtx.Ops).Pop()
		w.win.weighed(gtx, "Sign in", 15, font.Medium, w.pal.ink)
	}()
	w.win.labelMid(gtx, a.Origin, 12, w.pal.ink, row(dp(54), dp(16)))
	if note > 0 {
		w.win.labelMid(gtx, "Your connection to this site is not private", 12, w.pal.dim, row(dp(70), dp(16)))
	}
	field := pad + w.win.labelWidth(gtx, "Username", 12) + dp(12)
	at := map[string]image.Rectangle{
		"name": image.Rect(field, dp(88)+note, width-pad, dp(124)+note),
		"pass": image.Rect(field, dp(136)+note, width-pad, dp(172)+note),
	}
	w.win.labelMid(gtx, "Username", 12, w.pal.ink, row(at["name"].Min.Y, dp(36)))
	w.win.labelMid(gtx, "Password", 12, w.pal.ink, row(at["pass"].Min.Y, dp(36)))
	w.lineField(gtx, &a.name, at["name"])
	w.lineField(gtx, &a.pass, at["pass"])

	tonal, tonalInk := w.tonal()
	x := width - pad
	button := func(c *widget.Clickable, name, label string, main bool) {
		b := image.Rect(x-dp(73), dp(197)+note, x, dp(233)+note)
		at[name], x = b, b.Min.X-dp(8)
		col, ink := tonal, tonalInk
		if main {
			col, ink = w.pal.accent, rgb(0x062e6f)
			if w.pal.light {
				ink = rgb(0xffffff)
			}
		}
		if c.Hovered() || gtx.Focused(c) {
			col = over(col, ink, 0x14)
		}
		fillRound(gtx, col, b)
		defer op.Offset(b.Min).Push(gtx.Ops).Pop()
		gtx.Constraints = layout.Exact(b.Size())
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			defer op.Offset(image.Pt((b.Dx()-w.win.weighedWidth(gtx, label, 13, font.Medium))/2, dp(9))).Push(gtx.Ops).Pop()
			w.win.weighed(gtx, label, 13, font.Medium, ink)
			return layout.Dimensions{Size: b.Size()}
		})
	}
	if onMac {
		button(&a.yes, "yes", "Sign In", true)
		button(&a.no, "no", "Cancel", false)
	} else {
		button(&a.no, "no", "Cancel", false)
		button(&a.yes, "yes", "Sign in", true)
	}
	for k, r := range at {
		at[k] = r.Add(image.Pt(left, bar-dp(4)))
	}
	w.servers.at = at
}

// signInAnswered takes the clicks and keys, and reports whether they were an answer.
func (w *Tab) signInAnswered(gtx layout.Context, a *serverAsk) bool {
	yes, no := a.yes.Clicked(gtx), a.no.Clicked(gtx)
	for _, f := range []*widget.Editor{&a.name, &a.pass} {
		for {
			ev, ok := f.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				yes = true
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &a.scrim, Kinds: pointer.Press | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
			key.Filter{Focus: &a.name, Name: key.NameEscape}, key.Filter{Focus: &a.pass, Name: key.NameEscape},
			key.Filter{Focus: &a.yes, Name: key.NameEscape}, key.Filter{Focus: &a.no, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			no = true
		}
	}
	if !yes && !no || gtx.Now.Sub(a.since) < questionReady {
		return false
	}
	w.signsIn(a.SignIn, a.name.Text(), a.pass.Text(), yes && !no)
	return true
}
