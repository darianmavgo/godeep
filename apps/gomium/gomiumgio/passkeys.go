package gomiumgio

import (
	"image"
	"image/color"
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

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/passkey"
)

// passkeyUI holds the tab's built-in platform passkey authenticator and any
// active user-approval / account-picker prompt sheet.
type passkeyUI struct {
	mu       sync.Mutex
	plat     *passkey.Platform
	queue    []*passkey.Prompt
	shown    *passkey.Prompt
	since    time.Time
	selected int
	yes, no  widget.Clickable
	picks    []widget.Clickable
	scrim    int
	at       map[string]image.Rectangle
}

// passkeys returns the platform WebAuthn authenticator for pages of this tab,
// or nil when no store is attached (e.g. store-less unit tests) or in
// automated WebDriver sessions.
func (w *Tab) passkeys() content.Authenticators {
	if w.win.driven() {
		return nil
	}
	var st passkey.Store
	if w.win.incognito() {
		if w.win.profile != nil && w.win.profile.store != nil {
			st = passkey.NewSettingsStore(w.win.profile.store)
		} else {
			st = passkey.NewMemoryStore()
		}
	} else if w.win.saved != nil {
		st = passkey.NewSettingsStore(w.win.saved)
	} else {
		return nil
	}
	pk := &w.pk
	pk.mu.Lock()
	defer pk.mu.Unlock()
	if pk.plat == nil {
		pk.plat = passkey.NewPlatform(passkey.Options{
			Store:     st,
			Incognito: w.win.incognito(),
			OnPrompt:  w.enqueuePasskeyPrompt,
			OnWake:    w.poke,
		})
	}
	return pk.plat
}

func (w *Tab) enqueuePasskeyPrompt(pr *passkey.Prompt) {
	pk := &w.pk
	pk.mu.Lock()
	if !slices.Contains(pk.queue, pr) && pk.shown != pr {
		pk.queue = append(pk.queue, pr)
	}
	pk.mu.Unlock()
	w.poke()
}

func (w *Tab) passkeyPrompt() *passkey.Prompt {
	pk := &w.pk
	pk.mu.Lock()
	defer pk.mu.Unlock()
	if pk.shown != nil {
		return pk.shown
	}
	if len(pk.queue) == 0 {
		return nil
	}
	pk.shown = pk.queue[0]
	pk.queue = pk.queue[1:]
	pk.since = time.Time{}
	pk.selected = 0
	pk.yes, pk.no = widget.Clickable{}, widget.Clickable{}
	pk.picks = make([]widget.Clickable, len(pk.shown.Candidates))
	return pk.shown
}

func (w *Tab) clearPasskeyPrompt(cancel bool) {
	pk := &w.pk
	pk.mu.Lock()
	shown := pk.shown
	pk.shown = nil
	var rest []*passkey.Prompt
	if cancel {
		rest = pk.queue
		pk.queue = nil
	}
	pk.mu.Unlock()
	if cancel {
		if shown != nil {
			shown.Cancel()
		}
		for _, pr := range rest {
			pr.Cancel()
		}
	}
}

// passkeyOverlay renders the modal WebAuthn passkey creation / account picker sheet.
func (w *Tab) passkeyOverlay(gtx layout.Context) {
	pr := w.passkeyPrompt()
	if pr == nil || w.dialog() != nil || w.serverAsk() != nil {
		return
	}
	w.hung.since = time.Time{}
	w.web.full = false
	pk := &w.pk
	if pk.since.IsZero() {
		pk.since = gtx.Now
		gtx.Execute(key.FocusCmd{Tag: &pk.scrim})
	}
	if w.passkeyAnswered(gtx, pr) {
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	bar := gtx.Dp(barH)
	behind := clip.Rect(image.Rect(0, bar, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, withAlpha(rgb(0), 0x99))
	event.Op(gtx.Ops, &pk.scrim)
	pointer.CursorDefault.Add(gtx.Ops)
	behind.Pop()

	dp := gtx.Dp
	width := min(dp(360), gtx.Constraints.Max.X-dp(24))
	candH := dp(46)
	rowsN := max(1, len(pr.Candidates))
	if pr.Kind == "create" {
		rowsN = 1
	}
	height := dp(168) + rowsN*candH
	size := image.Pt(width, height)
	left := (gtx.Constraints.Max.X - width) / 2
	top := bar + dp(28)
	defer op.Offset(image.Pt(left, top)).Push(gtx.Ops).Pop()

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

	title := "Sign in with a passkey"
	primary := "Continue"
	if pr.Kind == "create" {
		title = "Create a passkey"
		primary = "Create passkey"
	}
	func() {
		defer op.Offset(image.Pt(pad, dp(20))).Push(gtx.Ops).Pop()
		w.win.weighed(gtx, title, 15, font.Medium, w.pal.ink)
	}()
	sub := pr.RP
	if pr.Incognito {
		sub += " · Temporary (Incognito)"
	} else {
		sub += " · GoDeep Passkeys"
	}
	w.win.labelMid(gtx, sub, 12, w.pal.dim, row(dp(46), dp(18)))

	y := dp(76)
	at := map[string]image.Rectangle{}
	if pr.Kind == "create" {
		card := row(y, candH)
		rrectAt(gtx, card, dp(8), w.pal.field)
		name := pr.UserDisplayName
		if name == "" {
			name = pr.UserName
		}
		if name == "" {
			name = "Passkey account"
		}
		w.win.labelMid(gtx, name, 13, w.pal.ink, image.Rect(card.Min.X+dp(12), card.Min.Y+dp(6), card.Max.X-dp(12), card.Min.Y+dp(24)))
		if pr.UserName != "" && pr.UserName != name {
			w.win.labelMid(gtx, pr.UserName, 11, w.pal.dim, image.Rect(card.Min.X+dp(12), card.Min.Y+dp(24), card.Max.X-dp(12), card.Max.Y-dp(4)))
		}
		y += candH + dp(16)
	} else {
		for i, c := range pr.Candidates {
			card := row(y, candH-dp(4))
			col := w.pal.field
			if i == pk.selected {
				col = over(w.pal.field, w.pal.accent, 0x30)
			}
			rrectAt(gtx, card, dp(8), col)
			if i == pk.selected {
				rrectAt(gtx, image.Rect(card.Min.X, card.Min.Y+dp(8), card.Min.X+dp(3), card.Max.Y-dp(8)), dp(2), w.pal.accent)
			}
			if i < len(pk.picks) {
				func() {
					defer op.Offset(card.Min).Push(gtx.Ops).Pop()
					cgtx := gtx
					cgtx.Constraints = layout.Exact(card.Size())
					pk.picks[i].Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: card.Size()}
					})
				}()
			}
			name := c.UserDisplay
			if name == "" {
				name = c.UserName
			}
			if name == "" {
				name = pr.RP
			}
			w.win.labelMid(gtx, name, 13, w.pal.ink, image.Rect(card.Min.X+dp(12), card.Min.Y+dp(5), card.Max.X-dp(12), card.Min.Y+dp(23)))
			if c.UserName != "" && c.UserName != name {
				w.win.labelMid(gtx, c.UserName, 11, w.pal.dim, image.Rect(card.Min.X+dp(12), card.Min.Y+dp(23), card.Max.X-dp(12), card.Max.Y-dp(4)))
			}
			y += candH
		}
		y += dp(12)
	}

	tonal, tonalInk := w.tonal()
	x := width - pad
	button := func(c *widget.Clickable, name, label string, main bool) {
		bw := max(dp(76), w.win.weighedWidth(gtx, label, 13, font.Medium)+dp(28))
		b := image.Rect(x-bw, y, x, y+dp(36))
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
		bgtx := gtx
		bgtx.Constraints = layout.Exact(b.Size())
		c.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			defer op.Offset(image.Pt((b.Dx()-w.win.weighedWidth(gtx, label, 13, font.Medium))/2, dp(9))).Push(gtx.Ops).Pop()
			w.win.weighed(gtx, label, 13, font.Medium, ink)
			return layout.Dimensions{Size: b.Size()}
		})
	}
	if onMac {
		button(&pk.yes, "yes", primary, true)
		button(&pk.no, "no", "Cancel", false)
	} else {
		button(&pk.no, "no", "Cancel", false)
		button(&pk.yes, "yes", primary, true)
	}
	for k, r := range at {
		at[k] = r.Add(image.Pt(left, top))
	}
	pk.at = at
}

func rrectAt(gtx layout.Context, r image.Rectangle, rad int, col color.NRGBA) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	rrect(gtx, r.Size(), rad, col)
}

func (w *Tab) passkeyAnswered(gtx layout.Context, pr *passkey.Prompt) bool {
	pk := &w.pk
	yes, no := pk.yes.Clicked(gtx), pk.no.Clicked(gtx)
	for i := range pk.picks {
		if pk.picks[i].Clicked(gtx) {
			pk.selected = i
		}
	}
	for {
		ev, ok := gtx.Event(
			pointer.Filter{Target: &pk.scrim, Kinds: pointer.Press | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
			key.FocusFilter{Target: &pk.scrim},
			key.Filter{Focus: &pk.scrim, Name: key.NameEscape},
			key.Filter{Focus: &pk.yes, Name: key.NameEscape},
			key.Filter{Focus: &pk.no, Name: key.NameEscape},
			key.Filter{Focus: &pk.scrim, Name: key.NameReturn},
			key.Filter{Focus: &pk.scrim, Name: key.NameEnter},
			key.Filter{Focus: &pk.scrim, Name: key.NameUpArrow},
			key.Filter{Focus: &pk.scrim, Name: key.NameDownArrow},
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			switch e.Name {
			case key.NameEscape:
				no = true
			case key.NameReturn, key.NameEnter:
				yes = true
			case key.NameUpArrow:
				if len(pr.Candidates) > 0 && pk.selected > 0 {
					pk.selected--
				}
			case key.NameDownArrow:
				if len(pr.Candidates) > 0 && pk.selected+1 < len(pr.Candidates) {
					pk.selected++
				}
			}
		}
	}
	if !yes && !no {
		return false
	}
	pk.mu.Lock()
	pk.shown = nil
	sel := pk.selected
	pk.mu.Unlock()
	if yes && !no {
		var chosen []byte
		if sel >= 0 && sel < len(pr.Candidates) {
			chosen = pr.Candidates[sel].CredentialID
		}
		pr.Approve(chosen)
	} else {
		pr.Cancel()
	}
	return true
}
