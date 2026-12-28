package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"net/url"
	"slices"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// What a site may use, under the icon before the address, where an answer is
// taken back (chrome/browser/ui/views/page_info), and the sign there while a page
// uses the camera or the microphone.

// An answer for this time ends with the last page of the site, 5 minutes after
// none of its pages was in front or used the device, and after 16 hours
// (components/permissions/one_time_permissions_tracker.cc).
const (
	onceUnseen = 5 * time.Minute
	onceMost   = 16 * time.Hour
	useNamed   = 4 * time.Second // the sign says in words what is used, and then is an icon
)

type onceGrant struct {
	at, seen time.Time
	open     bool // a page of the site was seen open
}

// deviceUse is a camera or microphone that a page of the tab uses.
type deviceUse struct {
	siteKind
	tab  *Tab
	stop func()
}

// siteInfo is a tab's list of what the site may use.
type siteInfo struct {
	open      bool
	site      string
	chip      chip   // before the address when it was opened
	page      string // the address then
	rows      []siteRow
	btn, sign widget.Clickable
	closeBtn  widget.Clickable
	reset     widget.Clickable
	more      widget.Clickable           // Site settings
	shut      time.Time                  // when a press beside it closed it
	at        map[string]image.Rectangle // the buttons, by name, in the tab

	inUse string // what the sign says
	since time.Time
}

type siteRow struct {
	kind, state string
	toggle      *widget.Clickable
}

// siteOf is the site of an address, as pages ask under it, or "".
func siteOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return fetch.Origin(u)
}

// using notes a device in use. It is called by pages.
func (w *Tab) using(site, kind string, stop func()) func() {
	a := &w.win.answers
	u := &deviceUse{siteKind{site, kind}, w, stop}
	a.mu.Lock()
	a.uses = append(a.uses, u)
	a.mu.Unlock()
	w.poke()
	return func() {
		a.mu.Lock()
		a.uses = slices.DeleteFunc(a.uses, func(o *deviceUse) bool { return o == u })
		if g := a.once[u.siteKind]; g != nil {
			g.seen = time.Now()
		}
		a.mu.Unlock()
		w.poke()
	}
}

// over reports whether the answer g for this time has ended. mu is held.
func (a *siteAnswers) over(k siteKind, g *onceGrant, now time.Time) bool {
	switch {
	case now.Sub(g.at) >= onceMost:
		return true
	case a.front == k.site || slices.ContainsFunc(a.uses, func(u *deviceUse) bool { return u.siteKind == k }):
		return false
	}
	return now.Sub(g.seen) >= onceUnseen
}

// stop ends the use of k. mu is held.
func (a *siteAnswers) stop(k siteKind) {
	for _, u := range a.uses {
		if u.siteKind == k {
			u.stop()
		}
	}
}

// sweep ends the answers for this time that are over.
func (w *Window) sweep(now time.Time) {
	a := &w.answers
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.once) == 0 {
		return
	}
	open := map[string]bool{}
	front := ""
	for i, t := range w.tabs {
		site := siteOf(t.currentURL())
		open[site] = true
		if i == w.cur {
			front = site
		}
	}
	if front != a.front {
		for k, g := range a.once {
			if k.site == a.front {
				g.seen = now
			}
		}
		a.front = front
	}
	for k, g := range a.once {
		if g.open && !open[k.site] || a.over(k, g, now) {
			delete(a.once, k)
			a.stop(k)
			continue
		}
		g.open = g.open || open[k.site]
	}
}

// state is what a site may now, as navigator.permissions says it.
func (w *Window) state(ctx context.Context, site, kind string) string {
	now, k := time.Now(), siteKind{site, kind}
	a := &w.answers
	a.mu.Lock()
	g := a.once[k]
	once := g != nil && !a.over(k, g, now)
	a.mu.Unlock()
	if once {
		return "granted"
	}
	return w.profile.state(ctx, site, kind)
}

// showInfo opens the list for the page that is shown.
func (w *Tab) showInfo() {
	i := &w.info
	i.page = w.currentURL()
	i.site, i.chip = siteOf(i.page), chipOf(i.page, w.err)
	i.open = i.chip.icon != "search"
	i.closeBtn, i.reset = widget.Clickable{}, widget.Clickable{}
	w.readInfo()
}

func (w *Tab) readInfo() {
	i, a := &w.info, &w.win.answers
	i.rows = nil
	for _, kind := range []string{content.Camera, content.Microphone, content.ClipboardRead, content.LocalNetwork, content.LoopbackNetwork, automaticDownloads} {
		k := siteKind{i.site, kind}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		s := w.win.profile.told(ctx, i.site, kind)
		cancel()
		a.mu.Lock()
		once := a.once[k] != nil
		used := slices.ContainsFunc(a.uses, func(u *deviceUse) bool { return u.siteKind == k })
		a.mu.Unlock()
		state := ""
		switch {
		case once:
			state = "Only this time"
		case s.Answer == "allow":
			state = "Allowed"
		case stateOf(s, time.Now()) == "denied":
			state = "Not allowed"
		case used:
			state = "Allowed (default)"
		default:
			continue
		}
		if used {
			state += " · Using now"
		}
		i.rows = append(i.rows, siteRow{kind, state, new(widget.Clickable)})
	}
}

// infoShown handles the list's buttons.
func (w *Tab) infoShown(gtx layout.Context) bool {
	i := &w.info
	if !i.open {
		return false
	}
	if i.closeBtn.Clicked(gtx) || w.asked.shown != nil || siteOf(w.currentURL()) != i.site || chipOf(w.currentURL(), w.err) != i.chip {
		i.open = false
		return false
	}
	for _, r := range i.rows {
		if r.toggle.Clicked(gtx) {
			answer := "block"
			if strings.HasPrefix(r.state, "Not") {
				if w.win.driven() {
					continue
				}
				answer = "allow"
			}
			w.win.tell(i.site, []string{r.kind}, answer)
			w.readInfo()
			return true
		}
	}
	if i.more.Clicked(gtx) {
		i.open = false
		w.win.showOwn(string(siteTo(i.site)))
		return false
	}
	if i.reset.Clicked(gtx) && !w.win.driven() {
		for _, r := range i.rows {
			w.win.tell(i.site, []string{r.kind}, "reset")
		}
		w.readInfo()
	}
	return true
}

// infoOverlay draws the list under the address.
func (w *Tab) infoOverlay(gtx layout.Context) {
	if !w.infoShown(gtx) {
		return
	}
	i := &w.info
	func() { // a press beside it closes it, and is still what it is there
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, i)
	}()
	box := w.bubble(gtx, &i.at, 320, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad, x0 := gtx.Dp(16), gtx.Dp(28)
		icon, says, more := connection(i.page, w.err)
		name := siteShown(i.site)
		if i.site == "" { // nothing can be allowed or refused there
			name = says
		}
		y := pad + w.wrapped(gtx, name, 16, image.Pt(pad, pad), width-2*pad-x0) + gtx.Dp(12)
		w.win.iconButton(gtx, &i.closeBtn, image.Rect(width-gtx.Dp(12)-x0, gtx.Dp(12), width-gtx.Dp(12), gtx.Dp(12)+x0), "close", 16, x0/2, color.NRGBA{}, w.pal.icon, true)
		if i.site == "" {
			return y + pad - gtx.Dp(12)
		}
		col := w.pal.icon
		if i.chip.danger {
			col = w.pal.danger()
		}
		drawIcon(gtx, icon, image.Pt(pad+gtx.Dp(10), y+gtx.Dp(9)), gtx.Dp(20), col)
		y += w.wrapped(gtx, says, 13, image.Pt(pad+gtx.Dp(28), y), width-2*pad-gtx.Dp(28))
		if more != "" {
			y += w.wrapped(gtx, more, 12, image.Pt(pad+gtx.Dp(28), y), width-2*pad-gtx.Dp(28))
		}
		y += gtx.Dp(12)
		// The way to the site's page in the settings ends the list.
		last := func(y int) int {
			r := image.Rect(0, y, width, y+gtx.Dp(40))
			w.hoverRow(gtx, &i.more, r, func(gtx layout.Context) {
				drawIcon(gtx, "settings", image.Pt(pad+gtx.Dp(10), r.Dy()/2), gtx.Dp(20), w.pal.icon)
				w.win.labelMid(gtx, "Site settings", 13, w.pal.ink, image.Rect(pad+gtx.Dp(28), 0, width-pad, r.Dy()))
			})
			at["Site settings"] = r
			return r.Max.Y + gtx.Dp(8)
		}
		if len(i.rows) == 0 {
			return last(y + w.wrapped(gtx, "No permissions set", 13, image.Pt(pad, y), width-2*pad) + gtx.Dp(12))
		}
		for _, r := range i.rows {
			k := permissionKinds[r.kind]
			tw, th := gtx.Dp(26), gtx.Dp(16)
			h := w.wrapped(gtx, k.name, 13, image.Pt(pad+gtx.Dp(28), y), width-2*pad-gtx.Dp(28)-2*tw)
			h += w.wrapped(gtx, r.state, 12, image.Pt(pad+gtx.Dp(28), y+h), width-2*pad-gtx.Dp(28)-2*tw)
			drawIcon(gtx, k.icon, image.Pt(pad+gtx.Dp(10), y+h/2), gtx.Dp(20), w.pal.icon)
			t := image.Rect(width-pad-tw, y+(h-th)/2, width-pad, y+(h+th)/2)
			w.toggle(gtx, r.toggle, t, !strings.HasPrefix(r.state, "Not"))
			at[r.kind] = t
			y += h + gtx.Dp(12)
		}
		name = "Reset permissions"
		if len(i.rows) == 1 {
			name = "Reset permission"
		}
		bg, ink := w.tonal()
		b := image.Rect(pad, y, pad+w.win.labelWidth(gtx, name, 13)+2*pad, y+gtx.Dp(36))
		w.textButton(gtx, &i.reset, b, name, bg, ink)
		at["Reset"] = b
		return last(b.Max.Y + gtx.Dp(12))
	})
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: i, Kinds: pointer.Press})
		if !ok {
			return
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(box) {
			i.open, i.shut = false, gtx.Now
		}
	}
}

// toggle is a switch.
func (w *Tab) toggle(gtx layout.Context, c *widget.Clickable, r image.Rectangle, on bool) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		track, thumb, d, x := w.pal.ruleStrong, w.pal.icon, gtx.Dp(8), gtx.Dp(4)
		if on {
			track, thumb, d = w.pal.accent, w.pal.onAccent(), gtx.Dp(12)
			x = r.Dx() - d - gtx.Dp(2)
		}
		rrect(gtx, r.Size(), r.Dy()/2, track)
		st := op.Offset(image.Pt(x, (r.Dy()-d)/2)).Push(gtx.Ops)
		rrect(gtx, image.Pt(d, d), d/2, thumb)
		st.Pop()
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Dimensions{Size: r.Size()}
	})
}

// useSign draws the sign that the tab uses a device, in the address field from x
// on, and returns where it ends.
func (w *Tab) useSign(gtx layout.Context, x, high int) int {
	i, a := &w.info, &w.win.answers
	var cam, mic bool
	a.mu.Lock()
	for _, u := range a.uses {
		if u.tab == w {
			cam, mic = cam || u.kind == content.Camera, mic || u.kind == content.Microphone
		}
	}
	a.mu.Unlock()
	says, icon := "", "videocam"
	switch {
	case cam && mic:
		says = "Camera & microphone in use"
	case cam:
		says = "Camera in use"
	case mic:
		says, icon = "Microphone in use", "mic"
	}
	if says != i.inUse {
		i.inUse, i.since = says, gtx.Now
	}
	if says == "" {
		return x
	}
	h := gtx.Dp(24)
	size := image.Pt(gtx.Dp(28), h)
	named := gtx.Now.Sub(i.since) < useNamed
	if named {
		size.X += w.win.labelWidth(gtx, says, 12) + gtx.Dp(8)
		gtx.Execute(op.InvalidateCmd{At: i.since.Add(useNamed)})
	}
	defer op.Offset(image.Pt(x, (high-h)/2)).Push(gtx.Ops).Pop()
	in := gtx
	in.Constraints = layout.Exact(size)
	i.sign.Layout(in, func(gtx layout.Context) layout.Dimensions {
		rrect(gtx, size, h/2, w.pal.accent)
		drawIcon(gtx, icon, image.Pt(gtx.Dp(14), h/2), gtx.Dp(16), w.pal.onAccent())
		if named {
			w.win.labelMid(gtx, says, 12, w.pal.onAccent(), image.Rect(gtx.Dp(26), 0, size.X, h))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
	return x + size.X + gtx.Dp(6)
}

// noAnswer is what a site is told that was asked nothing.
func noAnswer(site, kind string) settings.WebSiteSetting {
	return settings.WebSiteSetting{Site: site, Kind: kind, Changed: time.Now()}
}
