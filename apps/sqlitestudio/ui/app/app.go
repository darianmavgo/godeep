package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"sync"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/sqlitestudio/db"
	"godeep/apps/sqlitestudio/introspect"
	"godeep/apps/sqlitestudio/query"
	"godeep/apps/sqlitestudio/ui/grid"
	"godeep/apps/sqlitestudio/ui/theme"
)

type activeTab int

const (
	tabData activeTab = iota
	tabSQL
)

type workerCmdKind int

const (
	cmdOpen workerCmdKind = iota
	cmdLoadTable
	cmdRunSQL
)

type workerCmd struct {
	kind     workerCmdKind
	path     string
	readOnly bool
	pageReq  query.PageRequest
	sqlText  string
}

// App is the top-level Gio application state for SQLite Studio.
type App struct {
	th     *theme.Theme
	mgr    *db.Manager
	cmdCh  chan workerCmd
	window *app.Window

	mu            sync.Mutex
	schema        *introspect.Schema
	selectedTable string
	tableRes      *query.Result
	sqlRes        *query.Result
	statusMsg     string
	errMsg        string
	busy          bool

	// UI widgets (owned exclusively by the Gio frame goroutine)
	tab          activeTab
	tabDataBtn   widget.Clickable
	tabSQLBtn    widget.Clickable
	pathEd       widget.Editor
	openBtn      widget.Clickable
	refreshBtn   widget.Clickable
	readOnlyBool widget.Bool

	sidebarList widget.List
	tableClicks []widget.Clickable

	filterEd    widget.Editor
	applyFilter widget.Clickable
	clearFilter widget.Clickable
	prevPageBtn widget.Clickable
	nextPageBtn widget.Clickable
	pageOffset  int64
	pageLimit   int

	dataGrid *grid.Grid
	sqlEd    widget.Editor
	runBtn   widget.Clickable
	sqlGrid  *grid.Grid
}

// Run starts the Gio window and async DB worker loop.
func Run(initialPath string) error {
	w := new(app.Window)
	w.Option(
		app.Title("SQLite Studio — Pure Go"),
		app.Size(unit.Dp(1280), unit.Dp(820)),
	)

	a := &App{
		th:        theme.NewDark(),
		mgr:       db.NewManager(),
		cmdCh:     make(chan workerCmd, 16),
		window:    w,
		pageLimit: 200,
		dataGrid:  grid.New(),
		sqlGrid:   grid.New(),
		statusMsg: "Enter a local SQLite file path and click Open.",
	}
	a.pathEd.SingleLine = true
	a.pathEd.Submit = true
	a.filterEd.SingleLine = true
	a.filterEd.Submit = true
	a.sidebarList.Axis = layout.Vertical
	a.sqlEd.SetText("SELECT name, type FROM sqlite_master ORDER BY type, name;")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer a.mgr.Close()

	go a.workerLoop(ctx)

	if initialPath != "" {
		a.pathEd.SetText(initialPath)
		a.sendCmd(workerCmd{kind: cmdOpen, path: initialPath, readOnly: a.readOnlyBool.Value})
	}

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			a.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (a *App) sendCmd(c workerCmd) {
	select {
	case a.cmdCh <- c:
	default:
		// Drop oldest if flooded; keep UI non-blocking.
	}
}

func (a *App) workerLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-a.cmdCh:
			a.handleCmd(ctx, c)
		}
	}
}

func (a *App) handleCmd(ctx context.Context, c workerCmd) {
	a.mu.Lock()
	a.busy = true
	a.errMsg = ""
	a.mu.Unlock()
	a.window.Invalidate()

	switch c.kind {
	case cmdOpen:
		if err := a.mgr.Open(ctx, c.path, c.readOnly); err != nil {
			a.setResult(func() {
				a.errMsg = err.Error()
				a.statusMsg = "Open failed"
			})
			return
		}
		sc, err := introspect.Load(ctx, a.mgr.DB())
		if err != nil {
			a.setResult(func() {
				a.errMsg = err.Error()
				a.statusMsg = "Schema load failed"
			})
			return
		}
		var firstTable string
		var firstRes *query.Result
		if len(sc.Tables) > 0 {
			firstTable = sc.Tables[0].Name
			firstRes, _ = query.FetchTablePage(ctx, a.mgr.DB(), query.PageRequest{
				Table: firstTable,
				Limit: a.pageLimit,
			})
		}
		a.setResult(func() {
			a.schema = sc
			a.selectedTable = firstTable
			a.tableRes = firstRes
			a.statusMsg = fmt.Sprintf("Opened %s (%d tables)", a.mgr.Path(), len(sc.Tables))
		})

	case cmdLoadTable:
		res, err := query.FetchTablePage(ctx, a.mgr.DB(), c.pageReq)
		if err != nil {
			a.setResult(func() {
				a.errMsg = err.Error()
			})
			return
		}
		a.setResult(func() {
			a.selectedTable = c.pageReq.Table
			a.tableRes = res
			a.statusMsg = fmt.Sprintf("%s: %d rows (%s)", c.pageReq.Table, res.TotalRows, res.Duration.Round(1000))
		})

	case cmdRunSQL:
		res, err := query.ExecuteSQL(ctx, a.mgr.DB(), c.sqlText)
		if err != nil {
			a.setResult(func() {
				a.errMsg = err.Error()
			})
			return
		}
		// Refresh schema in case DDL ran.
		sc, _ := introspect.Load(ctx, a.mgr.DB())
		a.setResult(func() {
			if sc != nil {
				a.schema = sc
			}
			a.sqlRes = res
			if res.HasRows {
				a.statusMsg = fmt.Sprintf("Query returned %d rows in %s", len(res.Rows), res.Duration.Round(1000))
			} else {
				a.statusMsg = fmt.Sprintf("Statement OK (%d rows affected) in %s", res.RowsAffected, res.Duration.Round(1000))
			}
		})
	}
}

func (a *App) setResult(fn func()) {
	a.mu.Lock()
	a.busy = false
	fn()
	a.mu.Unlock()
	a.window.Invalidate()
}

func (a *App) layout(gtx layout.Context) layout.Dimensions {
	// Fill window background.
	paint.Fill(gtx.Ops, a.th.Colors.Bg)

	// Handle toolbar actions.
	if a.openBtn.Clicked(gtx) {
		a.pageOffset = 0
		a.sendCmd(workerCmd{kind: cmdOpen, path: a.pathEd.Text(), readOnly: a.readOnlyBool.Value})
	}
	if a.refreshBtn.Clicked(gtx) && a.mgr.Path() != "" {
		a.sendCmd(workerCmd{kind: cmdOpen, path: a.mgr.Path(), readOnly: a.readOnlyBool.Value})
	}
	if a.readOnlyBool.Update(gtx) && a.mgr.Path() != "" {
		a.sendCmd(workerCmd{kind: cmdOpen, path: a.mgr.Path(), readOnly: a.readOnlyBool.Value})
	}
	if a.tabDataBtn.Clicked(gtx) {
		a.tab = tabData
	}
	if a.tabSQLBtn.Clicked(gtx) {
		a.tab = tabSQL
	}

	// Snapshot shared state for this frame.
	a.mu.Lock()
	sc := a.schema
	selTable := a.selectedTable
	tableRes := a.tableRes
	sqlRes := a.sqlRes
	statusMsg := a.statusMsg
	errMsg := a.errMsg
	busy := a.busy
	a.mu.Unlock()

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Top Toolbar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, a.th.Colors.Surface, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return fillBg(gtx, a.th.Colors.Bg, func(gtx layout.Context) layout.Dimensions {
								return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th.Theme, &a.pathEd, "Local SQLite file path (e.g. ./demo.db)")
									ed.Color = a.th.Colors.Text
									ed.HintColor = a.th.Colors.TextMuted
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.openBtn, "Open").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.refreshBtn, "Refresh").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							cb := material.CheckBox(a.th.Theme, &a.readOnlyBool, "Read-Only")
							cb.Color = a.th.Colors.Text
							return cb.Layout(gtx)
						}),
					)
				})
			})
		}),
		// Main Body: Sidebar + Workspace
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				// Sidebar
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Dp(unit.Dp(240))
					gtx.Constraints.Max.X = gtx.Dp(unit.Dp(240))
					return fillBg(gtx, a.th.Colors.SurfaceAlt, func(gtx layout.Context) layout.Dimensions {
						return a.layoutSidebar(gtx, sc, selTable)
					})
				}),
				// Workspace
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return a.layoutWorkspace(gtx, selTable, tableRes, sqlRes)
				}),
			)
		}),
		// Status Bar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, a.th.Colors.Surface, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					msg := statusMsg
					col := a.th.Colors.TextMuted
					if busy {
						msg = "Working... " + msg
						col = a.th.Colors.Accent
					}
					if errMsg != "" {
						msg = "Error: " + errMsg
						col = a.th.Colors.ErrorText
					}
					lbl := material.Caption(a.th.Theme, msg)
					lbl.Color = col
					return lbl.Layout(gtx)
				})
			})
		}),
	)
}

func (a *App) layoutSidebar(gtx layout.Context, sc *introspect.Schema, selTable string) layout.Dimensions {
	if sc == nil {
		return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(a.th.Theme, "No database open")
			lbl.Color = a.th.Colors.TextMuted
			return lbl.Layout(gtx)
		})
	}

	if len(a.tableClicks) != len(sc.Tables) {
		a.tableClicks = make([]widget.Clickable, len(sc.Tables))
	}

	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(a.th.Theme, fmt.Sprintf("TABLES (%d)", len(sc.Tables)))
				lbl.Color = a.th.Colors.TextMuted
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, lbl.Layout)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.th.Theme, &a.sidebarList).Layout(gtx, len(sc.Tables), func(gtx layout.Context, i int) layout.Dimensions {
					t := sc.Tables[i]
					if a.tableClicks[i].Clicked(gtx) {
						a.tab = tabData
						a.pageOffset = 0
						a.dataGrid.SortCol = ""
						a.dataGrid.SelectedRow = -1
						a.sendCmd(workerCmd{
							kind: cmdLoadTable,
							pageReq: query.PageRequest{
								Table:  t.Name,
								Filter: a.filterEd.Text(),
								Limit:  a.pageLimit,
								Offset: 0,
							},
						})
					}
					bg := color.NRGBA{}
					if t.Name == selTable {
						bg = a.th.Colors.SelectedBg
					}
					return a.tableClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return fillBg(gtx, bg, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(a.th.Theme, fmt.Sprintf("%s  (%d)", t.Name, t.RowCount))
								lbl.Color = a.th.Colors.Text
								return lbl.Layout(gtx)
							})
						})
					})
				})
			}),
		)
	})
}

func (a *App) layoutWorkspace(gtx layout.Context, selTable string, tableRes, sqlRes *query.Result) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Tab Strip
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, a.th.Colors.HeaderBg, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(material.Button(a.th.Theme, &a.tabDataBtn, "Data Grid").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.tabSQLBtn, "SQL Workbench").Layout),
					)
				})
			})
		}),
		// Active Tab Content
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.tab == tabSQL {
				return a.layoutSQLTab(gtx, sqlRes)
			}
			return a.layoutDataTab(gtx, selTable, tableRes)
		}),
	)
}

func (a *App) layoutDataTab(gtx layout.Context, selTable string, res *query.Result) layout.Dimensions {
	if a.applyFilter.Clicked(gtx) && selTable != "" {
		a.pageOffset = 0
		a.sendCmd(workerCmd{
			kind: cmdLoadTable,
			pageReq: query.PageRequest{
				Table:    selTable,
				Filter:   a.filterEd.Text(),
				SortCol:  a.dataGrid.SortCol,
				SortDesc: a.dataGrid.SortDesc,
				Limit:    a.pageLimit,
				Offset:   0,
			},
		})
	}
	if a.clearFilter.Clicked(gtx) && selTable != "" {
		a.filterEd.SetText("")
		a.pageOffset = 0
		a.sendCmd(workerCmd{
			kind: cmdLoadTable,
			pageReq: query.PageRequest{
				Table:    selTable,
				SortCol:  a.dataGrid.SortCol,
				SortDesc: a.dataGrid.SortDesc,
				Limit:    a.pageLimit,
				Offset:   0,
			},
		})
	}
	if a.prevPageBtn.Clicked(gtx) && selTable != "" && a.pageOffset > 0 {
		a.pageOffset -= int64(a.pageLimit)
		if a.pageOffset < 0 {
			a.pageOffset = 0
		}
		a.sendCmd(workerCmd{
			kind: cmdLoadTable,
			pageReq: query.PageRequest{
				Table:    selTable,
				Filter:   a.filterEd.Text(),
				SortCol:  a.dataGrid.SortCol,
				SortDesc: a.dataGrid.SortDesc,
				Limit:    a.pageLimit,
				Offset:   a.pageOffset,
			},
		})
	}
	if a.nextPageBtn.Clicked(gtx) && selTable != "" && res != nil && a.pageOffset+int64(a.pageLimit) < res.TotalRows {
		a.pageOffset += int64(a.pageLimit)
		a.sendCmd(workerCmd{
			kind: cmdLoadTable,
			pageReq: query.PageRequest{
				Table:    selTable,
				Filter:   a.filterEd.Text(),
				SortCol:  a.dataGrid.SortCol,
				SortDesc: a.dataGrid.SortDesc,
				Limit:    a.pageLimit,
				Offset:   a.pageOffset,
			},
		})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Filter + Pagination Bar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return fillBg(gtx, a.th.Colors.SurfaceAlt, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return fillBg(gtx, a.th.Colors.Bg, func(gtx layout.Context) layout.Dimensions {
								return layout.UniformInset(unit.Dp(5)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th.Theme, &a.filterEd, "WHERE filter (e.g. id > 10 AND status = 'active')")
									ed.Color = a.th.Colors.Text
									ed.HintColor = a.th.Colors.TextMuted
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.applyFilter, "Filter").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.clearFilter, "Clear").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.prevPageBtn, "Prev").Layout),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(material.Button(a.th.Theme, &a.nextPageBtn, "Next").Layout),
					)
				})
			})
		}),
		// Virtualized Data Grid
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			dims, sortEvt := a.dataGrid.Layout(gtx, a.th, res)
			if sortEvt != nil && selTable != "" {
				a.pageOffset = 0
				a.sendCmd(workerCmd{
					kind: cmdLoadTable,
					pageReq: query.PageRequest{
						Table:    selTable,
						Filter:   a.filterEd.Text(),
						SortCol:  sortEvt.Column,
						SortDesc: sortEvt.Desc,
						Limit:    a.pageLimit,
						Offset:   0,
					},
				})
			}
			return dims
		}),
	)
}

func (a *App) layoutSQLTab(gtx layout.Context, res *query.Result) layout.Dimensions {
	if a.runBtn.Clicked(gtx) {
		a.sendCmd(workerCmd{kind: cmdRunSQL, sqlText: a.sqlEd.Text()})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// SQL Editor Area
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(180))
			gtx.Constraints.Max.Y = gtx.Dp(unit.Dp(220))
			return fillBg(gtx, a.th.Colors.SurfaceAlt, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return fillBg(gtx, a.th.Colors.Bg, func(gtx layout.Context) layout.Dimensions {
								return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									ed := material.Editor(a.th.Theme, &a.sqlEd, "Write SQL query...")
									ed.Color = a.th.Colors.Text
									ed.HintColor = a.th.Colors.TextMuted
									return ed.Layout(gtx)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Rigid(material.Button(a.th.Theme, &a.runBtn, "Run SQL").Layout),
							)
						}),
					)
				})
			})
		}),
		// Results Grid
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			dims, _ := a.sqlGrid.Layout(gtx, a.th, res)
			return dims
		}),
	)
}

func fillBg(gtx layout.Context, col color.NRGBA, w layout.Widget) layout.Dimensions {
	if col.A == 0 {
		return w(gtx)
	}
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()

	r := image.Rectangle{Max: dims.Size}
	stack := clip.Rect(r).Push(gtx.Ops)
	paint.Fill(gtx.Ops, col)
	stack.Pop()

	call.Add(gtx.Ops)
	return dims
}
