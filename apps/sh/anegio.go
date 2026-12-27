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

	"godeep/drivers/apple/ane"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const aneDemoTitle = "Apple Neural Engine"

func init() {
	builtins["ane"] = builtin{
		"ane [demo | status]: live Apple Neural Engine (ane0) Task Manager, 8 Task Queues, and DART IOMMU explorer",
		aneCmd,
	}
}

func findANE(env Env) (*ane.Engine, string) {
	if env.Dev == nil {
		return nil, "no device manager"
	}
	for _, s := range env.Dev.List() {
		if !strings.Contains(strings.ToLower(s.Name), "ane") {
			continue
		}
		if s.State != dev.Ready {
			if s.Err != nil {
				return nil, fmt.Sprintf("%s: %s (%v)", s.Name, s.State, s.Err)
			}
			return nil, fmt.Sprintf("%s: %s", s.Name, s.State)
		}
		if eng, ok := s.Service.(*ane.Engine); ok {
			return eng, ""
		}
	}
	return nil, "no Apple Neural Engine (ane0) on this machine"
}

func aneCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && (args[0] == "status" || args[0] == "-text")
	if !wantText && env.inWindow() && env.OpenGio != nil {
		return env.OpenGio(ctx, aneDemoTitle, newANEGioApp(env))
	}
	return printANEText(ctx, env)
}

func printANEText(ctx context.Context, env Env) error {
	out := env.out()
	eng, why := findANE(env)
	if eng == nil {
		fmt.Fprintf(out, "ane: %s\n", why)
		return nil
	}
	snap := eng.Snapshot()
	note, err := eng.SelfTest(ctx)
	status := "PASS"
	if err != nil {
		status = "FAIL"
	}
	fmt.Fprintf(out, "Apple Neural Engine (ane0) @ %#x  [%s, probe %v]\n", snap.RegBase, status, snap.ProbeDur.Round(time.Microsecond))
	fmt.Fprintf(out, "  TM_TQ_EN   = %#08x  (dispatch=%v)\n", snap.TQEn, snap.DispatchOn)
	fmt.Fprintf(out, "  TM_STATUS  = %#08x  (idle=%v, committed=%d)\n", snap.Status, snap.Idle, snap.Committed)
	fmt.Fprintf(out, "  TM_ERROR   = %#08x / %#08x / %#04x  (fine=%v)\n", snap.Error1, snap.Error2, snap.Error3, snap.Fine)
	fmt.Fprintf(out, "  DART       = %#x stream %d (attached=%v, iova=%#x, dma=%s, fault=%q)\n",
		snap.DARTAddr, snap.DARTStream, snap.DARTAttached, snap.IOVABase, fmtBytes(snap.DMASize), snap.DARTFault)
	if len(snap.PowerDomains) > 0 {
		fmt.Fprintf(out, "  Power      = %s\n", strings.Join(snap.PowerDomains, ", "))
	}
	fmt.Fprintln(out, "  Task Queues:")
	for _, q := range snap.Queues {
		fmt.Fprintf(out, "    Q%d: prty=%2d (0x%02x)  status=%#x  vacant=%#x  info=%#x\n",
			q.ID, q.Priority, q.Priority, q.Status, q.Vacant, q.Info)
	}
	fmt.Fprintf(out, "  SelfTest   = %s\n", note)
	if devs := eng.Devices(); len(devs) > 0 {
		wedged, why := eng.Wedged()
		if wedged && why != "" {
			fmt.Fprintf(out, "  Status     = %s (wedged=%v: %s)\n", devs[0], wedged, why)
		} else {
			fmt.Fprintf(out, "  Status     = %s (wedged=%v)\n", devs[0], wedged)
		}
	}
	return err
}

func (dk *desktop) openANEDemo() {
	_ = dk.openGioIn(aneDemoTitle, func(ctx context.Context, _ int) (*wm.Window, error) {
		sz := dk.m.Size()
		w, err := dk.m.NewWindow(ctx, aneDemoTitle, max(200, sz.X), max(200, sz.Y))
		if err == nil {
			_ = dk.m.ToggleFullscreen(ctx, w, 1)
		}
		return w, err
	}, newANEGioApp(dk.env))
}

type aneSample struct {
	snap       ane.Snapshot
	hasEngine  bool
	why        string
	testNote   string
	testErr    string
	probeCount int64
	at         time.Time
}

type aneGioApp struct {
	env   Env
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	live    atomic.Pointer[aneSample]
	paused  atomic.Bool
	probes  atomic.Int64
	trigger chan struct{}

	list     widget.List
	probeBtn widget.Clickable
	pauseBtn widget.Clickable
}

func newANEGioApp(env Env) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		if th != nil {
			cp := *th
			cp.TextSize = unit.Sp(wm.BaseFontSize)
			th = &cp
		}
		a := &aneGioApp{
			env:     env,
			th:      th,
			close:   close,
			ctx:     context.Background(),
			wake:    make(chan struct{}, 1),
			trigger: make(chan struct{}, 1),
		}
		a.list.Axis = layout.Vertical
		s := a.readOnce(a.ctx)
		a.live.Store(&s)
		return a
	}
}

func (a *aneGioApp) Closed()               {}
func (a *aneGioApp) Wake() <-chan struct{} { return a.wake }

func (a *aneGioApp) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *aneGioApp) readOnce(ctx context.Context) aneSample {
	eng, why := findANE(a.env)
	if eng == nil {
		return aneSample{why: why, at: time.Now()}
	}
	snap := eng.Snapshot()
	note, err := eng.SelfTest(ctx)
	n := a.probes.Add(1)
	s := aneSample{
		snap:       snap,
		hasEngine:  true,
		testNote:   note,
		probeCount: n,
		at:         time.Now(),
	}
	if err != nil {
		s.testErr = err.Error()
	}
	return s
}

func (a *aneGioApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	p.Go(func(context.Context) {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.trigger:
				s := a.readOnce(ctx)
				a.live.Store(&s)
				a.poke()
			case <-t.C:
				if a.paused.Load() {
					continue
				}
				s := a.readOnce(ctx)
				a.live.Store(&s)
				a.poke()
			}
		}
	})
}

func (a *aneGioApp) Frame(gtx layout.Context) {
	a.keys(gtx)
	for a.probeBtn.Clicked(gtx) {
		select {
		case a.trigger <- struct{}{}:
		default:
		}
	}
	for a.pauseBtn.Clicked(gtx) {
		a.paused.Store(!a.paused.Load())
	}

	paint.Fill(gtx.Ops, a.th.Bg)
	cur := a.live.Load()
	if cur == nil {
		s := a.readOnce(a.ctx)
		cur = &s
	}

	layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return a.header(gtx, cur)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if !cur.hasEngine {
					return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
						return panel.Note(a.th, "Apple Neural Engine not detected: "+cur.why)(gtx)
					})
				}
				sections := []layout.Widget{
					func(gtx layout.Context) layout.Dimensions { return a.topCards(gtx, cur) },
					func(gtx layout.Context) layout.Dimensions { return a.engineGridCard(gtx, cur) },
					func(gtx layout.Context) layout.Dimensions { return a.queuesCard(gtx, cur) },
					func(gtx layout.Context) layout.Dimensions { return a.footerNote(gtx, cur) },
				}
				return material.List(a.th, &a.list).Layout(gtx, len(sections), func(gtx layout.Context, i int) layout.Dimensions {
					return layout.Inset{Bottom: 12}.Layout(gtx, sections[i])
				})
			}),
		)
	})
}

func (a *aneGioApp) keys(gtx layout.Context) {
	filters := []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "W", Required: key.ModCommand},
		key.Filter{Name: "R"},
		key.Filter{Name: key.NameSpace},
	}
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
		case key.NameEscape, "W":
			a.close()
		case "R":
			select {
			case a.trigger <- struct{}{}:
			default:
			}
		case key.NameSpace:
			a.paused.Store(!a.paused.Load())
		}
	}
}

func (a *aneGioApp) header(gtx layout.Context, cur *aneSample) layout.Dimensions {
	badgeText := "OFFLINE"
	badgeColor := style.Warn
	if cur.hasEngine {
		if cur.testErr == "" {
			badgeText = "ONLINE · TM_IS_FINE"
			badgeColor = style.Good
		} else {
			badgeText = "FAULT"
			badgeColor = style.Bad
		}
	}
	pauseLabel := "Pause Poll"
	if a.paused.Load() {
		pauseLabel = "Resume Poll"
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(panel.Title(a.th, "Apple Neural Engine (M1 Pro · t6000)")),
				layout.Rigid(panel.Line(a.th, 13, fmt.Sprintf("16-Core Neural Engine · Live MMIO & DART IOMMU Hardware Explorer · Esc to close"), panel.Muted(a.th))),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: 12}.Layout(gtx, panel.Line(a.th, 14, badgeText, badgeColor))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: 8}.Layout(gtx, panel.Primary(a.th, &a.probeBtn, "Probe Now"))
		}),
		layout.Rigid(panel.Button(a.th, &a.pauseBtn, pauseLabel)),
	)
}

func (a *aneGioApp) topCards(gtx layout.Context, cur *aneSample) layout.Dimensions {
	s := cur.snap
	muted := panel.Muted(a.th)
	statCard := func(title string, rows [][2]string, accent color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				kids := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: 6}.Layout(gtx, panel.Line(a.th, 14, title, accent))
					}),
				}
				for _, kv := range rows {
					kv := kv
					kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(92)
									return panel.Line(a.th, 12, kv[0], muted)(gtx)
								}),
								layout.Flexed(1, panel.Line(a.th, 12, kv[1], a.th.Fg)),
							)
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
			})
		}
	}

	idleStr := "BUSY"
	if s.Idle {
		idleStr = "IDLE (0x1)"
	}
	dispStr := "OFF"
	if s.DispatchOn {
		dispStr = fmt.Sprintf("ENABLED (%#x)", s.TQEn)
	}
	dartStr := "none"
	dartColor := style.Warn
	if s.DARTFault != "" {
		dartStr = "FAULT: " + s.DARTFault
		dartColor = style.Bad
	} else if s.DARTAttached {
		dartStr = "ATTACHED (0 faults)"
		dartColor = style.Good
	}
	probeStr := "PASS"
	probeColor := style.Good
	if cur.testErr != "" {
		probeStr = "FAIL"
		probeColor = style.Bad
	}
	pwr := "none"
	if len(s.PowerDomains) > 0 {
		pwr = strings.Join(s.PowerDomains, ", ")
	}

	return layout.Flex{Alignment: layout.Start}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: 10}.Layout(gtx, statCard("Task Manager", [][2]string{
				{"MMIO Base", fmt.Sprintf("%#x", s.RegBase)},
				{"Dispatch", dispStr},
				{"Status", idleStr},
				{"Committed", fmt.Sprintf("%d", s.Committed)},
			}, a.th.ContrastBg))
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: 10}.Layout(gtx, statCard("DART IOMMU", [][2]string{
				{"State", dartStr},
				{"DART Base", fmt.Sprintf("%#x (s%d)", s.DARTAddr, s.DARTStream)},
				{"IOVA Base", fmt.Sprintf("%#x", s.IOVABase)},
				{"DMA Window", fmtBytes(s.DMASize)},
			}, dartColor))
		}),
		layout.Flexed(1, statCard("Live Probe & Power", [][2]string{
			{"SelfTest", probeStr},
			{"Probes", fmt.Sprintf("%d (%v)", cur.probeCount, s.ProbeDur.Round(time.Microsecond))},
			{"Domains", fmt.Sprintf("%d active", len(s.PowerDomains))},
			{"PMGR", pwr},
		}, probeColor)),
	)
}

// engineGridCard decodes the 20 4-bit health nibbles from TM_ERROR1..3 live.
func (a *aneGioApp) engineGridCard(gtx layout.Context, cur *aneSample) layout.Dimensions {
	s := cur.snap
	muted := panel.Muted(a.th)
	nibbles := make([]byte, 20)
	for i := 0; i < 8; i++ {
		nibbles[i] = byte((s.Error1 >> (4 * i)) & 0xF)
	}
	for i := 0; i < 8; i++ {
		nibbles[8+i] = byte((s.Error2 >> (4 * i)) & 0xF)
	}
	for i := 0; i < 4; i++ {
		nibbles[16+i] = byte((s.Error3 >> (4 * i)) & 0xF)
	}

	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		row := func(start, count int) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				var kids []layout.FlexChild
				for i := 0; i < count; i++ {
					idx := start + i
					v := nibbles[idx]
					c := style.Good
					state := "FINE"
					if v != 0x2 && v != 0x0 {
						c = style.Bad
						state = fmt.Sprintf("ERR %X", v)
					} else if v == 0x0 {
						state = "CLR"
					}
					kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							bg := c
							bg.A = 42
							sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(42))
							paint.FillShape(gtx.Ops, bg, gioclip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(6)).Op(gtx.Ops))
							return layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(panel.Line(a.th, 11, fmt.Sprintf("U%02d", idx), muted)),
									layout.Rigid(panel.Line(a.th, 12, fmt.Sprintf("0x%X · %s", v, state), c)),
								)
							})
						})
					}))
				}
				return layout.Flex{}.Layout(gtx, kids...)
			}
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, panel.Line(a.th, 14, "Engine Health Latches (20 Live Hardware Units)", a.th.Fg)),
						layout.Rigid(panel.Line(a.th, 12, fmt.Sprintf("TM_ERROR1=%#08x  TM_ERROR2=%#08x  TM_ERROR3=%#04x", s.Error1, s.Error2, s.Error3), muted)),
					)
				})
			}),
			layout.Rigid(row(0, 10)),
			layout.Rigid(row(10, 10)),
		)
	})
}

func (a *aneGioApp) queuesCard(gtx layout.Context, cur *aneSample) layout.Dimensions {
	s := cur.snap
	muted := panel.Muted(a.th)
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		kids := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 8}.Layout(gtx, panel.Line(a.th, 14, "Hardware Task Queues (TQ0..TQ7 @ engine+0x21000)", a.th.Fg))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(0.10, panel.Line(a.th, 12, "Queue", muted)),
						layout.Flexed(0.28, panel.Line(a.th, 12, "Priority", muted)),
						layout.Flexed(0.18, panel.Line(a.th, 12, "TQ_STATUS", muted)),
						layout.Flexed(0.22, panel.Line(a.th, 12, "TQ_VACANT", muted)),
						layout.Flexed(0.22, panel.Line(a.th, 12, "TQ_INFO", muted)),
					)
				})
			}),
		}
		for _, q := range s.Queues {
			q := q
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(0.10, panel.Line(a.th, 13, fmt.Sprintf("TQ%d", q.ID), a.th.Fg)),
						layout.Flexed(0.28, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(62)
									return panel.Line(a.th, 12, fmt.Sprintf("%2d (0x%02x)", q.Priority, q.Priority), a.th.Fg)(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									w := gtx.Dp(120)
									h := gtx.Dp(8)
									paint.FillShape(gtx.Ops, panel.Look(a.th).Control, gioclip.Rect{Max: image.Pt(w, h)}.Op())
									fill := min(w, int(q.Priority)*w/31)
									if fill < gtx.Dp(4) && q.Priority > 0 {
										fill = gtx.Dp(4)
									}
									paint.FillShape(gtx.Ops, a.th.ContrastBg, gioclip.Rect{Max: image.Pt(fill, h)}.Op())
									return layout.Dimensions{Size: image.Pt(w, h)}
								}),
							)
						}),
						layout.Flexed(0.18, panel.Line(a.th, 12, fmt.Sprintf("%#x", q.Status), muted)),
						layout.Flexed(0.22, panel.Line(a.th, 12, fmt.Sprintf("%#x", q.Vacant), muted)),
						layout.Flexed(0.22, panel.Line(a.th, 12, fmt.Sprintf("%#x", q.Info), muted)),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

func (a *aneGioApp) footerNote(gtx layout.Context, cur *aneSample) layout.Dimensions {
	msg := "All registers and DART telemetry above are read live from Apple M1 Pro silicon (no simulated ops). HWX microcode task submission is the next milestone."
	if cur.testErr != "" {
		msg = "Probe error: " + cur.testErr + " — " + msg
	}
	return panel.Note(a.th, msg)(gtx)
}
