package sh

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const activityTitle = "Activity Monitor"

func init() {
	builtins["activity"] = builtin{
		"activity [-text]: native Activity Monitor (CPU, Memory & GC, Processes, Desktop Apps, Drivers)",
		activityCmd,
	}
}

func activityCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && args[0] == "-text"
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, activityTitle, newActivityApp(env, env.desk))
	}
	return printActivityText(ctx, env)
}

func printActivityText(ctx context.Context, env Env) error {
	out := env.out()
	var prev []time.Duration
	var prevAt time.Time
	f := readFacts(env, &prev, &prevAt)
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(out, "Activity Monitor — goroutines=%d heap=%s sys=%s gc=%d procs=%d\n",
		runtime.NumGoroutine(), fmtBytes(ms.HeapAlloc), fmtBytes(ms.Sys), ms.NumGC, f.GOMAXPROCS)
	if env.Table == nil {
		return nil
	}
	gcnt := countGoroutinesByPID(proc.Snapshot())
	rows := buildProcRows(env.Table.List(), gcnt, env.Boot)
	for _, r := range rows {
		fmt.Fprintf(out, "  PID %-5d %-20s %-10s %3dg  up %s\n", r.PID, r.Name, r.State, r.Goroutines, fmtDur(r.Uptime))
	}
	return nil
}

func (dk *desktop) openActivity(_ context.Context) {
	_ = dk.openGioIn(activityTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(780*scale, max(480, sz.X-40))
		h := min(540*scale, max(360, sz.Y-60))
		return dk.m.NewWindow(ctx, activityTitle, w, h)
	}, newActivityApp(dk.env, dk))
}

type actProcRow struct {
	PID        int
	Name       string
	State      string
	Goroutines int
	Uptime     time.Duration
}

type actDriverRow struct {
	Name  string
	State string
	Err   string
}

type actSample struct {
	cpuPct    float64
	cpuOK     bool
	cores     []int
	heapAlloc uint64
	heapSys   uint64
	sys       uint64
	nextGC    uint64
	numGC     uint32
	pauseNS   uint64
	numG      int
	maxProcs  int
	procs     []actProcRow
	apps      []wm.SwitcherItem
	drivers   []actDriverRow
}

const (
	actTabProcs   = 0
	actTabApps    = 1
	actTabMem     = 2
	actTabDrivers = 3
)

const (
	sortByPID  = 0
	sortByName = 1
	sortByG    = 2
)

func buildProcRows(procs []*proc.Proc, gcnt map[int]int, _ time.Time) []actProcRow {
	rows := make([]actProcRow, 0, len(procs))
	now := time.Now()
	for _, p := range procs {
		rows = append(rows, actProcRow{
			PID:        p.PID,
			Name:       p.Name,
			State:      p.State(),
			Goroutines: gcnt[p.PID],
			Uptime:     now.Sub(p.Started),
		})
	}
	return rows
}

func filterAndSortProcRows(rows []actProcRow, query string, sortMode int) []actProcRow {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]actProcRow, 0, len(rows))
	for _, r := range rows {
		if q != "" && !strings.Contains(strings.ToLower(r.Name), q) && !strings.Contains(fmt.Sprint(r.PID), q) {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b actProcRow) int {
		switch sortMode {
		case sortByName:
			if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
				return c
			}
			return a.PID - b.PID
		case sortByG:
			if a.Goroutines != b.Goroutines {
				return b.Goroutines - a.Goroutines
			}
			return a.PID - b.PID
		default:
			return a.PID - b.PID
		}
	})
	return out
}

func formatCPUPercent(pct float64, ok bool) string {
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", pct)
}

type activityApp struct {
	env   Env
	dk    *desktop
	th    *material.Theme
	close func()
	ctx   context.Context
	p     *proc.Proc
	wake  chan struct{}

	mu     sync.Mutex
	sample actSample
	prev   []time.Duration
	prevAt time.Time
	note   string

	tab      int
	sortMode int
	selPID   int
	filterEd widget.Editor

	tabB    [4]widget.Clickable
	sortB   [3]widget.Clickable
	quitB   widget.Clickable
	closeB  widget.Clickable
	list    widget.List
	clicks  []widget.Clickable
	started bool
}

func newActivityApp(env Env, dk *desktop) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &activityApp{
			env:    env,
			dk:     dk,
			th:     th,
			close:  close,
			ctx:    context.Background(),
			wake:   make(chan struct{}, 1),
			selPID: -1,
		}
		a.list.Axis = layout.Vertical
		a.filterEd.SingleLine = true
		return a
	}
}

func (a *activityApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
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

func (a *activityApp) Wake() <-chan struct{} { return a.wake }
func (a *activityApp) Closed()               {}

func (a *activityApp) poll(ctx context.Context) {
	a.mu.Lock()
	prev, prevAt := a.prev, a.prevAt
	a.mu.Unlock()

	f := readFacts(a.env, &prev, &prevAt)
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	gcnt := countGoroutinesByPID(proc.Snapshot())

	var s actSample
	s.cpuPct, s.cpuOK, s.cores = f.CPUPercent, f.CPUOK, f.Cores
	s.heapAlloc, s.heapSys, s.sys = ms.HeapAlloc, ms.HeapSys, ms.Sys
	s.nextGC, s.numGC, s.pauseNS = ms.NextGC, ms.NumGC, ms.PauseTotalNs
	s.numG = runtime.NumGoroutine()
	s.maxProcs = runtime.GOMAXPROCS(0)
	if a.env.Table != nil {
		s.procs = buildProcRows(a.env.Table.List(), gcnt, a.env.Boot)
	}
	if a.dk != nil && a.dk.m != nil {
		if st, err := a.dk.m.Inspect(ctx); err == nil {
			s.apps = groupSwitcherItems(st.Windows)
		}
	}
	if a.env.Dev != nil {
		for _, d := range a.env.Dev.List() {
			errStr := ""
			if d.Err != nil {
				errStr = d.Err.Error()
			}
			state := "waiting"
			switch d.State {
			case dev.Ready:
				state = "ready"
			case dev.Failed:
				state = "failed"
			}
			s.drivers = append(s.drivers, actDriverRow{Name: d.Name, State: state, Err: errStr})
		}
	}

	a.mu.Lock()
	a.prev, a.prevAt, a.sample = prev, prevAt, s
	a.mu.Unlock()
}

func (a *activityApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	s := a.sample
	note := a.note
	a.mu.Unlock()

	for i := range a.tabB {
		if a.tabB[i].Clicked(gtx) {
			a.tab = i
		}
	}
	for i := range a.sortB {
		if a.sortB[i].Clicked(gtx) {
			a.sortMode = i
		}
	}
	if a.closeB.Clicked(gtx) {
		a.close()
		return
	}
	if a.quitB.Clicked(gtx) && a.selPID >= 0 {
		if a.selPID <= 1 {
			a.mu.Lock()
			a.note = fmt.Sprintf("Cannot quit system PID %d", a.selPID)
			a.mu.Unlock()
		} else if a.env.Table != nil {
			if err := a.env.Table.Kill(a.selPID); err != nil {
				a.mu.Lock()
				a.note = err.Error()
				a.mu.Unlock()
			} else {
				a.mu.Lock()
				a.note = fmt.Sprintf("Sent kill to PID %d", a.selPID)
				a.mu.Unlock()
				a.selPID = -1
				a.poll(a.ctx)
			}
		}
	}

	tabLabels := [4]string{"All Processes", "Desktop Apps", "Memory & GC", "Drivers"}
	sortLabels := [3]string{"PID", "Name", "Goroutines"}

	layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Header
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(th, activityTitle)),
					layout.Rigid(panel.Line(th, 12, fmt.Sprintf("%d cores", s.maxProcs), l.Muted)),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// Summary metric cards
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 11, "CPU", l.Muted)),
								layout.Rigid(panel.Line(th, 18, formatCPUPercent(s.cpuPct, s.cpuOK), l.Text)),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 11, "HEAP / SYS", l.Muted)),
								layout.Rigid(panel.Line(th, 16, fmt.Sprintf("%s / %s", fmtBytes(s.heapAlloc), fmtBytes(s.sys)), l.Text)),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 11, "GOROUTINES", l.Muted)),
								layout.Rigid(panel.Line(th, 18, fmt.Sprint(s.numG), l.Text)),
							)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(panel.Line(th, 11, "GC CYCLES", l.Muted)),
								layout.Rigid(panel.Line(th, 18, fmt.Sprint(s.numGC), l.Text)),
							)
						})
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			// Tabs + filter
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, 10)
				for i, label := range tabLabels {
					b := &a.tabB[i]
					lbl := label
					btn := panel.Button(th, b, lbl)
					if a.tab == i {
						btn = panel.Primary(th, b, lbl)
					}
					children = append(children, layout.Rigid(btn), layout.Rigid(layout.Spacer{Width: 6}.Layout))
				}
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if a.tab != actTabProcs {
						return layout.Dimensions{}
					}
					return panel.Field(gtx, th, &a.filterEd, "Filter processes…")
				}))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Sort bar for processes
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.tab != actTabProcs {
					return layout.Dimensions{}
				}
				var ch []layout.FlexChild
				ch = append(ch, layout.Rigid(panel.Line(th, 11, "Sort:", l.Muted)), layout.Rigid(layout.Spacer{Width: 6}.Layout))
				for i, label := range sortLabels {
					b := &a.sortB[i]
					btn := panel.Button(th, b, label)
					if a.sortMode == i {
						btn = panel.Primary(th, b, label)
					}
					ch = append(ch, layout.Rigid(btn), layout.Rigid(layout.Spacer{Width: 6}.Layout))
				}
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, ch...)
				})
			}),
			// Body
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Frame(gtx, th, l.Edge, 4, func(gtx layout.Context) layout.Dimensions {
					switch a.tab {
					case actTabProcs:
						rows := filterAndSortProcRows(s.procs, a.filterEd.Text(), a.sortMode)
						if len(a.clicks) < len(rows) {
							extra := make([]widget.Clickable, len(rows)-len(a.clicks))
							a.clicks = append(a.clicks, extra...)
						}
						for i, r := range rows {
							if a.clicks[i].Clicked(gtx) {
								a.selPID = r.PID
							}
						}
						if len(rows) == 0 {
							return layout.Center.Layout(gtx, panel.Line(th, 13, "No matching processes.", l.Muted))
						}
						return material.List(th, &a.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
							r := rows[i]
							return panel.Row(gtx, th, &a.clicks[i], r.PID == a.selPID, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(54)
										return panel.Line(th, 12, fmt.Sprint(r.PID), l.Muted)(gtx)
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th, 13, r.Name)
										lbl.Font.Weight = font.Medium
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(76)
										return panel.Line(th, 12, r.State, l.Muted)(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(50)
										return panel.Line(th, 12, fmt.Sprintf("%dg", r.Goroutines), l.Text)(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(64)
										return panel.Line(th, 12, fmtDur(r.Uptime), l.Muted)(gtx)
									}),
								)
							})
						})
					case actTabApps:
						if len(s.apps) == 0 {
							return layout.Center.Layout(gtx, panel.Line(th, 13, "No desktop windows open.", l.Muted))
						}
						return material.List(th, &a.list).Layout(gtx, len(s.apps), func(gtx layout.Context, i int) layout.Dimensions {
							it := s.apps[i]
							det := fmt.Sprintf("%d window", it.Windows)
							if it.Windows != 1 {
								det += "s"
							}
							if it.Hidden {
								det += " · hidden"
							}
							return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, panel.Line(th, 13, it.App, l.Text)),
									layout.Rigid(panel.Line(th, 12, det, l.Muted)),
								)
							})
						})
					case actTabMem:
						lines := []struct{ k, v string }{
							{"Heap Allocated", fmtBytes(s.heapAlloc)},
							{"Heap Reserved (Sys)", fmtBytes(s.heapSys)},
							{"Total Runtime Sys", fmtBytes(s.sys)},
							{"Next GC Target", fmtBytes(s.nextGC)},
							{"GC Cycles", fmt.Sprint(s.numGC)},
							{"Total GC Pause", fmt.Sprintf("%.2f ms", float64(s.pauseNS)/1e6)},
							{"Live Goroutines", fmt.Sprint(s.numG)},
							{"GOMAXPROCS", fmt.Sprint(s.maxProcs)},
						}
						return material.List(th, &a.list).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
							return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, panel.Line(th, 13, lines[i].k, l.Muted)),
									layout.Rigid(panel.Line(th, 13, lines[i].v, l.Text)),
								)
							})
						})
					default: // actTabDrivers
						if len(s.drivers) == 0 {
							return layout.Center.Layout(gtx, panel.Line(th, 13, "No devices registered.", l.Muted))
						}
						return material.List(th, &a.list).Layout(gtx, len(s.drivers), func(gtx layout.Context, i int) layout.Dimensions {
							d := s.drivers[i]
							sc := l.Muted
							switch d.State {
							case "ready":
								sc = style.Good
							case "failed":
								sc = style.Bad
							}
							val := d.State
							if d.Err != "" {
								val += " — " + d.Err
							}
							return layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, panel.Line(th, 13, d.Name, l.Text)),
									layout.Rigid(panel.Line(th, 12, val, sc)),
								)
							})
						})
					}
				})
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Footer
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if note == "" {
							return layout.Dimensions{}
						}
						return panel.Line(th, 12, note, style.Warn)(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if a.tab != actTabProcs || a.selPID < 0 {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: 8}.Layout(gtx, panel.Danger(th, &a.quitB, fmt.Sprintf("Quit PID %d", a.selPID)))
					}),
					layout.Rigid(panel.Button(th, &a.closeB, "Close")),
				)
			}),
		)
	})
}
