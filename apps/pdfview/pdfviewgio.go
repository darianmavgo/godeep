package pdfview

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// GioOptions wires the PDF Viewer GioApp to VFS reading and window lifecycle.
type GioOptions struct {
	ReadFile func(path string) ([]byte, error)
	Close    func()
}

// GioApp is a dark-themed Gio desktop PDF viewer with page navigation,
// zoom controls, text search, and a paper-card page view.
type GioApp struct {
	th   *material.Theme
	opts GioOptions

	path    string
	doc     *Document
	pageIdx int // 0-based
	zoomPct int // 50..200, default 100
	errText string
	status  string

	searchEd    widget.Editor
	searchQuery string

	prevBtn    widget.Clickable
	nextBtn    widget.Clickable
	zoomOutBtn widget.Clickable
	zoomInBtn  widget.Clickable
	findBtn    widget.Clickable
	pageList   widget.List
}

// NewGioApp creates a Gio PDF viewer window, optionally opening filePath.
func NewGioApp(th *material.Theme, opts GioOptions, filePath string) *GioApp {
	a := &GioApp{
		th:      th,
		opts:    opts,
		zoomPct: 100,
	}
	a.searchEd.SingleLine = true
	a.searchEd.Submit = true
	a.pageList.Axis = layout.Vertical
	if strings.TrimSpace(filePath) != "" {
		_ = a.Open(filePath)
	}
	return a
}

// Open loads and parses a PDF from filePath using opts.ReadFile.
func (a *GioApp) Open(filePath string) error {
	a.path = filePath
	if a.opts.ReadFile == nil {
		a.errText = "no file reader configured"
		return fmt.Errorf("%s", a.errText)
	}
	data, err := a.opts.ReadFile(filePath)
	if err != nil {
		a.errText = err.Error()
		return err
	}
	return a.LoadBytes(filePath, data)
}

// LoadBytes parses PDF bytes directly into the viewer.
func (a *GioApp) LoadBytes(name string, data []byte) error {
	a.path = name
	doc, err := Parse(data)
	if err != nil {
		a.doc = nil
		a.errText = err.Error()
		return err
	}
	a.doc = doc
	a.pageIdx = 0
	a.errText = ""
	a.status = fmt.Sprintf("loaded %d page(s)", len(doc.Pages))
	return nil
}

// Document returns the loaded PDF Document, or nil.
func (a *GioApp) Document() *Document { return a.doc }

// ErrText returns the last load/parse error message, if any.
func (a *GioApp) ErrText() string { return a.errText }

// Page returns the 1-based current page number (0 if no document is loaded).
func (a *GioApp) Page() int {
	if a.doc == nil || len(a.doc.Pages) == 0 {
		return 0
	}
	return a.pageIdx + 1
}

// PageCount returns the total number of pages in the loaded document.
func (a *GioApp) PageCount() int {
	if a.doc == nil {
		return 0
	}
	return len(a.doc.Pages)
}

// GotoPage jumps to the 1-based page number n (clamped to valid range).
func (a *GioApp) GotoPage(n int) {
	if a.doc == nil || len(a.doc.Pages) == 0 {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > len(a.doc.Pages) {
		n = len(a.doc.Pages)
	}
	a.pageIdx = n - 1
	a.pageList.Position = layout.Position{}
}

// NextPage advances to the next page if not already on the last page.
func (a *GioApp) NextPage() {
	if a.doc != nil && a.pageIdx+1 < len(a.doc.Pages) {
		a.pageIdx++
		a.pageList.Position = layout.Position{}
	}
}

// PrevPage moves to the previous page if not already on the first page.
func (a *GioApp) PrevPage() {
	if a.doc != nil && a.pageIdx > 0 {
		a.pageIdx--
		a.pageList.Position = layout.Position{}
	}
}

// Zoom returns the current zoom percentage (50..200).
func (a *GioApp) Zoom() int { return a.zoomPct }

// ZoomIn increases zoom by 15% up to 200%.
func (a *GioApp) ZoomIn() {
	a.zoomPct += 15
	if a.zoomPct > 200 {
		a.zoomPct = 200
	}
}

// ZoomOut decreases zoom by 15% down to 50%.
func (a *GioApp) ZoomOut() {
	a.zoomPct -= 15
	if a.zoomPct < 50 {
		a.zoomPct = 50
	}
}

// SetSearch sets the search query string.
func (a *GioApp) SetSearch(q string) {
	a.searchQuery = q
	if a.searchEd.Text() != q {
		a.searchEd.SetText(q)
	}
}

// SearchNext jumps to the next page (wrapping around) containing searchQuery.
func (a *GioApp) SearchNext() bool {
	q := strings.ToLower(strings.TrimSpace(a.searchQuery))
	if q == "" || a.doc == nil || len(a.doc.Pages) == 0 {
		return false
	}
	n := len(a.doc.Pages)
	for offset := 1; offset <= n; offset++ {
		idx := (a.pageIdx + offset) % n
		if strings.Contains(strings.ToLower(a.doc.Pages[idx].Text), q) {
			a.pageIdx = idx
			a.pageList.Position = layout.Position{}
			a.status = fmt.Sprintf("match on page %d", idx+1)
			return true
		}
	}
	a.status = fmt.Sprintf("no match for %q", a.searchQuery)
	return false
}

// Layout draws one frame of the PDF viewer window.
func (a *GioApp) Layout(gtx layout.Context) layout.Dimensions {
	if a.handleKeys(gtx) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	// Drain search editor events.
	for {
		ev, ok := a.searchEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			a.searchQuery = a.searchEd.Text()
			a.SearchNext()
		}
	}
	if q := a.searchEd.Text(); q != a.searchQuery {
		a.searchQuery = q
	}

	if a.prevBtn.Clicked(gtx) {
		a.PrevPage()
	}
	if a.nextBtn.Clicked(gtx) {
		a.NextPage()
	}
	if a.zoomOutBtn.Clicked(gtx) {
		a.ZoomOut()
	}
	if a.zoomInBtn.Clicked(gtx) {
		a.ZoomIn()
	}
	if a.findBtn.Clicked(gtx) {
		a.SearchNext()
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutToolbar(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return pdfHrule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.layoutPageView(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return pdfHrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutStatusBar(gtx, look)
		}),
	)
}

func (a *GioApp) handleKeys(gtx layout.Context) (closed bool) {
	event.Op(gtx.Ops, a)
	filters := []event.Filter{
		key.Filter{Name: key.NameLeftArrow},
		key.Filter{Name: key.NameRightArrow},
		key.Filter{Name: key.NamePageUp},
		key.Filter{Name: key.NamePageDown},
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
		case key.NameLeftArrow, key.NamePageUp:
			a.PrevPage()
		case key.NameRightArrow, key.NamePageDown:
			a.NextPage()
		case "W":
			if (ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl)) && a.opts.Close != nil {
				a.opts.Close()
				return true
			}
		}
	}
	return false
}

func (a *GioApp) layoutToolbar(gtx layout.Context, look style.Look) layout.Dimensions {
	pageLabel := "Page 0 / 0"
	if a.PageCount() > 0 {
		pageLabel = fmt.Sprintf("Page %d / %d", a.Page(), a.PageCount())
	}
	zoomLabel := fmt.Sprintf("%d%%", a.zoomPct)

	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Button(a.th, &a.prevBtn, "Prev")),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(panel.Line(a.th, 12, pageLabel, look.Text)),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(panel.Button(a.th, &a.nextBtn, "Next")),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(panel.Button(a.th, &a.zoomOutBtn, "-")),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Line(a.th, 12, zoomLabel, look.Muted)),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(panel.Button(a.th, &a.zoomInBtn, "+")),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				ed := material.Editor(a.th, &a.searchEd, "Search document…")
				ed.TextSize = unit.Sp(12)
				ed.Color = look.Text
				ed.HintColor = look.Muted
				return ed.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(panel.Button(a.th, &a.findBtn, "Find")),
		)
	})
}

func (a *GioApp) layoutPageView(gtx layout.Context, look style.Look) layout.Dimensions {
	if a.errText != "" {
		return layout.Center.Layout(gtx, panel.Line(a.th, 13, "PDF error: "+a.errText, style.Bad))
	}
	if a.doc == nil || len(a.doc.Pages) == 0 {
		return layout.Center.Layout(gtx, panel.Line(a.th, 13, "No PDF loaded", look.Muted))
	}

	pg := a.doc.Pages[a.pageIdx]
	lines := pg.Lines
	if len(lines) == 0 {
		lines = []string{"(empty page or non-text graphics)"}
	}
	fontSize := unit.Sp(13 * float32(a.zoomPct) / 100.0)
	q := strings.ToLower(strings.TrimSpace(a.searchQuery))

	return layout.Inset{Top: 14, Bottom: 14, Left: 20, Right: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// Paper-card surface centered inside the dark viewport.
		paint.FillShape(gtx.Ops, look.Side, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, gtx.Dp(8)).Op(gtx.Ops))
		return layout.Inset{Top: 18, Bottom: 18, Left: 22, Right: 22}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return material.List(a.th, &a.pageList).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
				line := lines[i]
				col := look.Text
				weight := font.Normal
				if q != "" && strings.Contains(strings.ToLower(line), q) {
					col = look.Accent
					weight = font.Bold
				}
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, fontSize, line)
					l.Color = col
					l.Font.Weight = weight
					return l.Layout(gtx)
				})
			})
		})
	})
}

func (a *GioApp) layoutStatusBar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	title := a.path
	if a.doc != nil && a.doc.Title != "" {
		title = a.doc.Title
	}
	if title == "" {
		title = "pdfview"
	}

	meta := ""
	if a.doc != nil && len(a.doc.Pages) > 0 {
		pg := a.doc.Pages[a.pageIdx]
		meta = fmt.Sprintf("PDF %s · %.0f×%.0f pt", a.doc.Version, pg.Width, pg.Height)
	}

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Line(a.th, 11, title, look.Text)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.status == "" {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
				}
				return layout.Inset{Left: 10}.Layout(gtx, panel.Line(a.th, 11, "· "+a.status, style.Good))
			}),
			layout.Rigid(panel.Line(a.th, 11, meta, look.Muted)),
		)
	})
}

func pdfHrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
