package taskmgr

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strconv"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// GioOptions wires the Task Manager GioApp to the kernel process table and
// window lifecycle.
type GioOptions struct {
	Table    *proc.Table
	Snapshot func() []proc.Goroutine // optional; defaults to proc.Snapshot
	Kill     func(pid int) error     // optional; defaults to Table.Kill
	Close    func()
}

// GioApp is a dark-themed Gio desktop Task Manager with live process list,
// search/filter box, column sorting (PID, Name, Goroutines), Refresh, and Kill.
type GioApp struct {
	th   *material.Theme
	opts GioOptions

	allRows  []Row
	rows     []Row
	selected int

	filterEd  widget.Editor
	filter    string
	sortKey   SortKey
	sortDesc  bool
	status    string
	statusErr bool

	list       widget.List
	rowBtns    []widget.Clickable
	sortPIDBtn widget.Clickable
	sortNamBtn widget.Clickable
	sortGorBtn widget.Clickable
	refreshBtn widget.Clickable
	killBtn    widget.Clickable
}

// NewGioApp creates a Gio Task Manager window and loads an initial snapshot.
func NewGioApp(th *material.Theme, opts GioOptions) *GioApp {
	a := &GioApp{
		th:       th,
		opts:     opts,
		selected: -1,
	}
	a.filterEd.SingleLine = true
	a.list.Axis = layout.Vertical
	a.Refresh()
	return a
}

// Refresh re-collects the live process & goroutine snapshot and reapplies
// the current filter and sort order.
func (a *GioApp) Refresh() {
	snapFn := a.opts.Snapshot
	if snapFn == nil {
		snapFn = proc.Snapshot
	}
	a.allRows = Collect(a.opts.Table, snapFn())
	a.applyFilterSort()
}

// Rows returns a copy of the currently visible (filtered and sorted) rows.
func (a *GioApp) Rows() []Row {
	out := make([]Row, len(a.rows))
	copy(out, a.rows)
	return out
}

// Selected returns the currently selected row, if any.
func (a *GioApp) Selected() (Row, bool) {
	if a.selected < 0 || a.selected >= len(a.rows) {
		return Row{}, false
	}
	return a.rows[a.selected], true
}

// Select sets the selected row index (clamped to valid range, or -1 if empty).
func (a *GioApp) Select(idx int) {
	if len(a.rows) == 0 {
		a.selected = -1
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(a.rows) {
		idx = len(a.rows) - 1
	}
	a.selected = idx
}

// SetFilter updates the filter text and recomputes visible rows.
func (a *GioApp) SetFilter(q string) {
	a.filter = q
	if a.filterEd.Text() != q {
		a.filterEd.SetText(q)
	}
	a.applyFilterSort()
}

// SetSort sets the sort column and direction and recomputes visible rows.
func (a *GioApp) SetSort(k SortKey, desc bool) {
	a.sortKey = k
	a.sortDesc = desc
	a.applyFilterSort()
}

// ToggleSort switches to k (ascending) or flips ascending/descending if already
// sorting by k.
func (a *GioApp) ToggleSort(k SortKey) {
	if a.sortKey == k {
		a.sortDesc = !a.sortDesc
	} else {
		a.sortKey = k
		a.sortDesc = k == SortByGoroutines // default highest goroutines first
	}
	a.applyFilterSort()
}

// Status returns the current status bar message.
func (a *GioApp) Status() string {
	return a.status
}

// KillSelected kills the currently selected process if it is killable.
func (a *GioApp) KillSelected() error {
	row, ok := a.Selected()
	if !ok {
		a.status = "no process selected"
		a.statusErr = false
		return errors.New("no process selected")
	}
	if !row.Killable || row.PID <= 0 {
		err := fmt.Errorf("cannot kill %s (pid %d)", row.Name, row.PID)
		a.status = err.Error()
		a.statusErr = true
		return err
	}
	killFn := a.opts.Kill
	if killFn == nil && a.opts.Table != nil {
		killFn = a.opts.Table.Kill
	}
	if killFn == nil {
		err := errors.New("kill unavailable (no process table)")
		a.status = err.Error()
		a.statusErr = true
		return err
	}
	if err := killFn(row.PID); err != nil {
		a.status = fmt.Sprintf("kill pid %d failed: %v", row.PID, err)
		a.statusErr = true
		return err
	}
	a.status = fmt.Sprintf("killed %s (pid %d)", row.Name, row.PID)
	a.statusErr = false
	a.Refresh()
	return nil
}

func (a *GioApp) applyFilterSort() {
	var prevPID int
	hasPrev := false
	if a.selected >= 0 && a.selected < len(a.rows) {
		prevPID = a.rows[a.selected].PID
		hasPrev = true
	}

	a.rows = FilterAndSort(a.allRows, a.filter, a.sortKey, a.sortDesc)
	if len(a.rows) == 0 {
		a.selected = -1
		return
	}
	if hasPrev {
		for i, r := range a.rows {
			if r.PID == prevPID {
				a.selected = i
				return
			}
		}
	}
	if a.selected < 0 || a.selected >= len(a.rows) {
		a.selected = 0
	}
}

// Layout draws one frame of the Task Manager window.
func (a *GioApp) Layout(gtx layout.Context) layout.Dimensions {
	if a.handleKeys(gtx) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	// Drain filter editor changes.
	for {
		if _, ok := a.filterEd.Update(gtx); !ok {
			break
		}
	}
	if q := a.filterEd.Text(); q != a.filter {
		a.filter = q
		a.applyFilterSort()
	}

	// Drain toolbar button clicks.
	if a.sortPIDBtn.Clicked(gtx) {
		a.ToggleSort(SortByPID)
	}
	if a.sortNamBtn.Clicked(gtx) {
		a.ToggleSort(SortByName)
	}
	if a.sortGorBtn.Clicked(gtx) {
		a.ToggleSort(SortByGoroutines)
	}
	if a.refreshBtn.Clicked(gtx) {
		a.Refresh()
		a.status = "refreshed"
		a.statusErr = false
	}
	if a.killBtn.Clicked(gtx) {
		_ = a.KillSelected()
	}

	// Drain row selection clicks.
	for len(a.rowBtns) < len(a.rows) {
		a.rowBtns = append(a.rowBtns, widget.Clickable{})
	}
	for i := range a.rows {
		if a.rowBtns[i].Clicked(gtx) {
			a.selected = i
		}
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutToolbar(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return tmHrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutHeader(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return tmHrule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.layoutRows(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return tmHrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutStatusBar(gtx, look)
		}),
	)
}

func (a *GioApp) handleKeys(gtx layout.Context) (closed bool) {
	event.Op(gtx.Ops, a)
	filters := []event.Filter{
		key.Filter{Name: key.NameF5},
		key.Filter{Name: "R", Required: key.ModShortcut},
		key.Filter{Name: "R", Required: key.ModCtrl},
		key.Filter{Name: key.NameUpArrow},
		key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModCtrl},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameF5:
			a.Refresh()
		case "R":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				a.Refresh()
			}
		case key.NameUpArrow:
			if len(a.rows) > 0 {
				a.Select(a.selected - 1)
			}
		case key.NameDownArrow:
			if len(a.rows) > 0 {
				a.Select(a.selected + 1)
			}
		case key.NameEscape:
			if a.filter != "" {
				a.SetFilter("")
			}
		case "W":
			if (ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl)) && a.opts.Close != nil {
				a.opts.Close()
				return true
			}
		}
	}
	return false
}

func (a *GioApp) sortLabel(base string, k SortKey) string {
	if a.sortKey != k {
		return base
	}
	if a.sortDesc {
		return base + " ▼"
	}
	return base + " ▲"
}

func (a *GioApp) layoutToolbar(gtx layout.Context, look style.Look) layout.Dimensions {
	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				ed := material.Editor(a.th, &a.filterEd, "Filter processes (PID, name, state)…")
				ed.TextSize = unit.Sp(13)
				ed.Color = look.Text
				ed.HintColor = look.Muted
				return ed.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(panel.Button(a.th, &a.sortPIDBtn, a.sortLabel("PID", SortByPID))),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Button(a.th, &a.sortNamBtn, a.sortLabel("Name", SortByName))),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Button(a.th, &a.sortGorBtn, a.sortLabel("Goroutines", SortByGoroutines))),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(panel.Button(a.th, &a.refreshBtn, "Refresh")),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Button(a.th, &a.killBtn, "Kill")),
		)
	})
}

func (a *GioApp) layoutHeader(gtx layout.Context, look style.Look) layout.Dimensions {
	return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(64)
				return panel.Line(a.th, 11, "PID", look.Muted)(gtx)
			}),
			layout.Flexed(1, panel.Line(a.th, 11, "NAME", look.Muted)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(96)
				return panel.Line(a.th, 11, "STATE", look.Muted)(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(84)
				return panel.Line(a.th, 11, "GOROUTINES", look.Muted)(gtx)
			}),
		)
	})
}

func (a *GioApp) layoutRows(gtx layout.Context, look style.Look) layout.Dimensions {
	if len(a.rows) == 0 {
		return layout.Center.Layout(gtx, panel.Line(a.th, 12, "No matching processes", look.Muted))
	}
	return material.List(a.th, &a.list).Layout(gtx, len(a.rows), func(gtx layout.Context, i int) layout.Dimensions {
		r := a.rows[i]
		chosen := i == a.selected
		pidStr := strconv.Itoa(r.PID)
		if r.PID < 0 {
			pidStr = "-"
		}
		stateCol := look.Muted
		if r.State == "running" {
			stateCol = style.Good
		} else if r.State == "orphaned" {
			stateCol = style.Warn
		}
		return panel.Row(gtx, a.th, &a.rowBtns[i], chosen, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Dp(64)
					l := material.Label(a.th, 12, pidStr)
					l.Color = look.Accent
					l.Font.Weight = font.Bold
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Flexed(1, panel.Line(a.th, 12, r.Name, look.Text)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Dp(96)
					return panel.Line(a.th, 12, r.State, stateCol)(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Dp(84)
					return panel.Line(a.th, 12, strconv.Itoa(r.Goroutines), look.Text)(gtx)
				}),
			)
		})
	})
}

func (a *GioApp) layoutStatusBar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	totalG := 0
	for _, r := range a.allRows {
		totalG += r.Goroutines
	}
	summary := fmt.Sprintf("%d/%d processes · %d goroutines", len(a.rows), len(a.allRows), totalG)

	statusCol := style.Good
	if a.statusErr {
		statusCol = style.Bad
	}
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Line(a.th, 11, summary, look.Text)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.status == "" {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
				}
				return layout.Inset{Left: 10}.Layout(gtx, panel.Line(a.th, 11, "· "+a.status, statusCol))
			}),
			layout.Rigid(panel.Line(a.th, 11, "F5/Cmd+R Refresh · Esc Clear Filter", look.Muted)),
		)
	})
}

func tmHrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
