package sh

import (
	"context"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/deskmode"
	"godeep/drivers/apple/smc"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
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
		{"appearance", "Appearance", (*settingsApp).appearanceRows},
		{"desktop", "Desktop", (*settingsApp).desktopRows},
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
	wall wallBrowser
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
		if th != nil {
			cp := *th
			cp.TextSize = unit.Sp(wm.BaseFontSize)
			th = &cp
		}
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
		// Populate fast local state synchronously so Frame 1 never shows
		// zeroed values (0%, no microphone, 1 January 0001).
		fast := readFastSys(a.ctx, env)
		a.s = fast
		a.live.Store(&fast)
		return a
	}
}

// readFastSys reads the fast local state Settings needs before Frame 1:
// defaults, godeep.db prefs, wall clock, audio volume/output, mic list,
// and local display/backlight info. It avoids slow radio, network-stack,
// external-monitor, and SMC battery probes.
func readFastSys(ctx context.Context, env Env) sysState {
	var s sysState
	s.keys, s.ptr = defKeyboard, defPointer
	s.disp, s.energy, s.mic, s.night, s.zoom, s.talk = defDisplays, defEnergy, defMic, defNight, defZoom, defNarrator
	s.appear = defAppearance
	names := func(ctx context.Context) []string { return styleNames(ctx, env) }
	if st, err := deskChoices(ctx, env); err == nil {
		names = func(ctx context.Context) []string { return styleNamesIn(ctx, st) }
		s.keys, s.ptr = inputPrefs(ctx, st)
		s.clock = readClock(ctx, st)
		s.disp = deskPref(ctx, st, "displays", defDisplays)
		s.mode, s.style = deskmode.Current(ctx, st), styleInUse(ctx, st)
		s.appear = deskPref(ctx, st, "appearance", defAppearance)
		if s.appear.check() != nil {
			s.appear = defAppearance
		}
		s.swatches = readStyleSwatches(ctx, st)
		s.walls = readWallOptions(ctx, st)
		s.organs, _ = deskmode.List(ctx, st)
		s.energy = deskPref(ctx, st, "energy", defEnergy)
		s.mic = deskPref(ctx, st, "mic", defMic)
		s.night = deskPref(ctx, st, "night", defNight)
		s.zoom = deskPref(ctx, st, "zoom", defZoom)
		s.talk = deskPref(ctx, st, "narrator", defNarrator)
	} else {
		s.swatches = readStyleSwatches(ctx, nil)
		s.walls = readWallOptions(ctx, nil)
	}
	s.styles = names(ctx)
	s.now = deskNow(env)
	s.play = session.snap()
	s.mics = micNames(env)
	_, s.speeds = find[cpuModes](env)
	if b, ok := find[backlight](env); ok {
		s.nits = b.Brightness()
		s.dims = s.nits > 0
	}
	if g, _, err := findDisplay(env); err == nil {
		s.panel = g.Size()
	}
	return s
}

// readSlowSys populates slower Wi-Fi radio, external-monitor, and network-stack
// probes onto s away from the first frame.
func readSlowSys(ctx context.Context, env Env, s *sysState) {
	s.wifi, s.wifiWhy = nil, ""
	if radio, _, probed, err := findWifi(env); err != nil {
		s.wifiWhy = err.Error()
	} else if radio == nil {
		s.wifiWhy = probed
	} else {
		snap := radio.Snapshot()
		s.wifi = &snap
	}
	s.saved, _ = loadNetworks(ctx, env)
	s.port, s.mon, s.shows, s.modes = false, image.Point{}, "", nil
	if m, _ := findMonitor(env); m != nil {
		s.port = true
		if g := m.Monitor(); g != nil {
			s.mon = g.Size()
			s.shows = showingOn(m)
			if p, ok := m.(gpu.ModeSetter); ok {
				s.modes = p.Modes()
			}
		}
	}
	s.network = netName(env)
	s.net, _ = netPrefFor(ctx, env, s.network)
	s.netWhy, s.addr, s.router, s.dns, s.source = "", "", "", "", ""
	if n, err := netStackNow(ctx, env); err != nil {
		s.netWhy = strings.TrimSpace(err.Error())
	} else {
		c := n.Config()
		if c.Addr.IsValid() {
			s.addr = c.Addr.String()
		}
		if c.Gateway.IsValid() {
			s.router = c.Gateway.String()
		}
		s.dns, s.source = joinAddrs(c.DNS), n.Source()
	}
}

func mergeSlowSys(dst *sysState, prev sysState, bat *smc.Battery) {
	dst.wifi, dst.wifiWhy, dst.saved = prev.wifi, prev.wifiWhy, prev.saved
	dst.port, dst.mon, dst.shows, dst.modes = prev.port, prev.mon, prev.shows, prev.modes
	dst.network, dst.net, dst.netWhy = prev.network, prev.net, prev.netWhy
	dst.addr, dst.router, dst.dns, dst.source = prev.addr, prev.router, prev.dns, prev.source
	dst.bat = bat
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

// poll keeps live fresh while the window is open, publishing fast local
// state immediately and slow radio/monitor/network/SMC probes as they finish.
func (a *settingsApp) poll(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var slow sysState
	var bat *smc.Battery
	var batAt time.Time
	for {
		s := readFastSys(ctx, a.env)
		mergeSlowSys(&s, slow, bat)
		fastSnap := s
		a.live.Store(&fastSnap)
		a.poke()

		readSlowSys(ctx, a.env, &s)
		slow = s
		slowSnap := s
		a.live.Store(&slowSnap) // before the battery: it asks the SMC a lot
		a.poke()

		if now := time.Now(); now.Sub(batAt) > 5*time.Second {
			bat, batAt = readBattery(ctx, a.env), now
			with := s
			with.bat = bat
			a.live.Store(&with)
			a.poke()
		}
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
		s := readFastSys(a.ctx, a.env)
		readSlowSys(a.ctx, a.env, &s)
		a.done <- func() {
			a.writing--
			if a.writing == 0 {
				s.bat = a.s.bat
				a.s = s
				cp := s
				a.live.Store(&cp)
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
		key.Filter{Name: "W", Required: key.ModCommand},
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
				gtx.Execute(key.FocusCmd{})
			} else if a.wall.open {
				a.wall.open = false
			} else {
				a.close()
			}
		case "W":
			a.close()
		case key.NameUpArrow:
			a.pane = max(0, a.pane-1)
		case key.NameDownArrow:
			a.pane = min(len(settingsPanes)-1, a.pane+1)
		}
	}
}

func (a *settingsApp) sidebar(gtx layout.Context) layout.Dimensions {
	return panel.Sidebar(gtx, a.th, style.SideWidth, func(gtx layout.Context) layout.Dimensions {
		rows := []layout.FlexChild{layout.Rigid(layout.Spacer{Height: 10}.Layout)}
		for i, p := range settingsPanes {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Row(gtx, a.th, &a.side[i], i == a.pane, panel.Line(a.th, 14, p.name, a.th.Fg))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (a *settingsApp) body(gtx layout.Context) layout.Dimensions {
	p := settingsPanes[a.pane]
	rows := []layout.Widget{a.text("Reading the settings…")}
	if a.live.Load() != nil || a.ctx == nil { // not zeros for what isn't known yet
		rows = p.rows(a)
	}
	return layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 10}.Layout(gtx, panel.Title(a.th, p.name))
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
					c = style.Bad
				}
				l := material.Label(a.th, 13, a.note)
				l.Color, l.MaxLines = c, 2
				return layout.Inset{Top: 8}.Layout(gtx, l.Layout)
			}),
		)
	})
}

func (a *settingsApp) muted() color.NRGBA { return panel.Muted(a.th) }

// head is a section's title, text an explanation.
func (a *settingsApp) head(s string) layout.Widget { return panel.Head(a.th, s) }
func (a *settingsApp) text(s string) layout.Widget { return panel.Note(a.th, s) }

// row is a title with what it means under it, and a control on the right.
func (a *settingsApp) row(title, sub string, control layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: style.RowGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				kids := []layout.FlexChild{layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lines := []layout.FlexChild{layout.Rigid(panel.Line(a.th, 14, title, a.th.Fg))}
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
		return panel.Button(a.th, b, label)(gtx)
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
		return panel.Switch(a.th, b, id)(gtx)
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
			if i == cur {
				return panel.Primary(a.th, b, o)(gtx)
			}
			return panel.Button(a.th, b, o)(gtx)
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
				return layout.Inset{Left: 8}.Layout(gtx, panel.Line(a.th, 12, show(at()), a.muted()))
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
		return panel.Field(gtx, a.th, &e.Editor, hint)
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
