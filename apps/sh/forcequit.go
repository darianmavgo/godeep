package sh

import (
	"context"
	"fmt"
	"image"
	"strconv"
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

const forceQuitTitle = "Force Quit Applications"

func init() {
	builtins["forcequit"] = builtin{
		"forcequit [-all | -text | PID]: macOS-style Force Quit Applications dialog (Opt+Cmd+Esc), or kill a process by PID",
		forceQuitCmd,
	}
}

func forceQuitCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	showAll := false
	wantText := false
	for _, a := range args {
		switch a {
		case "-all":
			showAll = true
		case "-text":
			wantText = true
		default:
			if len(args) == 1 {
				pid, err := strconv.Atoi(a)
				if err != nil {
					return fmt.Errorf("usage: forcequit [-all | -text | PID]")
				}
				if pid <= 1 {
					return fmt.Errorf("forcequit: refusing to kill kernel/init PID %d", pid)
				}
				if env.Table == nil {
					return fmt.Errorf("forcequit: no process table")
				}
				if err := env.Table.Kill(pid); err != nil {
					return fmt.Errorf("forcequit: %w", err)
				}
				fmt.Fprintf(env.out(), "forcequit: sent kill to PID %d\n", pid)
				return nil
			}
			return fmt.Errorf("usage: forcequit [-all | -text | PID]")
		}
	}
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, forceQuitTitle, newForceQuitApp(env, env.desk, showAll))
	}
	return printForceQuitText(ctx, env, showAll)
}

func printForceQuitText(ctx context.Context, env Env, showAll bool) error {
	out := env.out()
	if env.desk != nil && env.desk.m != nil {
		if st, err := env.desk.m.Inspect(ctx); err == nil {
			apps := groupSwitcherItems(st.Windows)
			if len(apps) > 0 {
				fmt.Fprintln(out, "Desktop Apps:")
				for _, a := range apps {
					hidden := ""
					if a.Hidden {
						hidden = " (hidden)"
					}
					fmt.Fprintf(out, "  %-20s  %d win%s\n", a.App, a.Windows, hidden)
				}
			}
		}
	}
	if env.Table == nil {
		return nil
	}
	gs := proc.Snapshot()
	gcnt := countGoroutinesByPID(gs)
	fmt.Fprintln(out, "Processes:")
	for _, p := range env.Table.List() {
		if p.PID <= 1 || (!showAll && isKernelDriverProc(p.Name)) {
			continue
		}
		fmt.Fprintf(out, "  PID %-5d  %-20s  %s  %dg\n", p.PID, p.Name, p.State(), gcnt[p.PID])
	}
	return nil
}

func isKernelDriverProc(name string) bool {
	return len(name) >= 4 && name[:4] == "drv/"
}

func (dk *desktop) openForceQuit(_ context.Context) {
	_ = dk.openGioIn(forceQuitTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(460*scale, max(300, sz.X-40))
		h := min(400*scale, max(260, sz.Y-60))
		return dk.m.NewWindow(ctx, forceQuitTitle, w, h)
	}, newForceQuitApp(dk.env, dk, false))
}

// buildSwitcherItems groups the desktop's windows into MRU app order.
func (dk *desktop) buildSwitcherItems(ctx context.Context) []wm.SwitcherItem {
	st, err := dk.m.Inspect(ctx)
	if err != nil {
		return nil
	}
	return groupSwitcherItems(st.Windows)
}

// groupSwitcherItems groups windows (ordered bottom-to-top in State.Windows)
// into MRU application order (most recently used first).
func groupSwitcherItems(wins []wm.WindowState) []wm.SwitcherItem {
	var out []wm.SwitcherItem
	idx := map[string]int{}
	for i := len(wins) - 1; i >= 0; i-- {
		w := wins[i]
		name := appName(w.Title)
		if pos, ok := idx[name]; ok {
			out[pos].Windows++
			if !w.Hidden {
				out[pos].Hidden = false
			}
		} else {
			idx[name] = len(out)
			out = append(out, wm.SwitcherItem{
				App:     name,
				Windows: 1,
				Hidden:  w.Hidden,
			})
		}
	}
	return out
}

type fqEntry struct {
	key    string
	isApp  bool
	app    string
	pid    int
	title  string
	detail string
}

type forceQuitApp struct {
	env     Env
	dk      *desktop
	th      *material.Theme
	close   func()
	ctx     context.Context
	p       *proc.Proc
	wake    chan struct{}
	showAll bool

	mu      sync.Mutex
	entries []fqEntry
	note    string

	sel     int
	list    widget.List
	clicks  []widget.Clickable
	quitB   widget.Clickable
	refB    widget.Clickable
	closeB  widget.Clickable
	keyTag  bool
	started bool
}

func newForceQuitApp(env Env, dk *desktop, showAll bool) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &forceQuitApp{
			env:     env,
			dk:      dk,
			th:      th,
			close:   close,
			ctx:     context.Background(),
			wake:    make(chan struct{}, 1),
			showAll: showAll,
		}
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *forceQuitApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx, a.p = ctx, p
	a.sample(ctx)
	if p != nil {
		p.Go(func(pctx context.Context) {
			tk := time.NewTicker(time.Second)
			defer tk.Stop()
			for {
				select {
				case <-tk.C:
					a.sample(pctx)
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

func (a *forceQuitApp) Wake() <-chan struct{} { return a.wake }
func (a *forceQuitApp) Closed()               {}

func (a *forceQuitApp) sample(ctx context.Context) {
	var list []fqEntry
	if a.dk != nil && a.dk.m != nil {
		if st, err := a.dk.m.Inspect(ctx); err == nil {
			for _, it := range groupSwitcherItems(st.Windows) {
				if it.App == forceQuitTitle {
					continue
				}
				det := fmt.Sprintf("%d window", it.Windows)
				if it.Windows != 1 {
					det += "s"
				}
				if it.Hidden {
					det += " · hidden"
				}
				list = append(list, fqEntry{
					key:    "app:" + it.App,
					isApp:  true,
					app:    it.App,
					title:  it.App,
					detail: det,
				})
			}
		}
	}
	selfPID := -1
	if a.p != nil {
		selfPID = a.p.PID
	}
	if a.env.Table != nil {
		gcnt := countGoroutinesByPID(proc.Snapshot())
		for _, p := range a.env.Table.List() {
			if p.PID <= 1 || p.PID == selfPID || p.Name == "forcequit" || (!a.showAll && isKernelDriverProc(p.Name)) {
				continue
			}
			list = append(list, fqEntry{
				key:    fmt.Sprintf("pid:%d", p.PID),
				pid:    p.PID,
				title:  p.Name,
				detail: fmt.Sprintf("PID %d · %s · %dg", p.PID, p.State(), gcnt[p.PID]),
			})
		}
	}
	a.mu.Lock()
	a.entries = list
	a.mu.Unlock()
}

func (a *forceQuitApp) killSelected(entries []fqEntry) {
	if a.sel < 0 || a.sel >= len(entries) {
		return
	}
	e := entries[a.sel]
	if e.isApp && a.dk != nil {
		a.dk.closeAll(a.ctx, e.app)
		a.mu.Lock()
		a.note = fmt.Sprintf("Closed %s", e.app)
		a.mu.Unlock()
	} else if !e.isApp && a.env.Table != nil {
		if e.pid <= 1 {
			a.mu.Lock()
			a.note = fmt.Sprintf("Refusing to kill PID %d", e.pid)
			a.mu.Unlock()
			return
		}
		if err := a.env.Table.Kill(e.pid); err != nil {
			a.mu.Lock()
			a.note = err.Error()
			a.mu.Unlock()
		} else {
			a.mu.Lock()
			a.note = fmt.Sprintf("Sent kill to %s (PID %d)", e.title, e.pid)
			a.mu.Unlock()
		}
	}
	a.sample(a.ctx)
}

func (a *forceQuitApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	entries := append([]fqEntry(nil), a.entries...)
	note := a.note
	a.mu.Unlock()

	if len(a.clicks) < len(entries) {
		extra := make([]widget.Clickable, len(entries)-len(a.clicks))
		a.clicks = append(a.clicks, extra...)
	}
	if a.sel >= len(entries) {
		a.sel = max(0, len(entries)-1)
	}

	if !a.started {
		a.started = true
		gtx.Execute(key.FocusCmd{Tag: &a.keyTag})
	}
	event.Op(gtx.Ops, &a.keyTag)
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &a.keyTag, Name: key.NameEscape},
			key.Filter{Focus: &a.keyTag, Name: key.NameUpArrow},
			key.Filter{Focus: &a.keyTag, Name: key.NameDownArrow},
			key.Filter{Focus: &a.keyTag, Name: key.NameReturn},
			key.Filter{Focus: &a.keyTag, Name: key.NameEnter},
		)
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			switch ke.Name {
			case key.NameEscape:
				a.close()
				return
			case key.NameUpArrow:
				if a.sel > 0 {
					a.sel--
				}
			case key.NameDownArrow:
				if a.sel+1 < len(entries) {
					a.sel++
				}
			case key.NameReturn, key.NameEnter:
				a.killSelected(entries)
			}
		}
	}

	for i := range entries {
		if a.clicks[i].Clicked(gtx) {
			a.sel = i
		}
	}
	if a.quitB.Clicked(gtx) {
		a.killSelected(entries)
	}
	if a.refB.Clicked(gtx) {
		a.sample(a.ctx)
	}
	if a.closeB.Clicked(gtx) {
		a.close()
		return
	}

	layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(panel.Title(th, forceQuitTitle)),
			layout.Rigid(panel.Note(th, "Select an application or process and click Force Quit.")),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Frame(gtx, th, l.Edge, 4, func(gtx layout.Context) layout.Dimensions {
					if len(entries) == 0 {
						return layout.Center.Layout(gtx, panel.Line(th, 13, "No user applications running.", l.Muted))
					}
					return material.List(th, &a.list).Layout(gtx, len(entries), func(gtx layout.Context, i int) layout.Dimensions {
						e := entries[i]
						return panel.Row(gtx, th, &a.clicks[i], i == a.sel, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									dot := image.Pt(gtx.Dp(10), gtx.Dp(10))
									c := l.Accent
									if !e.isApp {
										c = l.Muted
									}
									panel.Rounded(gtx, image.Rectangle{Max: dot}, 5, c)
									return layout.Dimensions{Size: dot}
								}),
								layout.Rigid(layout.Spacer{Width: 10}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(th, 13, e.title)
									lbl.Font.Weight = font.Medium
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
								layout.Rigid(panel.Line(th, 12, e.detail, l.Muted)),
							)
						})
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if note == "" {
					return layout.Spacer{Height: 8}.Layout(gtx)
				}
				return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, panel.Line(th, 12, note, style.Warn))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(panel.Button(th, &a.refB, "Refresh")),
					layout.Flexed(1, layout.Spacer{}.Layout),
					layout.Rigid(panel.Button(th, &a.closeB, "Close")),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(panel.Danger(th, &a.quitB, "Force Quit")),
				)
			}),
		)
	})
}

func countGoroutinesByPID(gs []proc.Goroutine) map[int]int {
	out := make(map[int]int, len(gs))
	for _, g := range gs {
		out[g.PID]++
	}
	return out
}
