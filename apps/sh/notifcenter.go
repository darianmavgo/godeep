package sh

import (
	"context"
	"fmt"
	"image"
	"runtime"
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
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
)

const notifCenterTitle = "Notification Center"

func init() {
	builtins["notifcenter"] = builtin{
		"notifcenter [-text]: macOS-style Notification Center slide-over (calendar, Focus/DND, widgets, grouped notifications)",
		notifCenterCmd,
	}
}

func notifCenterCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && args[0] == "-text"
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, notifCenterTitle, newNotifCenterApp(env, env.desk))
	}
	return printNotifCenterText(ctx, env)
}

func printNotifCenterText(ctx context.Context, env Env) error {
	out := env.out()
	now := deskNow(env)
	snap := session.snap()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(out, "Notification Center — %s\n", now.Format("Monday, January 2, 2006 15:04"))
	fmt.Fprintf(out, "  Focus/DND: quiet=%v\n", snap.Quiet)
	fmt.Fprintf(out, "  Memory:    %s heap / %s sys (%dg)\n", fmtBytes(ms.HeapAlloc), fmtBytes(ms.Sys), runtime.NumGoroutine())
	if bat := readBattery(ctx, env); bat != nil {
		fmt.Fprintf(out, "  Battery:   %d%% (charging=%v)\n", bat.Percent, bat.Charging)
	}
	if st, err := godeepDB(ctx, env); err == nil {
		all, _ := st.Notifications(ctx, 50)
		groups := groupNotifications(all)
		fmt.Fprintf(out, "  Notifications: %d in %d group(s)\n", len(all), len(groups))
		for _, g := range groups {
			fmt.Fprintf(out, "    [%s] (%d)\n", g.App, len(g.Items))
			for _, n := range g.Items {
				fmt.Fprintf(out, "      - %s %s\n", n.Title, n.Body)
			}
		}
	}
	return nil
}

func (dk *desktop) toggleNotifCenter(ctx context.Context) {
	dk.ncMu.Lock()
	closeFn := dk.ncClose
	dk.ncMu.Unlock()
	if closeFn != nil {
		closeFn()
		return
	}
	_ = dk.openGioIn(notifCenterTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(360*scale, max(280, sz.X-24))
		h := max(420, sz.Y-80*scale)
		win, err := dk.m.NewWindow(ctx, notifCenterTitle, w, h)
		if err == nil {
			_ = dk.m.Tile(ctx, win, wm.TileRight)
		}
		return win, err
	}, newNotifCenterApp(dk.env, dk))
}

// monthGrid returns a 6×7 Sunday-first calendar matrix for year/month (0 = empty).
func monthGrid(year int, month time.Month) [6][7]int {
	var grid [6][7]int
	first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	days := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	col := int(first.Weekday())
	row := 0
	for d := 1; d <= days; d++ {
		grid[row][col] = d
		col++
		if col == 7 {
			col = 0
			row++
		}
	}
	return grid
}

type notifGroup struct {
	App   string
	Items []settings.Notification
}

// groupNotifications groups notifications by App while preserving the
// newest-first ordering of the first occurrence of each app.
func groupNotifications(list []settings.Notification) []notifGroup {
	var out []notifGroup
	idx := map[string]int{}
	for _, n := range list {
		app := n.App
		if app == "" {
			app = "System"
		}
		if pos, ok := idx[app]; ok {
			out[pos].Items = append(out[pos].Items, n)
		} else {
			idx[app] = len(out)
			out = append(out, notifGroup{App: app, Items: []settings.Notification{n}})
		}
	}
	return out
}

type ncSnap struct {
	now       time.Time
	quiet     bool
	cpuPct    float64
	cpuOK     bool
	heapAlloc uint64
	batPct    int
	hasBat    bool
	groups    []notifGroup
	total     int
}

type notifCenterApp struct {
	env   Env
	dk    *desktop
	th    *material.Theme
	close func()
	ctx   context.Context
	p     *proc.Proc
	wake  chan struct{}

	mu     sync.Mutex
	snap   ncSnap
	prev   []time.Duration
	prevAt time.Time

	dndB    widget.Clickable
	focusB  widget.Clickable
	clearB  widget.Clickable
	closeB  widget.Clickable
	list    widget.List
	dismiss map[int64]*widget.Clickable
	runB    map[int64]*widget.Clickable
	keyTag  bool
	started bool
}

func newNotifCenterApp(env Env, dk *desktop) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &notifCenterApp{
			env:     env,
			dk:      dk,
			th:      th,
			close:   close,
			ctx:     context.Background(),
			wake:    make(chan struct{}, 1),
			dismiss: map[int64]*widget.Clickable{},
			runB:    map[int64]*widget.Clickable{},
		}
		a.list.Axis = layout.Vertical
		if dk != nil {
			dk.ncMu.Lock()
			dk.ncClose = close
			dk.ncMu.Unlock()
		}
		return a
	}
}

func (a *notifCenterApp) Closed() {
	if a.dk != nil {
		a.dk.ncMu.Lock()
		a.dk.ncClose = nil
		a.dk.ncMu.Unlock()
	}
}

func (a *notifCenterApp) Wake() <-chan struct{} { return a.wake }

func (a *notifCenterApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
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

func (a *notifCenterApp) poll(ctx context.Context) {
	a.mu.Lock()
	prev, prevAt := a.prev, a.prevAt
	a.mu.Unlock()
	f := readFacts(a.env, &prev, &prevAt)
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	ps := session.snap()
	s := ncSnap{
		now:       deskNow(a.env),
		quiet:     ps.Quiet,
		cpuPct:    f.CPUPercent,
		cpuOK:     f.CPUOK,
		heapAlloc: ms.HeapAlloc,
	}
	if bat := readBattery(ctx, a.env); bat != nil {
		s.batPct = bat.Percent
		s.hasBat = true
	}
	if st, err := godeepDB(ctx, a.env); err == nil {
		all, _ := st.Notifications(ctx, 100)
		s.total = len(all)
		s.groups = groupNotifications(all)
	}
	a.mu.Lock()
	a.prev, a.prevAt, a.snap = prev, prevAt, s
	a.mu.Unlock()
}

func (a *notifCenterApp) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *notifCenterApp) async(fn func(context.Context)) {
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

func (a *notifCenterApp) Frame(gtx layout.Context) {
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

	if a.closeB.Clicked(gtx) {
		a.close()
		return
	}
	if a.dndB.Clicked(gtx) {
		session.apply("quiet")
		a.poll(a.ctx)
	}
	if a.focusB.Clicked(gtx) && a.dk != nil {
		a.dk.openApp(a.ctx, 0, "focus status")
	}
	if a.clearB.Clicked(gtx) {
		a.async(func(ctx context.Context) {
			if st, err := godeepDB(ctx, a.env); err == nil {
				_ = st.ClearNotifications(ctx, 0)
			}
		})
	}

	for _, g := range s.groups {
		for _, n := range g.Items {
			id := n.ID
			db := a.dismiss[id]
			if db == nil {
				db = &widget.Clickable{}
				a.dismiss[id] = db
			}
			if db.Clicked(gtx) {
				a.async(func(ctx context.Context) {
					if st, err := godeepDB(ctx, a.env); err == nil {
						_ = st.ClearNotifications(ctx, id)
					}
				})
			}
			rb := a.runB[id]
			if rb == nil {
				rb = &widget.Clickable{}
				a.runB[id] = rb
			}
			if rb.Clicked(gtx) && n.Action != "" && a.dk != nil {
				a.dk.openApp(a.ctx, 0, n.Action)
			}
		}
	}

	grid := monthGrid(s.now.Year(), s.now.Month())
	today := s.now.Day()
	dndLabel := "Enable DND"
	if s.quiet {
		dndLabel = "DND On"
	}
	batText := "—"
	if s.hasBat {
		batText = fmt.Sprintf("%d%%", s.batPct)
	}

	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, notifCenterTitle)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if s.total == 0 {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: 6}.Layout(gtx, panel.Button(th, &a.clearB, "Clear"))
					}),
					layout.Rigid(panel.Button(th, &a.closeB, "×")),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// Focus / DND card
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 13, "Focus & Do Not Disturb", l.Text)),
								layout.Rigid(panel.Line(th, 11, s.now.Format("Mon, Jan 2 · 15:04"), l.Muted)),
							)
						}),
						layout.Rigid(panel.Button(th, &a.focusB, "Focus")),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if s.quiet {
								return panel.Primary(th, &a.dndB, dndLabel)(gtx)
							}
							return panel.Button(th, &a.dndB, dndLabel)(gtx)
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Monthly Calendar widget
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					rows := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(th, 13, s.now.Format("January 2006"))
							lbl.Font.Weight = font.Bold
							return layout.Inset{Bottom: 6}.Layout(gtx, lbl.Layout)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							days := [7]string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"}
							ch := make([]layout.FlexChild, 7)
							for i, d := range days {
								dd := d
								ch[i] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Center.Layout(gtx, panel.Line(th, 11, dd, l.Muted))
								})
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, ch...)
						}),
					}
					for r := range 6 {
						if r > 0 && grid[r][0] == 0 && grid[r][6] == 0 {
							break
						}
						rr := grid[r]
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							ch := make([]layout.FlexChild, 7)
							for c := range 7 {
								day := rr[c]
								ch[c] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									if day == 0 {
										return layout.Dimensions{Size: image.Pt(0, gtx.Dp(20))}
									}
									if day == today {
										return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											sz := image.Pt(gtx.Dp(22), gtx.Dp(20))
											panel.Rounded(gtx, image.Rectangle{Max: sz}, 5, l.Accent)
											gtx.Constraints = layout.Exact(sz)
											return layout.Center.Layout(gtx, panel.Line(th, 11, fmt.Sprint(day), l.OnAccent))
										})
									}
									return layout.Center.Layout(gtx, panel.Line(th, 11, fmt.Sprint(day), l.Text))
								})
							}
							return layout.Inset{Top: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, ch...)
							})
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Compact System widget strip
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 10, "BATTERY", l.Muted)),
								layout.Rigid(panel.Line(th, 14, batText, l.Text)),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 10, "CPU", l.Muted)),
								layout.Rigid(panel.Line(th, 14, formatCPUPercent(s.cpuPct, s.cpuOK), l.Text)),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 10, "HEAP", l.Muted)),
								layout.Rigid(panel.Line(th, 13, fmtBytes(s.heapAlloc), l.Text)),
							)
						})
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(panel.Head(th, fmt.Sprintf("Notifications (%d)", s.total))),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(s.groups) == 0 {
					return layout.Center.Layout(gtx, panel.Line(th, 13, "No notifications", l.Muted))
				}
				return material.List(th, &a.list).Layout(gtx, len(s.groups), func(gtx layout.Context, gi int) layout.Dimensions {
					g := s.groups[gi]
					children := []layout.FlexChild{
						layout.Rigid(panel.Line(th, 11, g.App, l.Accent)),
					}
					for _, n := range g.Items {
						n := n
						rb := a.runB[n.ID]
						db := a.dismiss[n.ID]
						children = append(children, layout.Rigid(layout.Spacer{Height: 4}.Layout))
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return rb.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
											layout.Rigid(panel.Line(th, 12, n.Title, l.Text)),
											layout.Rigid(panel.Line(th, 11, n.Body+" · "+ago(s.now, n.Created), l.Muted)),
										)
									}),
									layout.Rigid(panel.Button(th, db, "×")),
								)
							})
						}))
					}
					return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
						})
					})
				})
			}),
		)
	})
}
