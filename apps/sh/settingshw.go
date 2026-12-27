package sh

import (
	"context"
	"fmt"
	"godeep/apps/deskmode"
	"image"
	"slices"
	"sync/atomic"
	"time"

	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"

	"godeep/kernel/gpu"
	"godeep/kernel/wm"
	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// The Settings window's Displays, Sound, Battery and Accessibility panes.

const (
	nitsMin, nitsMax = 2, 500
)

// brightnessOf is nits as a percentage people can use: the eye sees
// ratios, so the slider is even in them.
func brightnessOf(nits int) int {
	lo, hi := nitsMin, nitsMax
	for p := range 100 {
		if nitsAt(p) >= min(max(nits, lo), hi) {
			return p
		}
	}
	return 100
}

func nitsAt(percent int) int {
	v := float64(percent) / 100
	return nitsMin + int(v*v*(nitsMax-nitsMin)+0.5)
}

// desktopRows choose the desktop's mode (bar, menus, keys and windows).
func (a *settingsApp) desktopRows() []layout.Widget {
	rows := []layout.Widget{a.head("Mode"),
		a.text("The menus, the bar, the keys and how windows lie. Switching takes effect at once.")}
	for _, m := range a.s.organs {
		m := m
		rows = append(rows, a.row(m.Label, m.Description, a.use("mode "+m.Name, m.Name == a.s.mode, func() {
			a.s.mode = m.Name
			a.work(func(ctx context.Context) error {
				st, err := godeepDB(ctx, a.env)
				if err == nil {
					_, err = deskmode.Switch(ctx, st, m.Name)
				}
				return err
			}, nil)
		})))
	}
	dockSide := 0
	switch a.s.dock.Side {
	case "left":
		dockSide = 1
	case "right":
		dockSide = 2
	}
	setDock := func(f func(*dockPref)) {
		f(&a.s.dock)
		n := a.s.dock
		setPref(a, "dock", defDock, func(v *dockPref) { *v = n })
	}
	rows = append(rows,
		a.head("Dock"),
		a.row("Show Dock", "App launcher, running dots, minimized windows and Trash in macOS mode.", a.toggle("dock-on", a.s.dock.Enabled, func(on bool) {
			setDock(func(d *dockPref) { d.Enabled = on })
		})),
		a.row("Auto-hide Dock", "Hide until the pointer touches the Dock edge.", a.toggle("dock-auto", a.s.dock.AutoHide, func(on bool) {
			setDock(func(d *dockPref) { d.AutoHide = on })
		})),
		a.row("Dock position", "", a.choose("dock-side", []string{"Bottom", "Left", "Right"}, dockSide, func(i int) {
			setDock(func(d *dockPref) { d.Side = []string{"bottom", "left", "right"}[i] })
		})),
		a.head("Hot Corners"),
		a.row("Top Left", "", a.choose("hc-tl", hotCornerLabels(), hotCornerIndex(a.s.hot.TopLeft), func(i int) {
			a.s.hot.TopLeft = hotCornerOptions[i].action
			n := a.s.hot
			setPref(a, "hotcorners", defHotCorners, func(v *wm.HotCorners) { *v = n })
		})),
		a.row("Top Right", "", a.choose("hc-tr", hotCornerLabels(), hotCornerIndex(a.s.hot.TopRight), func(i int) {
			a.s.hot.TopRight = hotCornerOptions[i].action
			n := a.s.hot
			setPref(a, "hotcorners", defHotCorners, func(v *wm.HotCorners) { *v = n })
		})),
		a.row("Bottom Left", "", a.choose("hc-bl", hotCornerLabels(), hotCornerIndex(a.s.hot.BottomLeft), func(i int) {
			a.s.hot.BottomLeft = hotCornerOptions[i].action
			n := a.s.hot
			setPref(a, "hotcorners", defHotCorners, func(v *wm.HotCorners) { *v = n })
		})),
		a.row("Bottom Right", "", a.choose("hc-br", hotCornerLabels(), hotCornerIndex(a.s.hot.BottomRight), func(i int) {
			a.s.hot.BottomRight = hotCornerOptions[i].action
			n := a.s.hot
			setPref(a, "hotcorners", defHotCorners, func(v *wm.HotCorners) { *v = n })
		})),
		a.head("Look"),
		a.row("Appearance", "Theme, dark and light mode, accent color, wallpaper and window chrome.", a.button("desk-appear", "Open Appearance", func() {
			for i, p := range settingsPanes {
				if p.id == "appearance" {
					a.pane = i
					a.list.ScrollTo(0)
					break
				}
			}
		})),
	)
	return rows
}

func (a *settingsApp) displayRows() []layout.Widget {
	d := &a.s.disp
	set := func(f func(*displaysPref)) {
		f(d)
		n := *d
		setPref(a, "displays", defDisplays, func(v *displaysPref) { *v = n })
	}
	var rows []layout.Widget
	title := "This screen"
	if a.s.panel != (image.Point{}) {
		title += fmt.Sprintf(", %d × %d", a.s.panel.X, a.s.panel.Y)
	}
	rows = append(rows, a.head(title))
	if a.s.dims {
		rows = append(rows, a.row("Brightness", "", a.slider("disp-nits", 0, 100, brightnessOf(a.s.nits), percent, func(n int) {
			a.s.nits = nitsAt(n)
			a.work(func(ctx context.Context) error {
				b, ok := find[backlight](a.env)
				if !ok {
					return nil
				}
				_, err := b.SetBrightness(ctx, nitsAt(n))
				return err
			}, nil)
		})))
	}
	rows = append(rows,
		a.row("Size of everything", "Takes effect at once; windows already open keep theirs.", a.choose("disp-scale", []string{"Automatic", "Small", "Normal", "Large"}, d.Scale, func(i int) {
			set(func(d *displaysPref) { d.Scale = i })
		})),
		a.row("Text size", "In terminals and apps", a.slider("disp-text", 70, 200, d.Text, percent, func(n int) {
			set(func(d *displaysPref) { d.Text = n })
		})),
		a.head("Second monitor"))
	switch {
	case !a.s.port:
		return append(rows, a.text("This machine has no port for one that godeep drives."))
	case a.s.mon == (image.Point{}):
		rows = append(rows, a.text("None connected. What you choose here is for the next one."))
	default:
		rows = append(rows, a.row(fmt.Sprintf("Connected, %d × %d", a.s.mon.X, a.s.mon.Y), showingWords(a.s.shows, d.Mode), nil))
	}
	mode := 0
	if d.Mode == "mirror" {
		mode = 1
	}
	rows = append(rows, a.row("Show", "", a.choose("disp-mode", []string{"Extended desktop", "Same picture"}, mode, func(i int) {
		set(func(d *displaysPref) { d.Mode = []string{"extend", "mirror"}[i] })
	})))
	if mode == 0 {
		sides := []string{"left", "right", "above", "below"}
		turns := []int{0, 90, 180, 270}
		rows = append(rows,
			a.row("Where it stands", "The pointer crosses at that edge.", a.choose("disp-side", []string{"Left", "Right", "Above", "Below"}, slices.Index(sides, d.Side), func(i int) {
				set(func(d *displaysPref) { d.Side = sides[i] })
			})),
			a.row("Rotation", "", a.choose("disp-rotate", []string{"0°", "90°", "180°", "270°"}, slices.Index(turns, d.Rotate), func(i int) {
				set(func(d *displaysPref) { d.Rotate = turns[i] })
			})))
	}
	if len(a.s.modes) > 0 {
		rows = append(rows, a.head("Resolution"), a.row("Best", modeName(a.s.modes[0]), a.use("disp-best", d.Pick == (gpu.Mode{}), func() {
			set(func(d *displaysPref) { d.Pick = gpu.Mode{} })
		})))
		for _, m := range a.s.modes {
			rows = append(rows, a.row(fmt.Sprintf("%d × %d, %.0f Hz", m.Width, m.Height, m.Hz), "", a.use("disp-mode\x00"+modeName(m), d.Pick == m, func() {
				set(func(d *displaysPref) { d.Pick = m })
			})))
		}
	}
	return rows
}

// use is a button that chooses its row, or says it is chosen.
func (a *settingsApp) use(id string, chosen bool, do func()) layout.Widget {
	if chosen {
		return panel.Line(a.th, 12, "in use", style.Good)
	}
	return a.button(id, "Use", do)
}

// micMeterState is the meter's recording.
type micMeterState struct {
	cancel context.CancelFunc // nil: not listening
	level  atomic.Int32
}

func (m *micMeterState) stop() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.level.Store(0)
}

const meterTime = 30 * time.Second

func (a *settingsApp) micListen() {
	ctx, cancel := context.WithTimeout(a.ctx, meterTime)
	a.mic.cancel = cancel
	p := a.s.mic
	a.p.Go(func(context.Context) {
		defer cancel()
		rate, last := 48000, 0
		var block []float32
		err := recordMic(ctx, a.env, p, func(r int) { rate = r }, func(s []float32) bool {
			if block = append(block, s...); len(block) >= rate/15 {
				last = max(loudness(block), last*3/4) // falls slowly, as meters do
				a.mic.level.Store(int32(last))
				block = block[:0]
				a.poke()
			}
			return ctx.Err() == nil
		})
		over := ctx.Err() != nil
		a.done <- func() {
			if over && a.mic.cancel == nil {
				return
			}
			a.mic.stop()
			if err != nil && !over {
				a.note, a.bad = err.Error(), true
			}
		}
		a.poke()
	})
}

// meter draws a level.
func (a *settingsApp) meter(gtx layout.Context) layout.Dimensions {
	size := image.Pt(gtx.Dp(200), gtx.Dp(10))
	paint.FillShape(gtx.Ops, panel.Look(a.th).Control, gioclip.Rect{Max: size}.Op())
	v := int(a.mic.level.Load())
	c := style.Good
	if v > 92 {
		c = style.Bad
	}
	paint.FillShape(gtx.Ops, c, gioclip.Rect{Max: image.Pt(size.X*v/100, size.Y)}.Op())
	return layout.Dimensions{Size: size}
}

func (a *settingsApp) soundRows() []layout.Widget {
	s := &a.s.play
	levels := func(f func(*soundPref)) {
		v := soundPref{Volume: s.Volume, Muted: s.Muted, Quiet: s.Quiet}
		f(&v)
		s.Volume, s.Muted, s.Quiet = v.Volume, v.Muted, v.Quiet
		session.setLevels(v)
	}
	rows := []layout.Widget{a.head("Output"),
		a.row("Volume", "", a.slider("snd-vol", 0, 100, s.Volume, percent, func(n int) { levels(func(v *soundPref) { v.Volume = n }) })),
		a.row("Mute", "", a.toggle("snd-mute", s.Muted, func(on bool) { levels(func(v *soundPref) { v.Muted = on }) })),
	}
	for _, o := range audioOutputs(a.env) {
		cur := o == s.Output || s.Output == "" && o == "Speakers"
		rows = append(rows, a.row(o, "", a.use("snd-out\x00"+o, cur, func() { *s = session.setOutput(o) })))
	}
	rows = append(rows, a.head("Microphone"))
	if len(a.s.mics) == 0 {
		return append(rows, a.text("No microphone found."))
	}
	m := &a.s.mic
	set := func(f func(*micPref)) {
		f(m)
		n := *m
		listening := a.mic.cancel != nil
		a.mic.stop()
		setPref(a, "mic", defMic, func(v *micPref) { *v = n })
		tuneMic(a.env, n)
		if listening && !n.Muted {
			a.note = "Press Test again to hear the change."
		}
	}
	for _, name := range a.s.mics {
		key := name
		if name == builtinMic {
			key = ""
		}
		rows = append(rows, a.row(name, "", a.use("mic-in\x00"+name, m.Input == key, func() { set(func(m *micPref) { m.Input = key }) })))
	}
	test := a.button("mic-test", "Test", a.micListen)
	if a.mic.cancel != nil {
		test = several(a.meter, a.button("mic-stop", "Stop", a.mic.stop))
	}
	return append(rows,
		a.row("Level", "", a.slider("mic-level", 0, 400, m.Level, percent, func(n int) { set(func(m *micPref) { m.Level = n }) })),
		a.row("Mute the microphone", "Every program hears silence.", a.toggle("mic-mute", m.Muted, func(on bool) { set(func(m *micPref) { m.Muted = on }) })),
		a.row("Try it", "Speak: the bar shows how loud you are. Nothing is kept.", test))
}

func (a *settingsApp) batteryRows() []layout.Widget {
	e := &a.s.energy
	set := func(f func(*energyPref)) {
		f(e)
		n := *e
		setPref(a, "energy", defEnergy, func(v *energyPref) { *v = n })
	}
	var rows []layout.Widget
	if b := a.s.bat; b != nil {
		about := ""
		if b.Cycles > 0 {
			about = fmt.Sprintf("Holds %d%% of what it did when new, after %d cycles", b.Health, b.Cycles)
		}
		rows = append(rows, a.row(batteryLine(*b), about, nil))
		if b.Limit > 0 {
			rows = append(rows, a.row("Stop charging at 80%", "The battery lasts more years when it isn't kept full.", a.toggle("bat-limit", b.Limit < 100, func(on bool) {
				b.Limit = 100
				if on {
					b.Limit = 80
				}
				set(func(e *energyPref) { e.ChargeLimit = b.Limit })
			})))
		}
	}
	after := []int{1, 2, 5, 10, 30, 0}
	names := []string{"1 min", "2", "5", "10", "30", "Never"}
	modes := []string{"Low power", "Automatic", "Fast"}
	part := func(title, id string, mins *int, mode *string) {
		rows = append(rows, a.head(title),
			a.row("Screen off after", "", a.choose(id+"-off", names, slices.Index(after, *mins), func(i int) { set(func(*energyPref) { *mins = after[i] }) })))
		if a.s.speeds {
			rows = append(rows, a.row("Speed", "", a.choose(id+"-mode", modes, slices.Index(powerModes, *mode), func(i int) { set(func(*energyPref) { *mode = powerModes[i] }) })))
		}
	}
	part("On battery", "bat", &e.Battery, &e.BatteryMode)
	part("On the charger", "chg", &e.Charger, &e.ChargerMode)
	return append(rows, a.head("Lid"),
		a.row("Closing it turns the screen off", "Not while a second monitor shows the desktop.", a.toggle("bat-lid", e.Lid == "sleep", func(on bool) {
			set(func(e *energyPref) {
				e.Lid = "nothing"
				if on {
					e.Lid = "sleep"
				}
			})
		})),
		a.text("godeep's sleep turns the screen and the keyboard light off and slows the processors; programs go on. A key or the trackpad wakes it."))
}

func (a *settingsApp) accessRows() []layout.Widget {
	n, z, t := &a.s.night, &a.s.zoom, &a.s.talk
	night := func(f func(*nightPref)) {
		f(n)
		v := *n
		setPref(a, "night", defNight, func(p *nightPref) { *p = v })
	}
	talk := func(f func(*narratorPref)) {
		f(t)
		v := *t
		setPref(a, "narrator", defNarrator, func(p *narratorPref) { *p = v })
	}
	modes := []string{"off", "on", "auto"}
	return []layout.Widget{
		a.head("Night color"),
		a.row("Less blue light", fmt.Sprintf("By the clock: from %s to %s", n.From, n.To), a.choose("night-mode", []string{"Off", "On", "By the clock"}, slices.Index(modes, n.Mode), func(i int) {
			night(func(n *nightPref) { n.Mode = modes[i] })
		})),
		a.row("Warmth", "", a.slider("night-warm", 1, 100, n.Warmth, percent, func(v int) { night(func(n *nightPref) { n.Warmth = v }) })),
		a.head("Zoom"),
		a.row("Magnify around the pointer", "Opt+Cmd+= and Opt+Cmd+-", a.slider("zoom", 100, 800, z.Percent, percent, func(v int) {
			z.Percent = v
			setPref(a, "zoom", defZoom, func(p *zoomPref) { p.Percent = v })
		})),
		a.head("Narrator"),
		a.row("Speak windows and notifications", "Cmd+F5; Ctrl silences it", a.toggle("talk", t.On, func(on bool) { talk(func(t *narratorPref) { t.On = on }) })),
		a.row("Speed", "", a.slider("talk-rate", 90, 400, t.Rate, func(n int) string { return fmt.Sprintf("%d a min", n) }, func(v int) { talk(func(t *narratorPref) { t.Rate = v }) })),
		a.head("Notifications"),
		a.row("Quiet", "No banners; they wait in the clock's menu.", a.toggle("quiet", a.s.play.Quiet, func(on bool) {
			s := &a.s.play
			s.Quiet = on
			session.setLevels(soundPref{Volume: s.Volume, Muted: s.Muted, Quiet: on})
		})),
	}
}
