package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// Automatic sign-in, by the rules of Chromium 162's credential manager
// (components/password_manager/core/browser/credential_manager_impl.cc,
// chrome/browser/ui/views/passwords): a page asks with navigator.credentials.
// It gets the one login of its origin at once if the setting is on, if the
// person has been told of it, and if they haven't signed out since. Else they
// pick, or the page gets none.

const (
	autoSignIn     = "preference.credentials_enable_autosignin"
	signingInStays = 3 * time.Second
	accountRows    = 7 // of the list, then it scrolls by turning pages
	signInText     = "Password Manager remembers how you signed in and automatically signs you in when possible. When off, you'll be asked for confirmation every time."
)

// autoPrefs is kept in godeep.db under the key autosignin.
type autoPrefs struct {
	Told bool `json:"told"` // the dialog that explains it has been answered
}

func autoTable(st *settings.Store) settings.Table[autoPrefs] {
	return settings.ForPackage[autoPrefs](st, "godeep/apps/gomium/gomiumgio")
}

func toldOfAutoSignIn(ctx context.Context, st *settings.Store) bool {
	p, ok, err := autoTable(st).Get(ctx, "autosignin")
	return err != nil || ok && p.Told // rather no dialog than one again and again
}

// autoSigns are a tab's.
type autoSigns struct {
	mu     sync.Mutex
	ask    *accountAsk
	as     string // who is being signed in
	tells  bool   // the dialog that explains it is to come up
	missed content.SignIn

	// Of the window's goroutine:
	asSince, toldSince time.Time
	yes, no            widget.Clickable
	at                 map[string]image.Rectangle
	scrim              int
}

// accountAsk is a page's question which account to use.
type accountAsk struct {
	origin string
	users  []string
	answer chan int // which of them, or -1

	since time.Time
	from  int // the first that shows
	rows  []widget.Clickable
	more  widget.Clickable
}

func (a *accountAsk) says(i int) {
	select {
	case a.answer <- i:
	default:
	}
}

// Login is part of content.SiteLogins. It is called on a goroutine of its own.
func (l savedLogins) Login(ctx context.Context, origin, mediation string) *content.Login {
	w, st, s := l.w, l.w.win.saved, &l.w.autos
	if l.driven() {
		return nil
	}
	all, err := st.WebLoginsOf(ctx, origin)
	all = slices.DeleteFunc(all, func(a settings.WebLogin) bool { return a.Username == "" })
	if err != nil || len(all) == 0 {
		return nil
	}
	private := w.win.incognito()
	on, told := l.f.Mode().Bool(autoSignIn) && !private, toldOfAutoSignIn(ctx, st)
	give := func(a settings.WebLogin) *content.Login {
		if l.driven() {
			return nil
		}
		if !private {
			_ = st.WebLoginUsed(ctx, a.Origin, a.Username)
		}
		return &content.Login{Username: a.Username, Password: a.Password}
	}
	if len(all) == 1 && on && mediation != "required" {
		if told && !all[0].Asks {
			s.mu.Lock()
			s.as = all[0].Username
			s.mu.Unlock()
			w.poke()
			return give(all[0])
		}
		if mediation == "silent" { // to be explained once they have signed in with it
			s.mu.Lock()
			s.missed = content.SignIn{Origin: origin, Login: content.Login{Username: all[0].Username}}
			s.mu.Unlock()
		}
	}
	if mediation == "silent" {
		return nil
	}
	ask := &accountAsk{origin: origin, answer: make(chan int, 1), rows: make([]widget.Clickable, len(all))}
	for _, a := range all {
		ask.users = append(ask.users, a.Username)
	}
	s.mu.Lock()
	if s.ask != nil {
		s.ask.says(-1)
	}
	s.ask = ask
	s.mu.Unlock()
	w.poke()
	which := -1
	select {
	case which = <-ask.answer:
	case <-ctx.Done():
	}
	s.mu.Lock()
	if s.ask == ask {
		s.ask = nil
	}
	s.tells = s.tells || which >= 0 && len(all) == 1 && on && !told
	s.mu.Unlock()
	w.poke()
	if which < 0 {
		return nil
	}
	if on {
		_ = st.WebLoginAsksNot(ctx, all[which].Origin, all[which].Username)
	}
	return give(all[which])
}

// Keep is part of content.SiteLogins.
func (l savedLogins) Keep(origin string, login content.Login) {
	n := &l.w.signs
	n.mu.Lock()
	n.kept = &content.SignIn{Login: login, Origin: origin}
	n.mu.Unlock()
	l.w.poke()
}

// SignedOut is part of content.SiteLogins.
func (l savedLogins) SignedOut(origin string) {
	l.w.win.keep("gomium-passwords", func(ctx context.Context) { _ = l.w.opt.Store.WebLoginsAsk(ctx, origin) })
}

func (l savedLogins) driven() bool { return l.f.Automated != nil && l.f.Automated(time.Now()) }

// keptByPage saves what a page has given to navigator.credentials.store: a
// login that is there gets the new password, and for another the person is
// asked.
func (w *Tab) keptByPage(s content.SignIn) {
	st, page, m := w.opt.Store, w.web.page, w.win.ensureFetcher().Mode()
	if st == nil || w.win.incognito() || !m.Bool(savePasswords) || w.win.driven() {
		return
	}
	w.win.keep("gomium-passwords", func(ctx context.Context) {
		known, err := st.WebLoginsOf(ctx, s.Origin)
		if err != nil {
			return
		}
		i := slices.IndexFunc(known, func(l settings.WebLogin) bool { return l.Username == strings.TrimSpace(s.Username) })
		if i < 0 {
			if never, err := st.WebLoginNevers(ctx); err != nil || slices.Contains(never, s.Origin) {
				return
			}
			w.signs.mu.Lock()
			w.signs.ask = &saveQuestion{SignIn: s, page: page}
			w.signs.mu.Unlock()
			w.poke()
			return
		}
		l := known[i]
		changed := l.Password != s.Password
		l.Password, l.Note, l.Used, l.LastUsed = s.Password, "", l.Used+1, time.Now().UnixMilli()
		if st.WebLoginSave(ctx, l) != nil || st.WebLoginAsksNot(ctx, l.Origin, l.Username) != nil || !changed {
			return
		}
		w.savedAs.Store(&[]string{"Password updated"}[0])
		w.poke()
	})
}

// usedByHand is told of a sign-in with a saved login that the person has made
// themself. If the page could have had it automatically, they are told of that.
func (w *Tab) usedByHand(ctx context.Context, l settings.WebLogin, on bool) {
	st, s := w.opt.Store, &w.autos
	_ = st.WebLoginAsksNot(ctx, l.Origin, l.Username)
	told := toldOfAutoSignIn(ctx, st)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.missed.Origin == l.Origin && s.missed.Username == l.Username {
		s.missed = content.SignIn{}
		s.tells = s.tells || on && !told
		w.poke()
	}
}

// autoOverlay draws who is being signed in, the accounts to pick from, and the
// dialog that explains automatic sign-in.
func (w *Tab) autoOverlay(gtx layout.Context) {
	s := &w.autos
	s.mu.Lock()
	ask, as, tells := s.ask, s.as, s.tells
	s.as = ""
	s.mu.Unlock()
	if as != "" {
		s.asSince, w.signedAs = gtx.Now, as
	}
	switch {
	case w.modal():
	case ask != nil:
		w.chooseAccount(gtx, ask)
	case tells:
		w.explainAutoSignIn(gtx)
	case w.signedAs != "" && gtx.Now.Sub(s.asSince) < signingInStays:
		gtx.Execute(op.InvalidateCmd{At: s.asSince.Add(signingInStays)})
		w.bubbleAt(gtx, w.omni.rect.Max.X-gtx.Dp(320), &s.at, 320, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
			pad := gtx.Dp(16)
			y := pad + w.wrapped(gtx, "Signing in as", 13, image.Pt(pad, pad), width-2*pad)
			return y + w.wrapped(gtx, w.signedAs, 16, image.Pt(pad, y), width-2*pad) + pad
		})
	default:
		w.signedAs = ""
	}
}

// overPage takes the clicks and keys that would go to the page under a dialog,
// and reports whether Esc was one.
func (w *Tab) overPage(gtx layout.Context, since *time.Time) (esc bool) {
	s := &w.autos
	if since.IsZero() {
		*since = gtx.Now
		gtx.Execute(key.FocusCmd{Tag: &s.scrim})
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.scrim, Kinds: pointer.Press | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}},
			key.FocusFilter{Target: &s.scrim}, key.Filter{Focus: &s.scrim, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			esc = true
		}
	}
	under := clip.Rect(image.Rect(0, gtx.Dp(barH), gtx.Constraints.Max.X, gtx.Constraints.Max.Y)).Push(gtx.Ops)
	event.Op(gtx.Ops, &s.scrim)
	pointer.CursorDefault.Add(gtx.Ops)
	under.Pop()
	return esc
}

// chooseAccount is Chromium's AccountChooserDialogView.
func (w *Tab) chooseAccount(gtx layout.Context, ask *accountAsk) {
	s := &w.autos
	if ask.since.IsZero() {
		s.yes, s.no = widget.Clickable{}, widget.Clickable{}
	}
	if w.overPage(gtx, &ask.since) || s.no.Clicked(gtx) {
		ask.says(-1)
		return
	}
	ready := gtx.Now.Sub(ask.since) >= questionReady && !w.win.driven()
	for i := range ask.rows {
		if ask.rows[i].Clicked(gtx) && ready {
			ask.says(i)
			return
		}
	}
	if s.yes.Clicked(gtx) && ready {
		ask.says(0)
		return
	}
	if ask.more.Clicked(gtx) {
		if ask.from += accountRows; ask.from >= len(ask.users) {
			ask.from = 0
		}
	}
	w.midBubble(gtx, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad, row := gtx.Dp(20), gtx.Dp(40)
		y := pad + w.wrapped(gtx, "Sign in as", 16, image.Pt(pad, pad), width-2*pad)
		y += gtx.Dp(4) + w.wrapped(gtx, siteShown(ask.origin), 13, image.Pt(pad, y+gtx.Dp(4)), width-2*pad) + gtx.Dp(12)
		for i := ask.from; i < min(len(ask.users), ask.from+accountRows); i++ {
			r := image.Rect(pad, y, width-pad, y+row)
			at[ask.users[i]] = r
			w.textButton(gtx, &ask.rows[i], r, ask.users[i], color.NRGBA{}, w.pal.ink)
			y += row
		}
		y += gtx.Dp(12)
		names := []string{"Cancel"}
		buttons := []*widget.Clickable{&s.no}
		if len(ask.users) == 1 {
			names, buttons = append(names, "Sign in"), append(buttons, &s.yes)
		} else if len(ask.users) > accountRows {
			names, buttons = append(names, "More"), append(buttons, &ask.more)
		}
		return w.buttonRow(gtx, y, width-pad, at, names, buttons, len(ask.users) == 1) + pad
	})
}

// explainAutoSignIn is Chromium's AutoSigninFirstRunDialogView.
func (w *Tab) explainAutoSignIn(gtx layout.Context) {
	s := &w.autos
	if s.toldSince.IsZero() {
		s.yes, s.no = widget.Clickable{}, widget.Clickable{}
	}
	closed := w.overPage(gtx, &s.toldSince)
	ready := gtx.Now.Sub(s.toldSince) >= questionReady && !w.win.driven()
	ok, off := s.yes.Clicked(gtx) && ready, s.no.Clicked(gtx) && ready
	if closed || ok || off {
		s.mu.Lock()
		s.tells = false
		s.mu.Unlock()
		s.toldSince = time.Time{}
		if off {
			w.setSetting(autoSignIn, "false")
		}
		if st := w.opt.Store; !closed && st != nil {
			w.win.keep("gomium-passwords", func(ctx context.Context) { _ = autoTable(st).Put(ctx, "autosignin", autoPrefs{Told: true}) })
		}
		return
	}
	w.midBubble(gtx, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		pad := gtx.Dp(20)
		y := pad + w.wrapped(gtx, "Sign in easily", 16, image.Pt(pad, pad), width-2*pad) + gtx.Dp(12)
		y += w.wrapped(gtx, signInText, 13, image.Pt(pad, y), width-2*pad) + gtx.Dp(20)
		return w.buttonRow(gtx, y, width-pad, at, []string{"Turn off", "OK, got it"}, []*widget.Clickable{&s.no, &s.yes}, true) + pad
	})
}

func (w *Tab) midBubble(gtx layout.Context, draw func(gtx layout.Context, width int, at map[string]image.Rectangle) int) {
	w.bubbleAt(gtx, (gtx.Constraints.Max.X-gtx.Dp(448))/2, &w.autos.at, 448, draw)
}

// buttonRow draws buttons that end at x, and returns where they end below. main:
// the last is the prominent one.
func (w *Tab) buttonRow(gtx layout.Context, y, x int, at map[string]image.Rectangle, names []string, buttons []*widget.Clickable, main bool) int {
	bg, ink := w.tonal()
	high := gtx.Dp(36)
	for i := len(names) - 1; i >= 0; i-- {
		wide := w.win.labelWidth(gtx, names[i], 13) + 2*gtx.Dp(16)
		at[names[i]] = image.Rect(x-wide, y, x, y+high)
		if main && i == len(names)-1 {
			w.textButton(gtx, buttons[i], at[names[i]], names[i], ink, bg)
		} else {
			w.textButton(gtx, buttons[i], at[names[i]], names[i], bg, ink)
		}
		x -= wide + gtx.Dp(8)
	}
	return y + high
}
