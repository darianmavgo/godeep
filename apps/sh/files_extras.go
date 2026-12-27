package sh

import (
	"fmt"
	"image"
	"path"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/panel"
)

const (
	filesViewList = 0
	filesViewGrid = 1
	filesViewCols = 2
)

type fileTab struct {
	at   string
	back []string
	sel  map[string]bool
	cur  int
}

type pathCrumb struct {
	label string
	path  string
}

// pathBreadcrumbs turns a Files path ("/", "trash:", or "/Volumes/X/a/b")
// into clickable breadcrumb segments.
func pathBreadcrumbs(at string) []pathCrumb {
	switch at {
	case "", "/":
		return []pathCrumb{{label: "Volumes", path: "/"}}
	case inTrash:
		return []pathCrumb{{label: "Trash", path: inTrash}}
	}
	out := []pathCrumb{{label: "Volumes", path: "/"}}
	trimmed := strings.TrimPrefix(at, "/Volumes/")
	if trimmed == at {
		trimmed = strings.TrimPrefix(at, "/")
		if trimmed == "" {
			return out
		}
		cur := ""
		for _, part := range strings.Split(trimmed, "/") {
			if part == "" {
				continue
			}
			cur += "/" + part
			out = append(out, pathCrumb{label: part, path: cur})
		}
		return out
	}
	cur := "/Volumes"
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" {
			continue
		}
		cur += "/" + part
		out = append(out, pathCrumb{label: part, path: cur})
	}
	return out
}

func formatFilesStatus(total, selected int, selectedBytes int64) string {
	itemWord := "items"
	if total == 1 {
		itemWord = "item"
	}
	if selected <= 0 {
		return fmt.Sprintf("%d %s", total, itemWord)
	}
	if selectedBytes > 0 {
		return fmt.Sprintf("%d of %d selected · %s", selected, total, size(selectedBytes))
	}
	return fmt.Sprintf("%d of %d selected", selected, total)
}

func isMediaFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".mov", ".webm", ".mkv", ".mp3", ".wav", ".flac", ".aac", ".ogg":
		return true
	}
	return false
}

func isSQLiteFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

func (a *filesApp) ensureTabs() {
	if len(a.tabs) == 0 {
		a.tabs = []fileTab{{at: a.at, back: append([]string(nil), a.back...), sel: copySel(a.sel), cur: a.cur}}
		a.tabIdx = 0
	}
}

func copySel(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		if v {
			out[k] = true
		}
	}
	return out
}

func (a *filesApp) saveTab() {
	a.ensureTabs()
	a.tabs[a.tabIdx] = fileTab{
		at:   a.at,
		back: append([]string(nil), a.back...),
		sel:  copySel(a.sel),
		cur:  a.cur,
	}
}

func (a *filesApp) newTab() {
	a.saveTab()
	a.tabs = append(a.tabs, fileTab{at: a.at, sel: map[string]bool{}})
	a.tabIdx = len(a.tabs) - 1
	a.back = nil
	a.sel = map[string]bool{}
	a.cur = 0
	a.peek = ""
	a.reload()
}

func (a *filesApp) switchTab(i int) {
	if i < 0 || i >= len(a.tabs) || i == a.tabIdx {
		return
	}
	a.saveTab()
	a.tabIdx = i
	t := a.tabs[i]
	a.at = t.at
	a.back = append([]string(nil), t.back...)
	a.sel = copySel(t.sel)
	a.cur = t.cur
	a.peek = ""
	a.reload()
}

func (a *filesApp) closeTab() bool {
	if len(a.tabs) <= 1 {
		return false
	}
	a.tabs = append(a.tabs[:a.tabIdx], a.tabs[a.tabIdx+1:]...)
	if a.tabIdx >= len(a.tabs) {
		a.tabIdx = len(a.tabs) - 1
	}
	t := a.tabs[a.tabIdx]
	a.at = t.at
	a.back = append([]string(nil), t.back...)
	a.sel = copySel(t.sel)
	a.cur = t.cur
	a.peek = ""
	a.reload()
	return true
}

func (a *filesApp) tabStrip(gtx layout.Context) layout.Dimensions {
	if len(a.tabs) <= 1 {
		return layout.Dimensions{}
	}
	if len(a.tabClicks) < len(a.tabs) {
		a.tabClicks = append(a.tabClicks, make([]widget.Clickable, len(a.tabs)-len(a.tabClicks))...)
	}
	for i := range a.tabs {
		if a.tabClicks[i].Clicked(gtx) {
			a.switchTab(i)
		}
	}
	if a.tabAddB.Clicked(gtx) {
		a.newTab()
	}
	if a.tabCloseB.Clicked(gtx) {
		a.closeTab()
	}
	return layout.Inset{Left: fPad, Right: fPad, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		ch := make([]layout.FlexChild, 0, len(a.tabs)+3)
		for i, t := range a.tabs {
			btn := panel.Button(a.th, &a.tabClicks[i], placeName(t.at))
			if i == a.tabIdx {
				btn = panel.Primary(a.th, &a.tabClicks[i], placeName(t.at))
			}
			ch = append(ch, layout.Flexed(1, btn), layout.Rigid(layout.Spacer{Width: 4}.Layout))
		}
		ch = append(ch,
			layout.Rigid(panel.Button(a.th, &a.tabAddB, "+")),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Button(a.th, &a.tabCloseB, "×")),
		)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
	})
}

func (a *filesApp) gotoBar(gtx layout.Context) layout.Dimensions {
	if !a.gotoOn {
		return layout.Dimensions{}
	}
	if a.gotoFocus {
		a.gotoFocus = false
		gtx.Execute(key.FocusCmd{Tag: &a.gotoEd})
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &a.gotoEd, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			a.gotoOn = false
			return layout.Dimensions{}
		}
	}
	for {
		ev, ok := a.gotoEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			target := strings.TrimSpace(a.gotoEd.Text())
			a.gotoOn = false
			if target != "" {
				a.goTo(target)
			}
			return layout.Dimensions{}
		}
	}
	return layout.Inset{Left: fPad, Right: fPad, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return panel.Field(gtx, a.th, &a.gotoEd, "Go to folder (e.g. /Volumes/GODEEPDATA)…")
	})
}

func (a *filesApp) pathBar(gtx layout.Context) layout.Dimensions {
	crumbs := pathBreadcrumbs(a.at)
	if len(a.crumbClicks) < len(crumbs) {
		a.crumbClicks = append(a.crumbClicks, make([]widget.Clickable, len(crumbs)-len(a.crumbClicks))...)
	}
	for i, c := range crumbs {
		if a.crumbClicks[i].Clicked(gtx) {
			a.goTo(c.path)
			break
		}
	}
	var selBytes int64
	selCount := 0
	for _, r := range a.rows {
		if a.sel[r.name] {
			selCount++
			if !r.dir {
				selBytes += r.size
			}
		}
	}
	l := panel.Look(a.th)
	return layout.Inset{Left: fPad, Right: fPad, Top: 4, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		ch := make([]layout.FlexChild, 0, len(crumbs)*2+1)
		for i, c := range crumbs {
			if i > 0 {
				ch = append(ch, layout.Rigid(panel.Line(a.th, 11, " › ", l.Muted)))
			}
			col := l.Muted
			if i == len(crumbs)-1 {
				col = l.Text
			}
			lbl := c.label
			b := &a.crumbClicks[i]
			ch = append(ch, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, panel.Line(a.th, 11, lbl, col))
			}))
		}
		ch = append(ch,
			layout.Flexed(1, layout.Spacer{}.Layout),
			layout.Rigid(panel.Line(a.th, 11, formatFilesStatus(len(a.rows), selCount, selBytes), l.Muted)),
		)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
	})
}

func (a *filesApp) infoPane(gtx layout.Context) layout.Dimensions {
	if !a.infoOn {
		return layout.Dimensions{}
	}
	if a.infoCloseB.Clicked(gtx) {
		a.infoOn = false
		return layout.Dimensions{}
	}
	l := panel.Look(a.th)
	var chosen *fileRow
	if rows := a.chosen(); len(rows) > 0 {
		chosen = &rows[0]
	}
	w := min(gtx.Dp(240), gtx.Constraints.Max.X/3)
	return layout.Inset{Right: fPad, Bottom: fPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
		return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
			rows := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, panel.Line(a.th, 13, "Get Info", l.Text)),
						layout.Rigid(panel.Button(a.th, &a.infoCloseB, "×")),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
			}
			addKV := func(k, v string) {
				rows = append(rows,
					layout.Rigid(panel.Line(a.th, 10, k, l.Muted)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(a.th, 12, v)
						lbl.MaxLines = 3
						return layout.Inset{Bottom: 6}.Layout(gtx, lbl.Layout)
					}),
				)
			}
			if chosen == nil {
				addKV("LOCATION", a.at)
				addKV("ITEMS", fmt.Sprint(len(a.rows)))
			} else {
				kind := "File"
				if chosen.dir {
					kind = "Folder"
				} else if isPicture(chosen.name) {
					kind = "Image"
				} else if isMediaFile(chosen.name) {
					kind = "Media"
				} else if isSQLiteFile(chosen.name) {
					kind = "SQLite Database"
				}
				addKV("NAME", chosen.name)
				addKV("KIND", kind)
				addKV("WHERE", a.full(chosen.name))
				if !chosen.dir {
					addKV("SIZE", fmt.Sprintf("%s (%d bytes)", size(chosen.size), chosen.size))
				}
				if !chosen.mod.IsZero() && chosen.mod.Unix() != 0 {
					addKV("MODIFIED", chosen.mod.In(deskZone()).Format("2 Jan 2006 15:04"))
				}
				if a.peek == chosen.name && a.peekSize.X > 0 {
					addKV("DIMENSIONS", fmt.Sprintf("%d × %d px", a.peekSize.X, a.peekSize.Y))
				}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		})
	})
}

func (a *filesApp) gridBody(gtx layout.Context) layout.Dimensions {
	sz := gtx.Constraints.Max
	if len(a.gridClicks) < len(a.rows) {
		a.gridClicks = append(a.gridClicks, make([]widget.Clickable, len(a.rows)-len(a.gridClicks))...)
	}
	tileW := max(gtx.Dp(116), 96)
	cols := max(1, (sz.X-gtx.Dp(16))/tileW)
	rowCount := (len(a.rows) + cols - 1) / cols
	a.gridList.Axis = layout.Vertical
	l := panel.Look(a.th)
	if len(a.rows) == 0 && a.note == "" {
		text := "Empty folder"
		if a.at == inTrash {
			text = "The trash is empty"
		}
		return layout.Center.Layout(gtx, panel.Line(a.th, 14, text, l.Muted))
	}
	for i := range a.rows {
		if a.gridClicks[i].Clicked(gtx) {
			name := a.rows[i].name
			already := a.sel[name] && len(a.sel) == 1
			a.sel = map[string]bool{name: true}
			a.cur = i
			if already {
				a.open()
			}
		}
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.gridList).Layout(gtx, rowCount, func(gtx layout.Context, ri int) layout.Dimensions {
			ch := make([]layout.FlexChild, cols)
			for ci := range cols {
				idx := ri*cols + ci
				if idx >= len(a.rows) {
					ch[ci] = layout.Flexed(1, layout.Spacer{}.Layout)
					continue
				}
				r := a.rows[idx]
				cb := &a.gridClicks[idx]
				sel := a.sel[r.name]
				ch[ci] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(4).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return cb.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							edge := l.Edge
							if sel {
								edge = l.Accent
							}
							return panel.Frame(gtx, a.th, edge, 8, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(a.icon(false, r.dir, a.at == "/")),
									layout.Rigid(layout.Spacer{Height: 6}.Layout),
									layout.Rigid(panel.Line(a.th, 12, r.name, l.Text)),
								)
							})
						})
					})
				})
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, ch...)
		})
	})
}

func (a *filesApp) colsBody(gtx layout.Context) layout.Dimensions {
	l := panel.Look(a.th)
	parent := path.Dir(a.at)
	a.parentList.Axis = layout.Vertical
	crumbs := pathBreadcrumbs(a.at)
	if len(a.parentClicks) < len(crumbs) {
		a.parentClicks = append(a.parentClicks, make([]widget.Clickable, len(crumbs)-len(a.parentClicks))...)
	}
	for i, c := range crumbs {
		if a.parentClicks[i].Clicked(gtx) {
			a.goTo(c.path)
			break
		}
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		// Left column: hierarchy ancestors + quick parent action
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := min(gtx.Dp(180), gtx.Constraints.Max.X/3)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
			defer gioclip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Push(gtx.Ops).Pop()
			paint.Fill(gtx.Ops, l.Side)
			return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				ch := []layout.FlexChild{
					layout.Rigid(panel.Line(a.th, 10, "PATH", l.Muted)),
					layout.Rigid(layout.Spacer{Height: 4}.Layout),
				}
				for i, c := range crumbs {
					btn := &a.parentClicks[i]
					lbl := c.label
					active := c.path == a.at
					ch = append(ch, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return panel.Row(gtx, a.th, btn, active, panel.Line(a.th, 12, lbl, l.Text))
					}))
				}
				if a.at != "/" && a.at != inTrash {
					ch = append(ch, layout.Rigid(layout.Spacer{Height: 8}.Layout))
					ch = append(ch, layout.Rigid(panel.Line(a.th, 10, "PARENT: "+placeName(parent), l.Muted)))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		}),
		// Right column: current folder list
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			list := material.List(a.th, &a.list)
			list.AnchorStrategy = material.Overlay
			return list.Layout(gtx, len(a.rows), a.row)
		}),
	)
}
