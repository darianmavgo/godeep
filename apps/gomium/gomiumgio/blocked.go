package gomiumgio

import (
	"image"
	"net/url"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/content"
)

// What a page wanted and may not have is an icon at the end of the address, and a
// bubble under it (chrome/browser/ui/content_settings/content_setting_image_model.cc
// and content_setting_bubble_model.cc).

// blockedKinds are in the order of the icons, from the left.
var blockedKinds = []struct {
	kind, icon, tip string
	says            string // beside the icon at first
	title, text     string
	allow, keep     string // allow goes before the site
}{
	{content.JavaScript, "codeoff", "This page was prevented from executing JavaScript.", "", "JavaScript blocked", "JavaScript was blocked on this page.",
		"Always allow JavaScript on ", "Continue blocking JavaScript"},
	{content.Popups, "iframeoff", "Pop-ups were blocked on this page.", "Pop-up blocked", "Pop-ups blocked:", "",
		"Always allow pop-ups and redirects from ", "Continue blocking"},
}

const (
	blockedSaid  = 1800 * time.Millisecond // how long says stands there
	blockedSlide = 600 * time.Millisecond  // it comes and goes as long
	blockedMost  = 20                      // pop-ups
)

// blockedSigns are a tab's.
type blockedSigns struct {
	asks    []content.WindowAsk // the pop-ups
	scripts bool
	since   time.Time // when the first pop-up of the page came

	icons  [2]widget.Clickable // by blockedKinds
	at     [2]image.Rectangle  // in the tab
	open   int                 // 1 + which bubble is open
	site   string
	always bool

	yes, no, done, manage widget.Clickable
	links                 [blockedMost]widget.Clickable
	buttons               map[string]image.Rectangle
	area                  image.Rectangle
	tag                   int
}

func (b *blockedSigns) has(kind string) bool {
	if kind == content.JavaScript {
		return b.scripts
	}
	return len(b.asks) > 0
}

// clear is for the next page.
func (b *blockedSigns) clear() { b.asks, b.scripts, b.since, b.open = nil, false, time.Time{}, 0 }

// blockedIcons draws the icons in the address field, the last one ending at right,
// and returns where the first begins.
func (w *Tab) blockedIcons(gtx layout.Context, right, high int) int {
	b := &w.blocked
	for i := len(blockedKinds) - 1; i >= 0; i-- {
		k := blockedKinds[i]
		if !b.has(k.kind) {
			b.at[i] = image.Rectangle{}
			continue
		}
		d := gtx.Dp(24)
		r := image.Rect(right-d, (high-d)/2, right, (high+d)/2)
		if k.says != "" {
			if b.since.IsZero() {
				b.since = gtx.Now
			}
			at := gtx.Now.Sub(b.since)
			part := min(at, blockedSaid+2*blockedSlide-at, blockedSlide)
			if part >= 0 {
				next := gtx.Now
				if part == blockedSlide {
					next = b.since.Add(blockedSlide + blockedSaid)
				}
				gtx.Execute(op.InvalidateCmd{At: next})
				r.Min.X -= int(int64(w.win.weighedWidth(gtx, k.says, 13, font.Medium)+gtx.Dp(8)) * int64(part) / int64(blockedSlide))
			}
		}
		func() {
			defer op.Offset(r.Min).Push(gtx.Ops).Pop()
			gtx.Constraints = layout.Exact(r.Size())
			b.icons[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if b.icons[i].Hovered() || b.open == i+1 {
					rrect(gtx, r.Size(), d/2, withAlpha(w.pal.ink, 0x18))
				}
				drawIcon(gtx, k.icon, image.Pt(d/2, d/2), gtx.Dp(20), w.pal.icon)
				if r.Dx() > d {
					defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
					w.win.labelMidIn(gtx, medium, k.says, 13, w.pal.ink, image.Rect(d, 0, d+w.win.weighedWidth(gtx, k.says, 13, font.Medium)+1, d))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return layout.Dimensions{Size: r.Size()}
			})
		}()
		w.win.hint(&b.icons[i], k.tip)
		b.at[i] = r.Add(w.omni.rect.Min)
		right = r.Min.X - gtx.Dp(8)
	}
	return right
}

// blockedEvents opens and closes the bubble by the icons.
func (w *Tab) blockedEvents(gtx layout.Context) {
	b := &w.blocked
	for i := range b.icons {
		if !b.icons[i].Clicked(gtx) {
			continue
		}
		if b.open == i+1 {
			w.shutBlocked()
			continue
		}
		b.open, b.site, b.always = i+1, siteOf(w.currentURL()), false
	}
}

// shutBlocked closes the bubble: what is chosen in it counts from then on.
func (w *Tab) shutBlocked() {
	b := &w.blocked
	if b.open > 0 && b.always && b.site != "" && !w.win.driven() {
		w.win.tell(b.site, []string{blockedKinds[b.open-1].kind}, "allow")
	}
	b.open = 0
}

// openBlocked opens the pop-up i after all.
func (w *Tab) openBlocked(i int) {
	b := &w.blocked
	a := b.asks[i]
	b.asks = append(b.asks[:i:i], b.asks[i+1:]...)
	if len(w.win.tabs) >= maxTabs {
		return
	}
	t := newTab(w.win, nil)
	t.openedBy(w)
	w.win.place(t, true)
	if a.URL == "" {
		a.URL = "about:blank"
	}
	t.follow(a)
}

func (w *Tab) blockedOverlay(gtx layout.Context) {
	b := &w.blocked
	if b.open == 0 {
		return
	}
	k := blockedKinds[b.open-1]
	if !b.has(k.kind) || siteOf(w.currentURL()) != b.site {
		b.open = 0
		return
	}
	if b.yes.Clicked(gtx) {
		b.always = true
	}
	if b.no.Clicked(gtx) {
		b.always = false
	}
	if b.done.Clicked(gtx) {
		w.shutBlocked()
		return
	}
	if b.manage.Clicked(gtx) {
		w.shutBlocked()
		for _, p := range sitePages {
			if p.kind == k.kind {
				w.win.showOwn(sitesURL + "/" + p.path)
			}
		}
		return
	}
	if k.kind == content.Popups {
		for i := range b.asks {
			if b.links[i].Clicked(gtx) {
				w.openBlocked(i)
				return
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(b.area) && !e.Position.Round().In(b.at[b.open-1]) {
			w.shutBlocked()
			return
		}
	}
	func() { // a press beside it closes it, and is still what it is there
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &b.tag)
	}()
	const wide = unit.Dp(320)
	b.area = w.bubbleAt(gtx, b.at[b.open-1].Max.X-gtx.Dp(wide), &b.buttons, wide, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad := gtx.Dp(16)
		room := width - 2*pad
		y := pad + w.wrapped(gtx, k.title, 15, image.Pt(pad, pad), room) + gtx.Dp(12)
		if k.text != "" {
			y += w.wrapped(gtx, k.text, 13, image.Pt(pad, y), room) + gtx.Dp(12)
		}
		if k.kind == content.Popups {
			for i, a := range b.asks {
				r := image.Rect(0, y, width, y+gtx.Dp(28))
				w.hoverRow(gtx, &b.links[i], r, func(gtx layout.Context) {
					w.win.labelMid(gtx, blockedName(a.URL), 13, w.pal.accent, image.Rect(pad, 0, width-pad, r.Dy()))
				})
				at["link"+strconv.Itoa(i)] = r
				y = r.Max.Y
			}
			y += gtx.Dp(8)
		}
		if b.site != "" {
			for _, o := range []struct {
				c     *widget.Clickable
				name  string
				label string
				on    bool
			}{{&b.yes, "always", k.allow + siteShown(b.site), b.always}, {&b.no, "keep", k.keep, !b.always}} {
				x, dot := pad+gtx.Dp(28), gtx.Dp(16)
				h := w.wrapped(gtx, o.label, 13, image.Pt(x, y), width-pad-x)
				st := op.Offset(image.Pt(pad, y+gtx.Dp(1))).Push(gtx.Ops)
				w.radio(gtx, dot, o.on)
				st.Pop()
				r := image.Rect(pad, y, width-pad, y+h)
				func() {
					defer op.Offset(r.Min).Push(gtx.Ops).Pop()
					gtx.Constraints = layout.Exact(r.Size())
					o.c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.Dimensions{Size: r.Size()}
					})
				}()
				at[o.name] = r
				y += h + gtx.Dp(12)
			}
		}
		bg, ink := w.tonal()
		high := gtx.Dp(36)
		done := image.Rect(width-pad-w.win.labelWidth(gtx, "Done", 13)-2*pad, y, width-pad, y+high)
		w.textButton(gtx, &b.done, done, "Done", w.pal.accent, w.pal.onAccent())
		manage := image.Rect(pad, y, pad+w.win.labelWidth(gtx, "Manage", 13)+2*pad, y+high)
		w.textButton(gtx, &b.manage, manage, "Manage", bg, ink)
		at["Done"], at["Manage"] = done, manage
		return y + high + pad
	})
}

// radio is a radio button's circle.
func (w *Tab) radio(gtx layout.Context, d int, on bool) {
	col := w.pal.icon
	if on {
		col = w.pal.accent
	}
	line := gtx.Dp(2)
	bg := w.pal.page
	if !w.pal.light {
		bg = w.pal.strip
	}
	rrect(gtx, image.Pt(d, d), d/2, col)
	in := op.Offset(image.Pt(line, line)).Push(gtx.Ops)
	rrect(gtx, image.Pt(d-2*line, d-2*line), d/2-line, bg)
	in.Pop()
	if on {
		in := op.Offset(image.Pt(2*line, 2*line)).Push(gtx.Ops)
		rrect(gtx, image.Pt(d-4*line, d-4*line), d/2-2*line, col)
		in.Pop()
	}
}

// blockedName is a pop-up in the list.
func blockedName(at string) string {
	if u, err := url.Parse(at); err == nil && u.Host != "" {
		s := siteShown(u.Scheme + "://" + u.Host)
		if u.Path != "/" {
			s += u.EscapedPath()
		}
		return s
	}
	if at == "" {
		return "about:blank"
	}
	return at
}
