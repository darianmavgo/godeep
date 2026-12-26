package sh

import (
	"context"
	"fmt"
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

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

// The About System window, laid out as macOS's System Information: kinds of hardware on
// the left, their devices in a table, the chosen device's details below.

const (
	aboutTitle = "About System"
	aboutEvery = 2 * time.Second
)

func (dk *desktop) openAbout(group string) {
	_ = dk.openGioIn(aboutTitle, func(ctx context.Context, _ int) (*wm.Window, error) {
		sz := dk.m.Size()
		w, err := dk.m.NewWindow(ctx, aboutTitle, max(200, sz.X), max(200, sz.Y))
		if err == nil {
			_ = dk.m.ToggleFullscreen(ctx, w, 1)
		}
		return w, err
	}, newAboutApp(dk.env, group))
}

// hwGroupIndex is a group's place in the sidebar, or -1.
func hwGroupIndex(id string) int {
	for i, g := range hwGroups {
		if g.id == id {
			return i
		}
	}
	return -1
}

type aboutApp struct {
	env   Env
	th    *material.Theme
	close func()
	wake  chan struct{}

	tree  atomic.Pointer[hwTree]
	live  atomic.Pointer[hwLive]
	saved atomic.Pointer[hwSaved]
	fail  atomic.Pointer[string]

	group  int
	chosen string // a node's id
	side   []widget.Clickable
	sideL  widget.List
	list   widget.List
	more   widget.List
	find   widget.Editor
	rows   map[string]*widget.Clickable
}

func newAboutApp(env Env, group string) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		cp := *th
		cp.TextSize = unit.Sp(wm.BaseFontSize)
		a := &aboutApp{env: env, th: &cp, close: close, wake: make(chan struct{}, 1),
			group: max(0, hwGroupIndex(group)), side: make([]widget.Clickable, len(hwGroups)), rows: map[string]*widget.Clickable{}}
		a.sideL.Axis, a.list.Axis, a.more.Axis = layout.Vertical, layout.Vertical, layout.Vertical
		a.find.SingleLine = true
		return a
	}
}

func (a *aboutApp) Closed()               {}
func (a *aboutApp) Wake() <-chan struct{} { return a.wake }

// Window starts the readers: the tree and what runs, which is quick, and
// beside it the saved records, which may take seconds.
func (a *aboutApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	got := make(chan struct{}, 1)
	p.Go(func(context.Context) {
		a.readSaved(ctx)
		got <- struct{}{}
	})
	p.Go(func(context.Context) {
		t := time.NewTicker(aboutEvery)
		defer t.Stop()
		for a.read() {
			select {
			case a.wake <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return
			case <-got:
			case <-t.C:
			}
		}
		select {
		case a.wake <- struct{}{}:
		default:
		}
	})
}

func (a *aboutApp) readSaved(ctx context.Context) {
	s := savedHW(ctx, a.env)
	a.saved.Store(&s)
}

// read reads the tree once and the devices' state each time.
func (a *aboutApp) read() bool {
	t := a.tree.Load()
	if t == nil {
		var err error
		if t, err = readHWTree(a.env); err != nil {
			s := err.Error()
			a.fail.Store(&s)
			return false
		}
	}
	var saved hwSaved
	if s := a.saved.Load(); s != nil {
		saved = *s
	}
	a.live.Store(readHWLive(a.env, t, saved))
	a.tree.Store(t)
	return true
}

// shown are the lines of the table: the group's, or what matches the search
// in the whole tree.
func (a *aboutApp) shown(t *hwTree, l *hwLive) []*hwNode {
	words := strings.Fields(strings.ToLower(a.find.Text()))
	if len(words) == 0 {
		return t.inGroup(l, hwGroups[a.group].id)
	}
	var out []*hwNode
	for _, n := range append(append([]*hwNode(nil), t.nodes...), l.extra...) {
		s := strings.ToLower(strings.Join([]string{n.id, n.name, n.compats, n.kind.name, l.source(n), l.status(n).text}, " "))
		all := true
		for _, w := range words {
			all = all && strings.Contains(s, w)
		}
		if all {
			out = append(out, n)
		}
	}
	return out
}

func (a *aboutApp) Frame(gtx layout.Context) {
	paint.Fill(gtx.Ops, a.th.Bg)
	t, l := a.tree.Load(), a.live.Load()
	if t == nil {
		a.keys(gtx, nil)
		layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(panel.Title(a.th, aboutTitle)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if e := a.fail.Load(); e != nil {
						return panel.Note(a.th, *e)(gtx)
					}
					return a.overview(gtx, nil, nil)
				}))
		})
		return
	}
	for i := range a.side {
		for a.side[i].Clicked(gtx) {
			a.pick(i)
			gtx.Execute(key.FocusCmd{})
		}
	}
	nodes := a.shown(t, l)
	a.keys(gtx, nodes)
	nodes = a.shown(t, l) // the keys may have changed the group
	layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.sidebar(gtx, t, l) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return a.body(gtx, t, l, nodes) }))
}

func (a *aboutApp) pick(i int) {
	a.group = i
	a.find.SetText("")
	a.list.ScrollTo(0)
}

// keys: Esc clears the search, then closes; the arrows go through the
// devices, with Cmd through the groups.
func (a *aboutApp) keys(gtx layout.Context, nodes []*hwNode) {
	filters := []event.Filter{key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameUpArrow, Optional: key.ModCommand}, key.Filter{Name: key.NameDownArrow, Optional: key.ModCommand}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if e.Name == key.NameEscape {
			if a.find.Text() == "" {
				a.close()
			}
			a.find.SetText("")
			continue
		}
		d := 1
		if e.Name == key.NameUpArrow {
			d = -1
		}
		if e.Modifiers.Contain(key.ModCommand) {
			a.pick(min(max(a.group+d, 0), len(a.side)-1))
			return // nodes are the old group's
		}
		at := -1
		for i, n := range nodes {
			if n.id == a.chosen {
				at = i
			}
		}
		if at = min(max(at+d, 0), len(nodes)-1); at < 0 {
			continue
		}
		a.choose(nodes[at].id)
		if p := a.list.Position; at < p.First || at >= p.First+p.Count-1 {
			a.list.ScrollTo(max(0, at-p.Count/2))
		}
	}
}

func (a *aboutApp) choose(id string) {
	if a.chosen != id {
		a.chosen = id
		a.more.ScrollTo(0)
	}
}

// icon is a kind's sign in a column of its own.
func (a *aboutApp) icon(k hwKind, c color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(26)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, w
		d := panel.Line(a.th, 16, string(k.icon), c)(gtx)
		d.Size.X = w
		return d
	}
}

func (a *aboutApp) sidebar(gtx layout.Context, t *hwTree, l *hwLive) layout.Dimensions {
	return panel.Sidebar(gtx, a.th, style.SideWidth+20, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.sideL).Layout(gtx, len(a.side), func(gtx layout.Context, i int) layout.Dimensions {
			g := hwGroups[i]
			count := ""
			if g.id != groupOverview {
				count = fmt.Sprint(len(t.inGroup(l, g.id)))
			}
			return panel.Row(gtx, a.th, &a.side[i], i == a.group && a.find.Text() == "", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(a.icon(g.kind, a.th.ContrastBg)),
					layout.Flexed(1, panel.Line(a.th, 13, g.name, a.th.Fg)),
					layout.Rigid(panel.Line(a.th, 11, count, panel.Muted(a.th))))
			})
		})
	})
}

func (a *aboutApp) body(gtx layout.Context, t *hwTree, l *hwLive, nodes []*hwNode) layout.Dimensions {
	muted := panel.Muted(a.th)
	var chosen *hwNode
	for _, n := range nodes {
		if n.id == a.chosen {
			chosen = n
		}
	}
	return layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		title := aboutTitle
		if g := hwGroups[a.group]; g.id != groupOverview {
			title = aboutTitle + " — " + g.name
		}
		top := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Title(a.th, title)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Max.X = min(gtx.Dp(240), gtx.Constraints.Max.X)
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return panel.Field(gtx, a.th, &a.find, "Search every device")
					}))
			}),
			layout.Rigid(panel.Note(a.th, t.about())),
		}
		if hwGroups[a.group].id == groupOverview && a.find.Text() == "" {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(top, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return a.overview(gtx, t, l)
			}))...)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(top,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 12, Right: 12, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return a.columns(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 26}.Layout(gtx, panel.Line(a.th, 12, "Device", muted))
					}, panel.Line(a.th, 12, "Driver", muted), panel.Line(a.th, 12, "Last IO status", muted))
				})
			}),
			layout.Flexed(3, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				if len(nodes) == 0 {
					return panel.Note(a.th, "Nothing here.")(gtx)
				}
				return material.List(a.th, &a.list).Layout(gtx, len(nodes), func(gtx layout.Context, i int) layout.Dimensions {
					return a.line(gtx, l, nodes[i])
				})
			}),
			layout.Flexed(2, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = gtx.Constraints.Max
					if chosen == nil {
						return panel.Note(a.th, "Choose a device to see its driver, status, registers and properties.")(gtx)
					}
					return a.details(gtx, l, chosen)
				})
			}))...)
	})
}

func (a *aboutApp) columns(gtx layout.Context, name, driver, status layout.Widget) layout.Dimensions {
	cell := func(w layout.Widget) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Right: 12}.Layout(gtx, w)
		}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(0.38, cell(name)), layout.Flexed(0.26, cell(driver)), layout.Flexed(0.36, cell(status)))
}

func (a *aboutApp) line(gtx layout.Context, l *hwLive, n *hwNode) layout.Dimensions {
	b := a.rows[n.id]
	if b == nil {
		b = &widget.Clickable{}
		a.rows[n.id] = b
	}
	for b.Clicked(gtx) {
		a.choose(n.id)
	}
	muted := panel.Muted(a.th)
	st, src := l.status(n), l.source(n)
	fg, tint, dc, sc := a.th.Fg, a.th.ContrastBg, a.th.Fg, muted
	if n.off || n.compats == "" {
		fg, tint = muted, muted
	}
	if src == noDriver {
		dc = muted
	}
	switch st.level {
	case ioGood:
		sc = style.Good
	case ioWarn:
		sc = style.Warn
	case ioBad:
		sc = style.Bad
	case ioOld:
		sc = a.th.Fg
	}
	var in unit.Dp
	if hwGroups[a.group].id == groupTree && a.find.Text() == "" {
		in = unit.Dp(12 * n.depth)
	}
	return panel.Row(gtx, a.th, b, n.id == a.chosen, func(gtx layout.Context) layout.Dimensions {
		return a.columns(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(layout.Spacer{Width: in}.Layout),
				layout.Rigid(a.icon(n.kind, tint)),
				layout.Flexed(1, panel.Line(a.th, 13, n.name, fg)))
		}, panel.Line(a.th, 12, src, dc), panel.Line(a.th, 12, st.text, sc))
	})
}

func (a *aboutApp) details(gtx layout.Context, l *hwLive, n *hwNode) layout.Dimensions {
	lines := n.details(l)
	defer gioclip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.more).Layout(gtx, len(lines)+1, func(gtx layout.Context, i int) layout.Dimensions {
			if i == 0 {
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(a.icon(n.kind, a.th.ContrastBg)), layout.Flexed(1, panel.Line(a.th, 15, n.name, a.th.Fg)))
				})
			}
			return a.pair(gtx, 12, lines[i-1])
		})
	})
}

// overview is the first page: the software and the hardware in sum.
func (a *aboutApp) overview(gtx layout.Context, t *hwTree, l *hwLive) layout.Dimensions {
	secs := []infoSection{softwareInfo(a.env), t.hardwareInfo(l)}
	return material.List(a.th, &a.list).Layout(gtx, len(secs), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(panel.Head(a.th, secs[i].title)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
					var kids []layout.FlexChild
					for _, kv := range secs[i].lines {
						kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.pair(gtx, 13, kv) }))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
				})
			}))
	})
}

// pair is a name and its value beside it.
func (a *aboutApp) pair(gtx layout.Context, sp unit.Sp, kv [2]string) layout.Dimensions {
	return layout.Inset{Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = min(gtx.Dp(210), gtx.Constraints.Max.X)
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return panel.Line(a.th, sp, kv[0], panel.Muted(a.th))(gtx)
			}),
			layout.Flexed(1, material.Label(a.th, sp, kv[1]).Layout))
	})
}
