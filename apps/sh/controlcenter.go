package sh

import (
	"context"
	"fmt"
	"image"
	"io"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const controlCenterTitle = "Control Center"

func init() {
	builtins["controlcenter"] = builtin{
		"controlcenter [-text]: macOS-style Control Center popover (Wi-Fi, Bluetooth, Focus/DND, Night Color, Brightness, Sound, Now Playing)",
		controlCenterCmd,
	}
}

func controlCenterCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && args[0] == "-text"
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, controlCenterTitle, newControlCenterApp(env, env.desk))
	}
	return printControlCenterText(ctx, env)
}

func printControlCenterText(ctx context.Context, env Env) error {
	out := env.out()
	radios := radiosPref{}
	night := defNight
	if st, err := godeepDB(ctx, env); err == nil {
		radios = deskPref(ctx, st, "radios", radiosPref{})
		night = deskPref(ctx, st, "night", defNight)
	}
	wifi := "on"
	if radios.WiFiOff {
		wifi = "off"
	}
	if name := netName(env); name != "" && !radios.WiFiOff {
		wifi = name
	}
	bt := "on"
	if radios.BluetoothOff {
		bt = "off"
	}
	snap := session.snap()
	nits := "n/a"
	if b, ok := find[backlight](env); ok {
		if v := b.Brightness(); v > 0 {
			nits = fmt.Sprintf("%d%%", brightnessOf(v))
		}
	}
	fmt.Fprintf(out, "Control Center:\n")
	fmt.Fprintf(out, "  Wi-Fi:       %s\n", wifi)
	fmt.Fprintf(out, "  Bluetooth:   %s\n", bt)
	ln := readLocalNetwork(ctx, env, false)
	lan := "offline"
	if ln.Up {
		lan = firstNonEmpty(ln.IP, ln.Name)
	}
	fmt.Fprintf(out, "  Local Net:   %s\n", lan)
	tsLine := "unavailable"
	if env.Tailscale != nil {
		ts := env.Tailscale.Snapshot()
		switch {
		case ts.Running:
			tsLine = "connected"
			if len(ts.Status.Self.IPs) > 0 {
				tsLine = ts.Status.Self.IPs[0].String()
			}
		case ts.AuthURL != "":
			tsLine = "needs sign-in"
		case ts.Starting:
			tsLine = "connecting"
		default:
			tsLine = "off"
		}
	}
	fmt.Fprintf(out, "  Tailscale:   %s\n", tsLine)
	fmt.Fprintf(out, "  Quiet/DND:   %v\n", snap.Quiet)
	fmt.Fprintf(out, "  Night Color: %s\n", night.Mode)
	fmt.Fprintf(out, "  Brightness:  %s\n", nits)
	fmt.Fprintf(out, "  Volume:      %d%% (muted=%v)\n", snap.Volume, snap.Muted)
	if snap.HasTrack {
		fmt.Fprintf(out, "  Playing:     %s (playing=%v)\n", snap.Title, snap.Playing)
	}
	return nil
}

func (dk *desktop) toggleControlCenter(ctx context.Context) {
	dk.ccMu.Lock()
	closeFn := dk.ccClose
	dk.ccMu.Unlock()
	if closeFn != nil {
		closeFn()
		return
	}
	_ = dk.openGioIn(controlCenterTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(360*scale, max(280, sz.X-24))
		h := min(540*scale, max(360, sz.Y-60))
		win, err := dk.m.NewWindow(ctx, controlCenterTitle, w, h)
		if err == nil {
			// Anchor top-right directly under the menu bar.
			_ = dk.m.Tile(ctx, win, wm.TileRight)
			if pl, perr := win.Place(ctx); perr == nil {
				_ = pl
			}
		}
		return win, err
	}, newControlCenterApp(dk.env, dk))
}

type ccSnap struct {
	wifiOff       bool
	wifiName      string
	btOff         bool
	localUp       bool
	localName     string
	localIP       string
	tsAvail       bool
	tsRunning     bool
	tsStarting    bool
	tsIP          string
	tsAuthURL     string
	tsOnlinePeers int
	nightOn       bool
	quiet         bool
	hasDims       bool
	brightPct     int
	volume        int
	muted         bool
	hasTrack      bool
	track         string
	playing       bool
	output        string
}

type controlCenterApp struct {
	env   Env
	dk    *desktop
	th    *material.Theme
	close func()
	ctx   context.Context
	p     *proc.Proc
	wake  chan struct{}

	mu   sync.Mutex
	snap ccSnap

	wifiB, btB, localB, tsB, dndB, nightB widget.Clickable
	muteB, prevB, playB                   widget.Clickable
	nextB, prefsB, closeB    widget.Clickable
	brightS, volS            widget.Float
	brightHeld, volHeld      bool
	keyTag                   bool
	started                  bool
}

func newControlCenterApp(env Env, dk *desktop) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &controlCenterApp{
			env:   env,
			dk:    dk,
			th:    th,
			close: close,
			ctx:   context.Background(),
			wake:  make(chan struct{}, 1),
		}
		if dk != nil {
			dk.ccMu.Lock()
			dk.ccClose = close
			dk.ccMu.Unlock()
		}
		return a
	}
}

func (a *controlCenterApp) Closed() {
	if a.dk != nil {
		a.dk.ccMu.Lock()
		a.dk.ccClose = nil
		a.dk.ccMu.Unlock()
	}
}

func (a *controlCenterApp) Wake() <-chan struct{} { return a.wake }

func (a *controlCenterApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx, a.p = ctx, p
	a.poll(ctx)
	if p != nil {
		p.Go(func(pctx context.Context) {
			tk := time.NewTicker(time.Second)
			defer tk.Stop()
			for {
				select {
				case <-tk.C:
					a.poll(pctx)
					select {
					case a.wake <- struct{}{}:
					default:
					}
				case <-pctx.Done():
					return
				}
			}
		})
	}
}

func (a *controlCenterApp) poll(ctx context.Context) {
	var s ccSnap
	if st, err := godeepDB(ctx, a.env); err == nil {
		r := deskPref(ctx, st, "radios", radiosPref{})
		s.wifiOff, s.btOff = r.WiFiOff, r.BluetoothOff
		n := deskPref(ctx, st, "night", defNight)
		s.nightOn = n.Mode == "on" || n.Mode == "auto"
	}
	if !s.wifiOff {
		s.wifiName = netName(a.env)
	}
	ln := readLocalNetwork(ctx, a.env, false)
	s.localUp = ln.Up
	s.localName = ln.Name
	s.localIP = ln.IP
	if a.env.Tailscale != nil {
		s.tsAvail = true
		ts := a.env.Tailscale.Snapshot()
		s.tsRunning = ts.Running
		s.tsStarting = ts.Starting
		s.tsAuthURL = ts.AuthURL
		if len(ts.Status.Self.IPs) > 0 {
			s.tsIP = ts.Status.Self.IPs[0].String()
		}
		for _, p := range ts.Status.Peers {
			if p.Online {
				s.tsOnlinePeers++
			}
		}
	}
	if b, ok := find[backlight](a.env); ok {
		if v := b.Brightness(); v > 0 {
			s.hasDims = true
			s.brightPct = brightnessOf(v)
		}
	}
	ps := session.snap()
	s.quiet = ps.Quiet
	s.volume = ps.Volume
	s.muted = ps.Muted
	s.hasTrack = ps.HasTrack
	s.track = ps.Title
	s.playing = ps.Playing
	s.output = ps.Output

	a.mu.Lock()
	a.snap = s
	a.mu.Unlock()
}

func (a *controlCenterApp) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *controlCenterApp) async(fn func(context.Context)) {
	if a.p == nil {
		fn(a.ctx)
		a.poll(a.ctx)
		a.poke()
		return
	}
	a.p.Go(func(pctx context.Context) {
		fn(pctx)
		a.poll(pctx)
		a.poke()
	})
}

func (a *controlCenterApp) quickTile(gtx layout.Context, b *widget.Clickable, on bool, title, sub string) layout.Dimensions {
	th := a.th
	l := panel.Look(th)
	bg, fg, sc := l.Card, l.Text, l.Muted
	edge := l.Edge
	if on {
		bg = style.Mix(l.Accent, l.Card, 0.22)
		edge = l.Accent
	}
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return panel.Frame(gtx, th, edge, 10, func(gtx layout.Context) layout.Dimensions {
			_ = bg
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					c := l.Muted
					if on {
						c = l.Accent
					}
					d := gtx.Dp(10)
					panel.Rounded(gtx, image.Rect(0, 0, d, d), 5, c)
					return layout.Dimensions{Size: image.Pt(d, d)}
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(th, 13, title)
							lbl.Color = fg
							lbl.Font.Weight = font.Bold
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(panel.Line(th, 11, sub, sc)),
					)
				}),
			)
		})
	})
}

func (a *controlCenterApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	if !a.started {
		a.started = true
		gtx.Execute(key.FocusCmd{Tag: &a.keyTag})
	}
	event.Op(gtx.Ops, &a.keyTag)
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &a.keyTag, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			a.close()
			return
		}
	}

	a.mu.Lock()
	s := a.snap
	a.mu.Unlock()

	if a.wifiB.Clicked(gtx) {
		wantOff := !s.wifiOff
		a.async(func(ctx context.Context) {
			_ = setRadios(ctx, a.env, func(r *radiosPref) { r.WiFiOff = wantOff })
		})
	}
	if a.btB.Clicked(gtx) {
		wantOff := !s.btOff
		a.async(func(ctx context.Context) {
			_ = setRadios(ctx, a.env, func(r *radiosPref) { r.BluetoothOff = wantOff })
		})
	}
	if a.localB.Clicked(gtx) {
		a.close()
		if a.dk != nil {
			a.dk.openSettings("network", "")
		}
		return
	}
	if a.tsB.Clicked(gtx) {
		if !s.tsAvail || s.tsAuthURL != "" {
			a.close()
			if a.dk != nil {
				a.dk.openSettings("tailscale", "")
			}
			return
		}
		if s.tsRunning || s.tsStarting {
			a.async(func(context.Context) {
				_ = a.env.Tailscale.Down()
			})
		} else {
			a.async(func(ctx context.Context) {
				_ = tailscaleConnect(ctx, a.env, io.Discard)
			})
		}
	}
	if a.dndB.Clicked(gtx) {
		session.apply("quiet")
		a.poll(a.ctx)
	}
	if a.nightB.Clicked(gtx) {
		a.async(func(ctx context.Context) {
			_, _ = changePref(ctx, a.env, "night", defNight, func(n *nightPref) error {
				if n.Mode == "off" {
					n.Mode = "on"
				} else {
					n.Mode = "off"
				}
				return nil
			})
			if a.dk != nil && a.dk.house != nil {
				a.dk.house.now()
			}
		})
	}
	if a.muteB.Clicked(gtx) {
		session.apply("mute")
		a.poll(a.ctx)
	}
	if a.prevB.Clicked(gtx) {
		session.apply("prev")
		a.poll(a.ctx)
	}
	if a.playB.Clicked(gtx) {
		session.apply("toggle")
		a.poll(a.ctx)
	}
	if a.nextB.Clicked(gtx) {
		session.apply("next")
		a.poll(a.ctx)
	}
	if a.prefsB.Clicked(gtx) {
		a.close()
		if a.dk != nil {
			a.dk.openSettings("", "")
		}
		return
	}
	if a.closeB.Clicked(gtx) {
		a.close()
		return
	}

	if !a.brightS.Dragging() && !a.brightHeld {
		a.brightS.Value = float32(s.brightPct) / 100
	}
	if a.brightS.Dragging() {
		a.brightHeld = true
	} else if a.brightHeld {
		a.brightHeld = false
	}
	if a.brightS.Update(gtx) && s.hasDims {
		pct := int(a.brightS.Value*100 + 0.5)
		a.async(func(ctx context.Context) {
			if b, ok := find[backlight](a.env); ok {
				if got, err := b.SetBrightness(ctx, nitsAt(pct)); err == nil && a.dk != nil && a.dk.levels != nil {
					a.dk.levels.set(brightnessLevel(got))
				}
			}
		})
	}

	if !a.volS.Dragging() && !a.volHeld {
		a.volS.Value = float32(s.volume) / 100
	}
	if a.volS.Dragging() {
		a.volHeld = true
	} else if a.volHeld {
		a.volHeld = false
	}
	if a.volS.Update(gtx) {
		pct := int(a.volS.Value*100 + 0.5)
		session.apply(fmt.Sprintf("vol:=%d", pct))
		if a.dk != nil && a.dk.levels != nil {
			a.dk.levels.set(volumeLevel(session.snap()))
		}
		a.mu.Lock()
		a.snap.volume = pct
		a.mu.Unlock()
	}

	wifiSub := "Off"
	if !s.wifiOff {
		if s.wifiName != "" {
			wifiSub = s.wifiName
		} else {
			wifiSub = "On"
		}
	}
	btSub := "Off"
	if !s.btOff {
		btSub = "On"
	}
	localSub := "Offline"
	if s.localUp {
		localSub = firstNonEmpty(s.localIP, s.localName, "Connected")
	}
	tsSub := "Off"
	switch {
	case !s.tsAvail:
		tsSub = "Unavailable"
	case s.tsRunning:
		tsSub = firstNonEmpty(s.tsIP, "Connected")
		if s.tsOnlinePeers > 0 {
			tsSub = fmt.Sprintf("%s · %d online", tsSub, s.tsOnlinePeers)
		}
	case s.tsAuthURL != "":
		tsSub = "Sign in…"
	case s.tsStarting:
		tsSub = "Connecting…"
	}
	dndSub := "Off"
	if s.quiet {
		dndSub = "Quiet"
	}
	nightSub := "Off"
	if s.nightOn {
		nightSub = "Warm"
	}
	muteLabel := "Mute"
	if s.muted {
		muteLabel = "Unmute"
	}
	playLabel := "Play"
	if s.playing {
		playLabel = "Pause"
	}
	trackTitle := "Nothing Playing"
	if s.hasTrack && s.track != "" {
		trackTitle = s.track
	}

	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, controlCenterTitle)),
					layout.Rigid(panel.Button(th, &a.closeB, "×")),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// 2x2 quick toggles
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.wifiB, !s.wifiOff, "Wi-Fi", wifiSub)
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.btB, !s.btOff, "Bluetooth", btSub)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.localB, s.localUp, "Local Network", localSub)
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.tsB, s.tsRunning, "Tailscale", tsSub)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.dndB, s.quiet, "Focus", dndSub)
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return a.quickTile(gtx, &a.nightB, s.nightOn, "Night Color", nightSub)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// Display brightness card
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							pct := "Unavailable"
							if s.hasDims {
								pct = fmt.Sprintf("%d%%", s.brightPct)
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Flexed(1, panel.Line(th, 12, "DISPLAY", l.Muted)),
								layout.Rigid(panel.Line(th, 12, pct, l.Text)),
							)
						}),
						layout.Rigid(layout.Spacer{Height: 4}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sl := material.Slider(th, &a.brightS)
							sl.Color = l.Accent
							return sl.Layout(gtx)
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Sound card
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := "SOUND"
							if s.output != "" {
								lbl = "SOUND · " + s.output
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, panel.Line(th, 12, lbl, l.Muted)),
								layout.Rigid(panel.Line(th, 12, fmt.Sprintf("%d%%", s.volume), l.Text)),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(panel.Button(th, &a.muteB, muteLabel)),
							)
						}),
						layout.Rigid(layout.Spacer{Height: 4}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sl := material.Slider(th, &a.volS)
							sl.Color = l.Accent
							return sl.Layout(gtx)
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Now Playing card
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(panel.Line(th, 12, "NOW PLAYING", l.Muted)),
						layout.Rigid(layout.Spacer{Height: 4}.Layout),
						layout.Rigid(panel.Line(th, 13, trackTitle, l.Text)),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(panel.Button(th, &a.prevB, "Prev")),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(panel.Primary(th, &a.playB, playLabel)),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(panel.Button(th, &a.nextB, "Next")),
							)
						}),
					)
				})
			}),
			layout.Flexed(1, layout.Spacer{}.Layout),
			layout.Rigid(panel.Button(th, &a.prefsB, "System Settings…")),
		)
	})
}
