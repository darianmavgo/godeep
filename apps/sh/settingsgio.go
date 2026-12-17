package sh

import (
	"context"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/drivers/apple/smc"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
)

// The Settings window (Cmd+,): every choice of the system in one place, as
// in macOS. A pane is a list of rows; a row's control writes its choice to
// godeep.db like the command of the same name does, and the desktop's
// housekeeper applies it. The window keeps no state of its own beyond what
// is being typed.

const settingsTitle = "Settings"

// settingsPane is one entry of the sidebar.
type settingsPane struct {
	id, name string
	rows     func(*settingsApp) []layout.Widget
}

// settingsPanes in the sidebar's order.
var settingsPanes []settingsPane

func init() {
	settingsPanes = []settingsPane{
		{"wi-fi", "Wi-Fi", (*settingsApp).wifiRows},
		{"bluetooth", "Bluetooth", nil}, // the Bluetooth window's own contents
		{"network", "Network", (*settingsApp).networkRows},
		{"displays", "Displays", (*settingsApp).displayRows},
		{"sound", "Sound", (*settingsApp).soundRows},
		{"battery", "Battery", (*settingsApp).batteryRows},
		{"keyboard", "Keyboard", (*settingsApp).keyboardRows},
		{"trackpad", "Trackpad & Mouse", (*settingsApp).pointerRows},
		{"clock", "Date & Time", (*settingsApp).clockRows},
		{"accessibility", "Accessibility", (*settingsApp).accessRows},
	}
	builtins["prefs"] = builtin{"prefs [PANE]: the Settings window (Cmd+,): wi-fi, bluetooth, network, ...", prefsCmd}
}

func prefsCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	pane := ""
	if len(args) > 0 {
		pane = strings.ToLower(args[0])
	}
	if env.OpenGio == nil {
		return errNeedsDesktop("prefs")
	}
	return env.OpenGio(ctx, settingsTitle, newSettingsApp(env, pane, ""))
}

// openSettings opens the window on a pane. ssid: the Wi-Fi network whose
// password it asks for.
func (dk *desktop) openSettings(pane, ssid string) {
	_ = dk.openGioSized(settingsTitle, image.Pt(920, 640), newSettingsApp(dk.env, pane, ssid))
}

type settingsApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	p     *proc.Proc
	wake  chan struct{}
	done  chan func() // results of work, run on the frame's goroutine

	pane    int
	note    string
	bad     bool
	writing int // work under way: the polled state may be older than the window's

	live  atomic.Pointer[sysState] // what the poller read last
	s     sysState                 // what the window shows
	side  []widget.Clickable
	list  widget.List
	bt    *btGioApp
	click map[string]*widget.Clickable
	bools map[string]*widget.Bool
	float map[string]*slideState
	edits map[string]*editState

	wifi wifiPane
	net  netPane
	mic  micMeterState
}

type slideState struct {
	widget.Float
	held bool
}

type editState struct {
	widget.Editor
	set string // the text last put in by the window
	ok  bool
}

func newSettingsApp(env Env, pane, ssid string) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &settingsApp{env: env, th: th, close: close, ctx: context.Background(),
			wake: make(chan struct{}, 1), done: make(chan func(), 64),
			side:  make([]widget.Clickable, len(settingsPanes)),
			click: map[string]*widget.Clickable{}, bools: map[string]*widget.Bool{},
			float: map[string]*slideState{}, edits: map[string]*editState{}}
		a.list.Axis = layout.Vertical
		a.wifi.ask = ssid
		for i, p := range settingsPanes {
			if p.id == pane || strings.ToLower(p.name) == pane {
				a.pane = i
			}
		}
		return a
	}
}

func (a *settingsApp) Closed() {
	a.mic.stop()
	if a.bt != nil {
		a.bt.Closed()
	}
}

func (a *settingsApp) Wake() <-chan struct{} { return a.wake }

func (a *settingsApp) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Window gives the app its lifetime and starts the poller.
func (a *settingsApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx, a.p = ctx, p
	p.Go(func(context.Context) { a.poll(ctx) })
}

// poll keeps live fresh while the window is open.
func (a *settingsApp) poll(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var bat *smc.Battery
	var batAt time.Time
	for {
		s := readSys(ctx, a.env)
		if now := time.Now(); now.Sub(batAt) > 5*time.Second { // it asks the SMC a lot
			bat, batAt = readBattery(ctx, a.env), now
		}
		s.bat = bat
		a.live.Store(&s)
		a.poke()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// work runs f away from the window's goroutine, then then (with what went
// wrong, if anything) on it.
func (a *settingsApp) work(f func(context.Context) error, then func(error)) {
	a.writing++
	end := func(err error) {
		s := readSys(a.ctx, a.env)
		a.done <- func() {
			a.writing--
			if a.writing == 0 {
				s.bat = a.s.bat
				a.s = s
			}
			a.note, a.bad = "", false
			if err != nil {
				a.note, a.bad = err.Error(), true
			}
			if then != nil {
				then(err)
			}
		}
		a.poke()
	}
	if a.p == nil || !a.p.Go(func(context.Context) { end(f(a.ctx)) }) {
		end(f(a.ctx))
	}
}

func (a *settingsApp) Frame(gtx layout.Context) {
	for more := true; more; {
		select {
		case f := <-a.done:
			f()
		default:
			more = false
		}
	}
	if s := a.live.Load(); s != nil && a.writing == 0 {
		a.s = *s
	}
	for i := range a.side {
		for a.side[i].Clicked(gtx) {
			a.pane, a.note = i, ""
			a.mic.stop()
			a.list.ScrollTo(0)
			gtx.Execute(key.FocusCmd{})
		}
	}
	a.keys(gtx)
	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{}.Layout(gtx,
		layout.Rigid(a.sidebar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if settingsPanes[a.pane].id == "bluetooth" {
				defer gioclip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				if a.bt == nil {
					a.bt = newBTGioApp(a.ctx, a.env, a.p, a.th, a.close)
					a.bt.poke = a.poke
				}
				a.bt.Frame(gtx)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			return a.body(gtx)
		}),
	)
}

// keys: Esc or Cmd+W closes, Ctrl+Tab and the arrows with Cmd go through
// the panes.
func (a *settingsApp) keys(gtx layout.Context) {
	filters := []event.Filter{key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameUpArrow, Required: key.ModCommand}, key.Filter{Name: key.NameDownArrow, Required: key.ModCommand}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			if a.wifi.ask != "" || a.wifi.other {
				a.wifi.ask, a.wifi.other = "", false
			} else {
				a.close()
			}
		case key.NameUpArrow:
			a.pane = max(0, a.pane-1)
		case key.NameDownArrow:
			a.pane = min(len(settingsPanes)-1, a.pane+1)
		}
	}
}

func (a *settingsApp) sidebar(gtx layout.Context) layout.Dimensions {
	w := gtx.Dp(190)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	paint.FillShape(gtx.Ops, btShiftColor(a.th.Bg, 10), gioclip.Rect{Max: gtx.Constraints.Max}.Op())
	rows := []layout.FlexChild{layout.Rigid(layout.Spacer{Height: 10}.Layout)}
	for i, p := range settingsPanes {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return rowButton(gtx, a.th, &a.side[i], i == a.pane, labelLine(a.th, 14, p.name, a.th.Fg))
		}))
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (a *settingsApp) body(gtx layout.Context) layout.Dimensions {
	p := settingsPanes[a.pane]
	rows := p.rows(a)
	return layout.UniformInset(unit.Dp(20)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.H6(a.th, p.name)
				l.Font.Weight = font.Bold
				return layout.Inset{Bottom: 10}.Layout(gtx, l.Layout)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.th, &a.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return rows[i](gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				c := a.muted()
				if a.bad {
					c = badColor
				}
				l := material.Label(a.th, 13, a.note)
				l.Color, l.MaxLines = c, 2
				return layout.Inset{Top: 8}.Layout(gtx, l.Layout)
			}),
		)
	})
}

var (
	badColor  = color.NRGBA{R: 0xf7, G: 0x76, B: 0x8e, A: 0xff}
	goodColor = color.NRGBA{R: 0x9e, G: 0xce, B: 0x6a, A: 0xff}
)

func (a *settingsApp) muted() color.NRGBA { return btMixColor(a.th.Fg, a.th.Bg, 0.55) }

// head is a section's title.
func (a *settingsApp) head(s string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(a.th, 12, strings.ToUpper(s))
		l.Color, l.Font.Weight = a.muted(), font.Bold
		return layout.Inset{Top: 14, Bottom: 6}.Layout(gtx, l.Layout)
	}
}

// text is an explanation.
func (a *settingsApp) text(s string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(a.th, 12, s)
		l.Color = a.muted()
		return layout.Inset{Top: 4, Bottom: 8, Left: 2}.Layout(gtx, l.Layout)
	}
}

// row is a title with what it means under it, and a control on the right.
func (a *settingsApp) row(title, sub string, control layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return btCard(gtx, btShiftColor(a.th.Bg, 10), btShiftColor(a.th.Bg, 26), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				kids := []layout.FlexChild{layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lines := []layout.FlexChild{layout.Rigid(labelLine(a.th, 14, title, a.th.Fg))}
					if sub != "" {
						l := material.Label(a.th, 12, sub)
						l.Color = a.muted()
						lines = append(lines, layout.Rigid(l.Layout))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
				})}
				if control != nil {
					kids = append(kids, layout.Rigid(layout.Spacer{Width: 12}.Layout), layout.Rigid(control))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
			})
		})
	}
}

// button is a small button; do runs when it is clicked.
func (a *settingsApp) button(id, label string, do func()) layout.Widget {
	b := a.click[id]
	if b == nil {
		b = &widget.Clickable{}
		a.click[id] = b
	}
	return func(gtx layout.Context) layout.Dimensions {
		for b.Clicked(gtx) {
			do()
		}
		return smallButton(a.th, b, label)(gtx)
	}
}

// several puts controls beside each other.
func several(ws ...layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		var kids []layout.FlexChild
		for i, w := range ws {
			if i > 0 {
				kids = append(kids, layout.Rigid(layout.Spacer{Width: 6}.Layout))
			}
			kids = append(kids, layout.Rigid(w))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	}
}

// toggle is a switch showing on; set runs when the person flips it.
func (a *settingsApp) toggle(id string, on bool, set func(bool)) layout.Widget {
	b := a.bools[id]
	if b == nil {
		b = &widget.Bool{}
		a.bools[id] = b
	}
	return func(gtx layout.Context) layout.Dimensions {
		if b.Update(gtx) {
			set(b.Value)
		} else {
			b.Value = on
		}
		s := material.Switch(a.th, b, id)
		s.Color.Enabled, s.Color.Disabled = a.th.ContrastBg, a.muted()
		s.Color.Track = btShiftColor(a.th.Bg, 40)
		return s.Layout(gtx)
	}
}

// choose offers a few options; the chosen one is filled.
func (a *settingsApp) choose(id string, options []string, cur int, set func(int)) layout.Widget {
	var ws []layout.Widget
	for i, o := range options {
		cid := id + "\x00" + o
		b := a.click[cid]
		if b == nil {
			b = &widget.Clickable{}
			a.click[cid] = b
		}
		ws = append(ws, func(gtx layout.Context) layout.Dimensions {
			for b.Clicked(gtx) {
				if i != cur {
					set(i)
				}
			}
			s := material.Button(a.th, b, o)
			s.TextSize, s.CornerRadius = 12, 6
			s.Inset = layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 10}
			if i != cur {
				s.Background, s.Color = tinted(a.th), a.th.Fg
			}
			return s.Layout(gtx)
		})
	}
	return several(ws...)
}

// slider chooses lo..hi; set runs when the person lets go, show names a
// value (also while it moves).
func (a *settingsApp) slider(id string, lo, hi, val int, show func(int) string, set func(int)) layout.Widget {
	f := a.float[id]
	if f == nil {
		f = &slideState{}
		a.float[id] = f
	}
	return func(gtx layout.Context) layout.Dimensions {
		at := func() int { return lo + int(f.Value*float32(hi-lo)+0.5) }
		f.Update(gtx)
		switch {
		case f.Dragging():
			f.held = true
		case f.held:
			f.held = false
			if v := at(); v != val {
				set(v)
				val = v
			}
			f.Value = float32(val-lo) / float32(hi-lo)
		default:
			f.Value = float32(val-lo) / float32(hi-lo)
		}
		gtx.Constraints.Min.X = min(gtx.Dp(300), gtx.Constraints.Max.X)
		gtx.Constraints.Max.X = gtx.Constraints.Min.X
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, material.Slider(a.th, &f.Float).Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(86)
				return layout.Inset{Left: 8}.Layout(gtx, labelLine(a.th, 12, show(at()), a.muted()))
			}))
	}
}

// field is a text field that shows text until the person types. mask: for
// passwords. submit runs on Return.
func (a *settingsApp) field(id, hint, text string, width unit.Dp, mask rune, submit func(string)) layout.Widget {
	e := a.edit(id, text)
	e.Mask = mask
	return func(gtx layout.Context) layout.Dimensions {
		for {
			ev, ok := e.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok && submit != nil {
				submit(e.Text())
			}
		}
		gtx.Constraints.Min.X = min(gtx.Dp(width), gtx.Constraints.Max.X)
		gtx.Constraints.Max.X = gtx.Constraints.Min.X
		c := btShiftColor(a.th.Bg, 60)
		if gtx.Focused(&e.Editor) {
			c = a.th.ContrastBg
		}
		return widget.Border{Color: c, CornerRadius: 6, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				s := material.Editor(a.th, &e.Editor, hint)
				s.TextSize, s.HintColor = 13, a.muted()
				return s.Layout(gtx)
			})
		})
	}
}

// edit is the field's state; a new text from outside replaces what it
// shows, unless the person has changed it.
func (a *settingsApp) edit(id, text string) *editState {
	e := a.edits[id]
	if e == nil {
		e = &editState{}
		e.SingleLine, e.Submit = true, true
		a.edits[id] = e
	}
	if !e.ok || e.set != text && e.Text() == e.set {
		e.SetText(text)
		e.set, e.ok = text, true
	}
	return e
}

func (a *settingsApp) typed(id string) string {
	if e := a.edits[id]; e != nil {
		return e.Text()
	}
	return ""
}
