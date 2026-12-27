package sh

import (
	"context"
	"fmt"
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
		{"overview", "Overview", nil},
		{"wi-fi", "Wi-Fi", (*settingsApp).wifiRows},
		{"bluetooth", "Bluetooth", nil}, // the Bluetooth window's own contents
		{"sound", "Audio", (*settingsApp).soundRows},
		{"network", "Network", (*settingsApp).networkRows},
		{"tailscale", "Tailscale", (*settingsApp).tailscaleRows},
		{"appearance", "Appearance", (*settingsApp).appearanceRows},
		{"desktop", "Desktop", (*settingsApp).desktopRows},
		{"displays", "Displays", (*settingsApp).displayRows},
		{"battery", "Battery", (*settingsApp).batteryRows},
		{"keyboard", "Keyboard", (*settingsApp).keyboardRows},
		{"trackpad", "Trackpad & Mouse", (*settingsApp).pointerRows},
		{"clock", "Date & Time", (*settingsApp).clockRows},
		{"accessibility", "Accessibility", (*settingsApp).accessRows},
	}
	builtins["prefs"] = builtin{"prefs [PANE]: fullscreen Settings & About System (Cmd+,): overview, wi-fi, bluetooth, audio, ...", prefsCmd}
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

// openSettings opens the merged Settings & About System window fullscreen on
// a pane (or "about:<group>"). ssid: the Wi-Fi network whose password it asks for.
func (dk *desktop) openSettings(pane, ssid string) {
	_ = dk.openGioIn(settingsTitle, func(ctx context.Context, _ int) (*wm.Window, error) {
		sz := dk.m.Size()
		w, err := dk.m.NewWindow(ctx, settingsTitle, max(200, sz.X), max(200, sz.Y))
		if err == nil {
			_ = dk.m.ToggleFullscreen(ctx, w, 1)
		}
		return w, err
	}, newSettingsApp(dk.env, pane, ssid))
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
	hwGroup int // >= 1 when showing an About System hardware group; -1 for Settings panes
	note    string
	bad     bool
	writing int // work under way: the polled state may be older than the window's

	live   atomic.Pointer[sysState] // what the poller read last
	s      sysState                 // what the window shows
	side   []widget.Clickable
	hwSide []widget.Clickable
	sideL  widget.List
	list   widget.List
	bt     *btGioApp
	about  *aboutApp
	click  map[string]*widget.Clickable
	bools  map[string]*widget.Bool
	float  map[string]*slideState
	edits  map[string]*editState

	wifi wifiPane
	net  netPane
	ts   tsPane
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
			hwGroup: -1,
			side:    make([]widget.Clickable, len(settingsPanes)),
			hwSide:  make([]widget.Clickable, max(0, len(hwGroups)-1)),
			click:   map[string]*widget.Clickable{}, bools: map[string]*widget.Bool{},
			float: map[string]*slideState{}, edits: map[string]*editState{}}
		a.sideL.Axis = layout.Vertical
		a.list.Axis = layout.Vertical
		a.wifi.ask = ssid
		a.about = newAboutApp(env, groupOverview)(th, close).(*aboutApp)
		a.about.poke = a.poke
		if pane == "" && ssid != "" {
			pane = "wi-fi"
		}
		if pane == "audio" {
			pane = "sound"
		}
		if strings.HasPrefix(pane, "about:") {
			g := strings.TrimPrefix(pane, "about:")
			if idx := hwGroupIndex(g); idx >= 1 {
				a.hwGroup = idx
				a.about.group = idx
			}
		} else if pane != "" {
			for i, p := range settingsPanes {
				if p.id == pane || strings.ToLower(p.name) == pane {
					a.pane = i
				}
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
	if env.Tailscale != nil {
		s.tsAvail = true
		s.tsState = env.Tailscale.Snapshot()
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
	s.bt, s.btWhy = nil, ""
	if h, _, err := lookupBluetooth(env); err != nil {
		s.btWhy = err.Error()
	} else if h != nil {
		snap := h.Snapshot()
		s.bt = &snap
	} else {
		s.btWhy = "No Bluetooth controller"
	}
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
	s.localIP, s.canRenew, s.ifaces, s.lanPeers = "", false, nil, nil
	ln := readLocalNetwork(ctx, env, true)
	s.ifaces = ln.Interfaces
	s.lanPeers = ln.LANPeers
	s.canRenew = ln.CanRenew
	s.localIP = ln.IP
	s.netWhy, s.addr, s.router, s.dns, s.source = ln.NetWhy, ln.Addr, ln.Router, ln.DNS, ln.Source
	if env.Tailscale != nil {
		s.tsAvail = true
		s.tsSaved, _ = loadTailscaleConfig(ctx, env)
		s.tsHasState = env.Tailscale.HasSavedState()
		snap := env.Tailscale.Snapshot()
		if snap.Running && (snap.Updated.IsZero() || time.Since(snap.Updated) > 5*time.Second) {
			tctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			_, _ = env.Tailscale.Status(tctx)
			cancel()
			snap = env.Tailscale.Snapshot()
		}
		s.tsState = snap
	}
	if env.GoShare != nil {
		s.hasGoShare = true
		pctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		s.tsAutoTrust = env.GoShare.Status(pctx).AutoTrustTailscale
		cancel()
	}
}

func mergeSlowSys(dst *sysState, prev sysState, bat *smc.Battery) {
	dst.wifi, dst.wifiWhy, dst.saved = prev.wifi, prev.wifiWhy, prev.saved
	dst.bt, dst.btWhy = prev.bt, prev.btWhy
	dst.port, dst.mon, dst.shows, dst.modes = prev.port, prev.mon, prev.shows, prev.modes
	dst.network, dst.net, dst.netWhy = prev.network, prev.net, prev.netWhy
	dst.addr, dst.router, dst.dns, dst.source = prev.addr, prev.router, prev.dns, prev.source
	dst.localIP, dst.canRenew, dst.ifaces, dst.lanPeers = prev.localIP, prev.canRenew, prev.ifaces, prev.lanPeers
	dst.tsAvail, dst.tsState, dst.tsSaved = prev.tsAvail, prev.tsState, prev.tsSaved
	dst.tsHasState, dst.tsAutoTrust, dst.hasGoShare = prev.tsHasState, prev.tsAutoTrust, prev.hasGoShare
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

// Window gives the app its lifetime and starts the poller and hardware reader.
func (a *settingsApp) Window(ctx context.Context, p *proc.Proc, w *wm.Window) {
	a.ctx, a.p = ctx, p
	p.Go(func(context.Context) { a.poll(ctx) })
	if a.about != nil {
		a.about.Window(ctx, p, w)
	}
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
			a.pane, a.hwGroup, a.note = i, -1, ""
			a.mic.stop()
			a.list.ScrollTo(0)
			gtx.Execute(key.FocusCmd{})
		}
	}
	for i := range a.hwSide {
		for a.hwSide[i].Clicked(gtx) {
			a.hwGroup, a.note = i+1, ""
			a.mic.stop()
			if a.about != nil {
				a.about.pick(i + 1)
			}
			gtx.Execute(key.FocusCmd{})
		}
	}
	a.keys(gtx)
	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{}.Layout(gtx,
		layout.Rigid(a.sidebar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.hwGroup >= 1 && a.about != nil {
				return a.aboutPane(gtx)
			}
			switch settingsPanes[a.pane].id {
			case "overview":
				return a.overviewBody(gtx)
			case "bluetooth":
				defer gioclip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				if a.bt == nil {
					a.bt = newBTGioApp(a.ctx, a.env, a.p, a.th, a.close)
					a.bt.poke = a.poke
				}
				a.bt.Frame(gtx)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			default:
				return a.body(gtx)
			}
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

func (a *settingsApp) selectPane(id string) {
	for i, p := range settingsPanes {
		if p.id == id {
			a.pane, a.hwGroup, a.note = i, -1, ""
			a.mic.stop()
			a.list.ScrollTo(0)
			return
		}
	}
}

func (a *settingsApp) sidebar(gtx layout.Context) layout.Dimensions {
	var t *hwTree
	var l *hwLive
	if a.about != nil {
		t, l = a.about.tree.Load(), a.about.live.Load()
	}
	// Sidebar items:
	//   [0..len(settingsPanes)-1]       Settings panes (Overview, Wi-Fi, Bluetooth, Audio, ...)
	//   [len(settingsPanes)]            "About System" section label
	//   [len(settingsPanes)+1..]        hwGroups[1:] (Device Tree, CPU, GPU, ...)
	nSettings := len(settingsPanes)
	nHW := len(a.hwSide)
	total := nSettings + 1 + nHW
	return panel.Sidebar(gtx, a.th, style.SideWidth+24, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.sideL).Layout(gtx, total, func(gtx layout.Context, idx int) layout.Dimensions {
			if idx < nSettings {
				p := settingsPanes[idx]
				topPad := unit.Dp(0)
				if idx == 0 {
					topPad = 8
				}
				return layout.Inset{Top: topPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return panel.Row(gtx, a.th, &a.side[idx], a.hwGroup < 0 && idx == a.pane, panel.Line(a.th, 14, p.name, a.th.Fg))
				})
			}
			if idx == nSettings {
				return layout.Inset{Top: 14, Bottom: 4, Left: 12, Right: 12}.Layout(gtx, panel.Line(a.th, 11, "ABOUT SYSTEM", a.muted()))
			}
			hi := idx - (nSettings + 1)
			g := hwGroups[hi+1]
			count := ""
			if t != nil {
				count = fmt.Sprint(len(t.inGroup(l, g.id)))
			}
			return panel.Row(gtx, a.th, &a.hwSide[hi], a.hwGroup == hi+1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.about.icon(g.kind, a.th.ContrastBg)),
					layout.Flexed(1, panel.Line(a.th, 13, g.name, a.th.Fg)),
					layout.Rigid(panel.Line(a.th, 11, count, a.muted())))
			})
		})
	})
}

func (a *settingsApp) aboutPane(gtx layout.Context) layout.Dimensions {
	t, l := a.about.tree.Load(), a.about.live.Load()
	if t == nil {
		return layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(panel.Title(a.th, aboutTitle)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if e := a.about.fail.Load(); e != nil {
						return panel.Note(a.th, *e)(gtx)
					}
					return a.about.overview(gtx, nil, nil)
				}))
		})
	}
	nodes := a.about.shown(t, l)
	return a.about.body(gtx, t, l, nodes)
}

// overviewBody is the default fullscreen landing page: Wi-Fi, Bluetooth, and
// Audio quick configuration right in the top fold, with About System (Software
// & Hardware) immediately below.
func (a *settingsApp) overviewBody(gtx layout.Context) layout.Dimensions {
	var t *hwTree
	var l *hwLive
	if a.about != nil {
		t, l = a.about.tree.Load(), a.about.live.Load()
	}
	return layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 12}.Layout(gtx, panel.Title(a.th, "System Settings & About System"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 16}.Layout(gtx, a.topFoldCards)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.about == nil {
					return layout.Dimensions{}
				}
				return a.about.overview(gtx, t, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.note == "" {
					return layout.Dimensions{}
				}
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

// topFoldCards renders Wi-Fi, Bluetooth, and Audio quick configuration on row 1
// and Local Network + Tailscale quick cards on row 2.
func (a *settingsApp) topFoldCards(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: 10}.Layout(gtx, a.quickWifiCard)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: 10}.Layout(gtx, a.quickBTCard)
				}),
				layout.Flexed(1, a.quickAudioCard),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: 10}.Layout(gtx, a.quickLocalNetCard)
				}),
				layout.Flexed(1, a.quickTailscaleCard),
			)
		}),
	)
}

func (a *settingsApp) quickLocalNetCard(gtx layout.Context) layout.Dimensions {
	name := printable(a.s.network)
	if name == "" || name == wired {
		name = "Local Network"
	}
	status := "Offline"
	if a.s.localIP != "" {
		status = name + " · " + a.s.localIP
	} else if a.s.addr != "" {
		status = name + " · " + a.s.addr
	} else if a.s.netWhy != "" {
		status = a.s.netWhy
	}
	if len(a.s.lanPeers) > 0 {
		status += fmt.Sprintf(" · %d device(s)", len(a.s.lanPeers))
	}
	btns := []layout.Widget{a.button("quick-net-open", "Network Settings", func() { a.selectPane("network") })}
	if ip := firstNonEmpty(a.s.localIP, stripCIDR(a.s.addr)); ip != "" {
		btns = append(btns, a.button("quick-net-copy", "Copy IP", func() {
			_ = copyClipboard(a.ctx, a.env, "", []byte(ip))
			a.note, a.bad = "Copied "+ip, false
		}))
	}
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(panel.Line(a.th, 15, "Local Network", a.th.Fg)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 10}.Layout(gtx, panel.Line(a.th, 13, status, a.muted()))
			}),
			layout.Rigid(several(btns...)),
		)
	})
}

func (a *settingsApp) quickTailscaleCard(gtx layout.Context) layout.Dimensions {
	ts := a.s.tsState
	status := "Unavailable"
	if a.s.tsAvail {
		switch {
		case ts.Running:
			ip := ""
			if len(ts.Status.Self.IPs) > 0 {
				ip = ts.Status.Self.IPs[0].String()
			}
			online := 0
			for _, p := range ts.Status.Peers {
				if p.Online {
					online++
				}
			}
			status = "Connected"
			if ip != "" {
				status += " · " + ip
			}
			status += fmt.Sprintf(" · %d online", online)
		case ts.AuthURL != "":
			status = "Sign in needed"
		case ts.Starting:
			status = "Connecting…"
		default:
			status = "Off"
		}
	}
	var hdr []layout.FlexChild
	hdr = append(hdr, layout.Flexed(1, panel.Line(a.th, 15, "Tailscale", a.th.Fg)))
	if a.s.tsAvail {
		on := ts.Running || ts.Starting
		hdr = append(hdr, layout.Rigid(a.toggle("quick-ts", on, func(v bool) {
			a.work(func(ctx context.Context) error {
				if v {
					return tailscaleConnect(ctx, a.env, nil)
				}
				return a.env.Tailscale.Down()
			}, nil)
		})))
	}
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, hdr...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 10}.Layout(gtx, panel.Line(a.th, 13, status, a.muted()))
			}),
			layout.Rigid(a.button("quick-ts-open", "Tailscale Settings", func() { a.selectPane("tailscale") })),
		)
	})
}

func (a *settingsApp) quickWifiCard(gtx layout.Context) layout.Dimensions {
	status := "Looking for radio…"
	on := false
	hasRadio := a.s.wifi != nil
	if a.s.wifi == nil {
		if a.s.wifiWhy != "" {
			status = a.s.wifiWhy
		}
	} else {
		snap := *a.s.wifi
		on = !snap.Off
		switch {
		case !snap.Booted:
			status = snap.State
		case snap.Off:
			status = "Off"
		case snap.Associated:
			status = printable(snap.SSID)
			if a.s.addr != "" {
				status += " · " + a.s.addr
			}
		case snap.Joining:
			status = "Joining " + printable(snap.SSID) + "…"
		default:
			status = "Not connected"
		}
	}
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		var hdr []layout.FlexChild
		hdr = append(hdr, layout.Flexed(1, panel.Line(a.th, 15, "Wi-Fi", a.th.Fg)))
		if hasRadio {
			hdr = append(hdr, layout.Rigid(a.toggle("quick-wifi", on, func(v bool) {
				if a.s.wifi != nil {
					a.s.wifi.Off = !v
				}
				a.wifi.scanned = false
				a.work(func(ctx context.Context) error {
					return setRadios(ctx, a.env, func(r *radiosPref) { r.WiFiOff = !v })
				}, nil)
			})))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, hdr...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 10}.Layout(gtx, panel.Line(a.th, 13, status, a.muted()))
			}),
			layout.Rigid(a.button("quick-wifi-open", "Wi-Fi Settings", func() { a.selectPane("wi-fi") })),
		)
	})
}

func (a *settingsApp) quickBTCard(gtx layout.Context) layout.Dimensions {
	status := "Looking for controller…"
	on := false
	hasBT := a.s.bt != nil
	if a.s.bt == nil {
		if a.s.btWhy != "" {
			status = a.s.btWhy
		}
	} else {
		snap := *a.s.bt
		on = !snap.Off
		switch {
		case snap.Off:
			status = "Off"
		case len(snap.Conns) > 0:
			var names []string
			for _, c := range snap.Conns {
				n := c.Name
				if n == "" {
					n = c.Addr
				}
				names = append(names, n)
			}
			status = "Connected: " + strings.Join(names, ", ")
		case snap.State != "":
			status = snap.State
		default:
			status = "On"
		}
	}
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		var hdr []layout.FlexChild
		hdr = append(hdr, layout.Flexed(1, panel.Line(a.th, 15, "Bluetooth", a.th.Fg)))
		if hasBT {
			hdr = append(hdr, layout.Rigid(a.toggle("quick-bt", on, func(v bool) {
				if a.s.bt != nil {
					a.s.bt.Off = !v
				}
				a.work(func(ctx context.Context) error {
					return setRadios(ctx, a.env, func(r *radiosPref) { r.BluetoothOff = !v })
				}, nil)
			})))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, hdr...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 10}.Layout(gtx, panel.Line(a.th, 13, status, a.muted()))
			}),
			layout.Rigid(a.button("quick-bt-open", "Bluetooth Settings", func() { a.selectPane("bluetooth") })),
		)
	})
}

func (a *settingsApp) quickAudioCard(gtx layout.Context) layout.Dimensions {
	s := &a.s.play
	outName := s.Output
	if outName == "" {
		outName = "Speakers"
	}
	levels := func(f func(*soundPref)) {
		v := soundPref{Volume: s.Volume, Muted: s.Muted, Quiet: s.Quiet}
		f(&v)
		s.Volume, s.Muted, s.Quiet = v.Volume, v.Muted, v.Quiet
		session.setLevels(v)
	}
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Line(a.th, 15, "Audio", a.th.Fg)),
					layout.Rigid(panel.Line(a.th, 12, outName, a.muted())),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(a.toggle("quick-mute", !s.Muted, func(on bool) {
						levels(func(v *soundPref) { v.Muted = !on })
					})),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 8}.Layout(gtx, a.slider("quick-vol", 0, 100, s.Volume, percent, func(n int) {
					levels(func(v *soundPref) { v.Volume = n })
				}))
			}),
			layout.Rigid(a.button("quick-audio-open", "Audio Settings", func() { a.selectPane("sound") })),
		)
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
