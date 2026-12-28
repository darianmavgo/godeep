package gomiumgio

import (
	"context"
	"errors"
	"image"
	"image/color"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// Chromium's question whether to save a password, and what fills in the forms
// of pages (package content's logins.go). The passwords are in godeep.db,
// encrypted (pkg/settings, weblogins.go). None goes into a log or a message.

// savePasswords is the setting "Offer to save passwords and passkeys". What is
// saved is filled in without it too.
const savePasswords = "preference.credentials_enable_service"

// saveStays is how long the question stays at least when the page is left
// (ManagePasswordsUIController).
const saveStays = 5 * time.Second

// signIns are a tab's.
type signIns struct {
	mu   sync.Mutex
	sent *content.SignIn // told by a page, on its goroutine
	done bool
	ask  *saveQuestion   // to come up
	kept *content.SignIn // given by a page to be saved
	news *importNews     // of a file

	importing *passwordFile

	// Of the window's goroutine:
	waits                   *content.SignIn // for the page that comes
	on                      *content.Page   // the one that sent it
	shown                   *saveQuestion
	since                   time.Time
	name                    widget.Editor
	yes, no, look, closeBtn widget.Clickable
	seen                    bool // the password is
	at                      map[string]image.Rectangle
}

// saveQuestion is whether to save a sign-in.
type saveQuestion struct {
	content.SignIn
	update bool
	page   *content.Page // that was shown then
}

// savedLogins gives the pages of a tab what is saved.
type savedLogins struct {
	w *Tab
	f *fetch.Fetcher
}

func (l savedLogins) Logins(ctx context.Context, origin string) (out []content.Login) {
	all, err := l.w.win.saved.WebLoginsOf(ctx, origin)
	if err != nil {
		return nil
	}
	for _, a := range all {
		out = append(out, content.Login{Username: a.Username, Password: a.Password})
	}
	return out
}

func (l savedLogins) Sent(s content.SignIn, done bool) {
	n := &l.w.signs
	n.mu.Lock()
	n.sent, n.done = &s, done
	n.mu.Unlock()
	l.w.poke()
}

// passwords is what pages get, or nil if nothing keeps any.
func (w *Tab) passwords() content.Passwords {
	if w.win.saved == nil {
		return nil
	}
	return savedLogins{w, w.win.ensureFetcher()}
}

// takeSignIn finds out whether a sign-in went well, as Chromium does: another
// page came, without an error, and it doesn't ask for the same again.
func (w *Tab) takeSignIn(now time.Time) {
	n := &w.signs
	n.mu.Lock()
	sent, done, ask, kept := n.sent, n.done, n.ask, n.kept
	n.sent, n.ask, n.kept = nil, nil, nil
	n.mu.Unlock()
	if sent != nil {
		if n.waits, n.on = sent, w.web.page; done {
			n.waits = nil
			w.signedIn(*sent)
		}
	}
	if kept != nil { // instead of what its form would say
		n.waits = nil
		w.keptByPage(*kept)
	}
	if s := n.waits; s != nil && !w.loading && w.web.shown() != nil && w.web.page != n.on {
		n.waits, n.on = nil, nil
		p := w.web.page
		if w.err == nil && !failedPage(p) && !lessSafe(s.Origin, p.URL) && !p.AsksAgain(*s) {
			w.signedIn(*s)
		}
	}
	if ask != nil && ask.page == w.web.page {
		n.shown, n.since, n.seen = ask, now, false
		n.yes, n.no, n.look, n.closeBtn = widget.Clickable{}, widget.Clickable{}, widget.Clickable{}, widget.Clickable{}
		n.name = widget.Editor{SingleLine: true}
		n.name.SetText(ask.Username)
	}
	if n.shown != nil && n.shown.page != w.web.page && now.Sub(n.since) > saveStays {
		n.shown = nil
	}
}

// failedPage reports whether the server answered with an error.
func failedPage(p *content.Page) bool {
	for _, e := range p.NetworkSnapshot() {
		if e.Kind == "document" {
			return e.Status >= 400
		}
	}
	return false
}

// lessSafe reports whether at is the same host without https.
func lessSafe(origin, at string) bool {
	a, err := url.Parse(origin)
	b, err2 := url.Parse(at)
	return err == nil && err2 == nil && a.Scheme == "https" && b.Scheme == "http" && a.Hostname() == b.Hostname()
}

// signedIn asks whether to save s, or notes that what is saved was used.
func (w *Tab) signedIn(s content.SignIn) {
	if w.win.incognito() {
		return // nothing is saved, not even that a password was used
	}
	st, page := w.opt.Store, w.web.page
	offer := w.win.ensureFetcher().Mode().Bool(savePasswords) && !w.win.driven() // as Chromium with --enable-automation
	auto := w.win.ensureFetcher().Mode().Bool(autoSignIn) && !w.win.driven()
	if st == nil {
		return
	}
	w.win.keep("gomium-passwords", func(ctx context.Context) {
		known, err := st.WebLoginsOf(ctx, s.Origin)
		if err != nil {
			return
		}
		q := &saveQuestion{SignIn: s, page: page}
		switch i := loginFor(known, s); {
		case i >= 0 && known[i].Password == s.Password:
			_ = st.WebLoginUsed(ctx, known[i].Origin, known[i].Username)
			w.usedByHand(ctx, known[i], auto)
			return
		case i >= 0:
			q.Username, q.update = known[i].Username, true
		}
		if never, err := st.WebLoginNevers(ctx); !offer || err != nil || slices.Contains(never, s.Origin) {
			return
		}
		w.signs.mu.Lock()
		w.signs.ask = q
		w.signs.mu.Unlock()
		w.poke()
	})
}

// loginFor is the saved login that s was made with or changes, or -1.
func loginFor(known []settings.WebLogin, s content.SignIn) int {
	find := func(ok func(l settings.WebLogin) bool) int { return slices.IndexFunc(known, ok) }
	if s.Username != "" {
		return find(func(l settings.WebLogin) bool { return l.Username == s.Username })
	}
	if i := find(func(l settings.WebLogin) bool { return l.Password == s.Password }); i >= 0 {
		return i
	}
	if s.Old != "" {
		if i := find(func(l settings.WebLogin) bool { return l.Password == s.Old }); i >= 0 {
			return i
		}
	}
	return find(func(l settings.WebLogin) bool { return l.Username == "" })
}

// answerSave does what the person says: "save", "never", or "" for not now.
func (w *Tab) answerSave(answer string) {
	n := &w.signs
	q, name := n.shown, strings.TrimSpace(n.name.Text())
	n.shown = nil
	n.name = widget.Editor{}
	st := w.opt.Store
	if q == nil || st == nil || answer == "" {
		return
	}
	w.win.keep("gomium-passwords", func(ctx context.Context) {
		var err error
		if answer == "never" {
			err = st.WebLoginNever(ctx, q.Origin, true)
		} else {
			l := settings.WebLogin{Action: q.Action, UsernameField: q.User, PasswordField: q.Pass, Used: 1, LastUsed: time.Now().UnixMilli()}
			l.Origin, l.Username, l.Password = q.Origin, name, q.Password
			err = errors.Join(st.WebLoginSave(ctx, l), st.WebLoginAsksNot(ctx, q.Origin, name))
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		switch {
		case err != nil:
			w.savedAs.Store(&[]string{"Couldn't save that: " + err.Error()}[0])
		case answer == "save":
			w.savedAs.Store(&[]string{"Password saved"}[0])
		}
		w.poke()
	})
}

// saveOverlay draws the question under the address, if nothing else is there.
func (w *Tab) saveOverlay(gtx layout.Context) {
	w.takeSignIn(gtx.Now)
	w.takeNews()
	if s := w.savedAs.Swap(nil); s != nil {
		w.showActionToast(*s, 3*time.Second)
	}
	n := &w.signs
	if n.shown == nil || w.asked.shown != nil || w.web.full {
		return
	}
	early := gtx.Now.Sub(n.since) < questionReady
	for _, b := range []struct {
		c      *widget.Clickable
		answer string
	}{{&n.yes, "save"}, {&n.no, map[bool]string{false: "never"}[n.shown.update]}, {&n.closeBtn, ""}} {
		if b.c.Clicked(gtx) && !early && !w.win.driven() {
			w.answerSave(b.answer)
			return
		}
	}
	if n.look.Clicked(gtx) && !early && !w.win.driven() {
		n.seen = !n.seen
	}
	q := n.shown
	// Under the right end of the address, where Chromium has its key.
	w.bubbleAt(gtx, w.omni.rect.Max.X-gtx.Dp(320), &n.at, 320, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad, x0, btn := gtx.Dp(16), gtx.Dp(28), gtx.Dp(36)
		bg, ink := w.tonal()
		title := map[bool]string{false: "Save password", true: "Update password"}[q.update]
		if q.Foreign {
			title += " for " + siteShown(q.Origin)
		}
		y := pad + w.wrapped(gtx, title+"?", 16, image.Pt(pad, pad), width-2*pad-x0) + gtx.Dp(16)
		w.win.iconButton(gtx, &n.closeBtn, image.Rect(width-gtx.Dp(12)-x0, gtx.Dp(12), width-gtx.Dp(12), gtx.Dp(12)+x0), "close", 16, x0/2, color.NRGBA{}, w.pal.icon, true)
		left := pad + gtx.Dp(76)
		row := func(name string) image.Rectangle {
			r := image.Rect(left, y, width-pad, y+btn)
			w.win.labelMid(gtx, name, 13, w.pal.ink, image.Rect(pad, y, left, y+btn))
			at[name] = r
			y += btn + gtx.Dp(8)
			return r
		}
		r := row("Username")
		func() {
			defer op.Offset(r.Min).Push(gtx.Ops).Pop()
			rrect(gtx, r.Size(), gtx.Dp(8), withAlpha(w.pal.ink, 0x14))
			gtx := gtx
			gtx.Constraints = layout.Exact(r.Size())
			layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					e := material.Editor(w.th, &n.name, "")
					e.Font, e.TextSize = prose, unit.Sp(13)
					e.Color, e.SelectionColor = w.pal.ink, withAlpha(w.pal.accent, 0x60)
					return e.Layout(gtx)
				})
			})
		}()
		r = row("Password")
		text, icon := strings.Repeat("•", len([]rune(q.Password))), "visible"
		if n.seen {
			text, icon = q.Password, "unseen"
		}
		w.win.labelMid(gtx, text, 13, w.pal.ink, image.Rect(r.Min.X+gtx.Dp(8), r.Min.Y, r.Max.X-x0-gtx.Dp(4), r.Max.Y))
		eye := image.Rect(r.Max.X-x0, r.Min.Y+gtx.Dp(4), r.Max.X, r.Min.Y+gtx.Dp(4)+x0)
		at["Show password"] = eye
		w.win.iconButton(gtx, &n.look, eye, icon, 20, x0/2, color.NRGBA{}, w.pal.icon, true)
		y += gtx.Dp(8)
		names := [2]string{"Never", "Save"}
		if q.update {
			names = [2]string{"No thanks", "Update password"}
		}
		first, second := &n.no, &n.yes // Save is where the system has its OK
		if runtime.GOOS == "windows" {
			first, second, names = second, first, [2]string{names[1], names[0]}
		}
		bx := width - pad
		for i, c := range []*widget.Clickable{second, first} {
			name := names[1-i]
			bw := w.win.labelWidth(gtx, name, 13) + 2*gtx.Dp(16)
			at[name] = image.Rect(bx-bw, y, bx, y+btn)
			if c == &n.yes { // the prominent one
				w.textButton(gtx, c, at[name], name, ink, bg)
			} else {
				w.textButton(gtx, c, at[name], name, bg, ink)
			}
			bx -= bw + gtx.Dp(8)
		}
		return y + btn + pad
	})
}
