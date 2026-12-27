package sh

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const timerTitle = "Timer"

func init() {
	builtins["timer"] = builtin{
		"timer [DURATION | status | stop | -text]: macOS-style Timer & Stopwatch with completion notification",
		timerCmd,
	}
}

func parseTimerDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	if secs, err := strconv.Atoi(s); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second, nil
	}
	return 0, fmt.Errorf("invalid duration %q (use e.g. 5m, 90s, 1h30m)", s)
}

func formatCountdown(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Round(time.Second).Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

type sharedTimer struct {
	mu      sync.Mutex
	running bool
	end     time.Time
	remain  time.Duration
	swRun   bool
	swStart time.Time
	swAccum time.Duration
	laps    []time.Duration
}

var deskTimer sharedTimer

func (t *sharedTimer) start(d time.Duration) {
	t.mu.Lock()
	t.remain = d
	t.end = time.Now().Add(d)
	t.running = true
	t.mu.Unlock()
}

func (t *sharedTimer) stop() {
	t.mu.Lock()
	if t.running {
		t.remain = max(0, time.Until(t.end))
		t.running = false
	}
	t.mu.Unlock()
}

func (t *sharedTimer) reset(d time.Duration) {
	t.mu.Lock()
	t.running = false
	t.remain = d
	t.mu.Unlock()
}

func (t *sharedTimer) status() (running bool, rem time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running {
		return true, max(0, time.Until(t.end))
	}
	return false, t.remain
}

func timerCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "status", "-text":
			run, rem := deskTimer.status()
			fmt.Fprintf(env.out(), "timer: running=%v remaining=%s\n", run, formatCountdown(rem))
			return nil
		case "stop":
			deskTimer.stop()
			fmt.Fprintln(env.out(), "timer stopped")
			return nil
		default:
			d, err := parseTimerDuration(args[0])
			if err != nil {
				return err
			}
			deskTimer.start(d)
			fmt.Fprintf(env.out(), "timer started for %s\n", formatCountdown(d))
			return nil
		}
	}
	if env.OpenGio != nil {
		return env.OpenGio(ctx, timerTitle, newTimerApp(env))
	}
	run, rem := deskTimer.status()
	fmt.Fprintf(env.out(), "timer: running=%v remaining=%s\n", run, formatCountdown(rem))
	return nil
}

func (dk *desktop) openTimer(_ context.Context) {
	_ = dk.openGioIn(timerTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(380*scale, max(280, sz.X-40))
		h := min(420*scale, max(300, sz.Y-60))
		return dk.m.NewWindow(ctx, timerTitle, w, h)
	}, newTimerApp(dk.env))
}

type timerApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	tab      int // 0 Timer, 1 Stopwatch
	tabB     [2]widget.Clickable
	presetB  [4]widget.Clickable
	startB   widget.Clickable
	resetB   widget.Clickable
	lapB     widget.Clickable
	customEd widget.Editor
	list     widget.List
	notified bool
}

func newTimerApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &timerApp{env: env, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1)}
		a.customEd.SingleLine = true
		a.customEd.SetText("5m")
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *timerApp) Closed()               {}
func (a *timerApp) Wake() <-chan struct{} { return a.wake }
func (a *timerApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	if p != nil {
		p.Go(func(pctx context.Context) {
			tk := time.NewTicker(250 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-tk.C:
					run, rem := deskTimer.status()
					if run && rem == 0 && !a.notified {
						a.notified = true
						deskTimer.stop()
						_ = notify(pctx, a.env, "Timer", "Time's up!", "Your countdown finished.", "")
					}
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

func (a *timerApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	for i := range 2 {
		if a.tabB[i].Clicked(gtx) {
			a.tab = i
		}
	}
	presets := [4]struct {
		label string
		dur   time.Duration
	}{{"1m", time.Minute}, {"5m", 5 * time.Minute}, {"10m", 10 * time.Minute}, {"25m", 25 * time.Minute}}

	if a.tab == 0 {
		for i, pr := range presets {
			if a.presetB[i].Clicked(gtx) {
				a.notified = false
				a.customEd.SetText(pr.label)
				deskTimer.start(pr.dur)
			}
		}
		if a.startB.Clicked(gtx) {
			run, rem := deskTimer.status()
			if run {
				deskTimer.stop()
			} else if rem > 0 {
				a.notified = false
				deskTimer.start(rem)
			} else if d, err := parseTimerDuration(a.customEd.Text()); err == nil {
				a.notified = false
				deskTimer.start(d)
			}
		}
		if a.resetB.Clicked(gtx) {
			a.notified = false
			d, err := parseTimerDuration(a.customEd.Text())
			if err != nil {
				d = 5 * time.Minute
			}
			deskTimer.reset(d)
		}
	} else {
		if a.startB.Clicked(gtx) {
			deskTimer.mu.Lock()
			if deskTimer.swRun {
				deskTimer.swAccum += time.Since(deskTimer.swStart)
				deskTimer.swRun = false
			} else {
				deskTimer.swStart = time.Now()
				deskTimer.swRun = true
			}
			deskTimer.mu.Unlock()
		}
		if a.lapB.Clicked(gtx) {
			deskTimer.mu.Lock()
			el := deskTimer.swAccum
			if deskTimer.swRun {
				el += time.Since(deskTimer.swStart)
			}
			deskTimer.laps = append([]time.Duration{el}, deskTimer.laps...)
			deskTimer.mu.Unlock()
		}
		if a.resetB.Clicked(gtx) {
			deskTimer.mu.Lock()
			deskTimer.swRun = false
			deskTimer.swAccum = 0
			deskTimer.laps = nil
			deskTimer.mu.Unlock()
		}
	}

	layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		ch := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				t0 := panel.Button(th, &a.tabB[0], "Timer")
				t1 := panel.Button(th, &a.tabB[1], "Stopwatch")
				if a.tab == 0 {
					t0 = panel.Primary(th, &a.tabB[0], "Timer")
				} else {
					t1 = panel.Primary(th, &a.tabB[1], "Stopwatch")
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, timerTitle)),
					layout.Rigid(t0),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(t1),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 14}.Layout),
		}
		if a.tab == 0 {
			run, rem := deskTimer.status()
			btnLbl := "Start"
			if run {
				btnLbl = "Pause"
			}
			ch = append(ch,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(th, 42, formatCountdown(rem))
							lbl.Font.Weight = font.Bold
							return lbl.Layout(gtx)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					pCh := make([]layout.FlexChild, 0, 7)
					for i, pr := range presets {
						if i > 0 {
							pCh = append(pCh, layout.Rigid(layout.Spacer{Width: 6}.Layout))
						}
						pCh = append(pCh, layout.Flexed(1, panel.Button(th, &a.presetB[i], pr.label)))
					}
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, pCh...)
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return panel.Field(gtx, th, &a.customEd, "Duration (e.g. 5m, 90s)")
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Flexed(1, panel.Primary(th, &a.startB, btnLbl)),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, panel.Button(th, &a.resetB, "Reset")),
					)
				}),
			)
		} else {
			deskTimer.mu.Lock()
			el := deskTimer.swAccum
			if deskTimer.swRun {
				el += time.Since(deskTimer.swStart)
			}
			swRun := deskTimer.swRun
			laps := append([]time.Duration(nil), deskTimer.laps...)
			deskTimer.mu.Unlock()
			btnLbl := "Start"
			if swRun {
				btnLbl = "Pause"
			}
			ch = append(ch,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(th, 38, formatCountdown(el))
							lbl.Font.Weight = font.Bold
							return lbl.Layout(gtx)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Flexed(1, panel.Primary(th, &a.startB, btnLbl)),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, panel.Button(th, &a.lapB, "Lap")),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, panel.Button(th, &a.resetB, "Reset")),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return material.List(th, &a.list).Layout(gtx, len(laps), func(gtx layout.Context, i int) layout.Dimensions {
						return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, panel.Line(th, 13, fmt.Sprintf("Lap %d — %s", len(laps)-i, formatCountdown(laps[i])), l.Text))
					})
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
	})
}
