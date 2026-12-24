package gomiumgio

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	weblayout "godeep/pkg/web/layout"
)

type findMatch struct {
	x, y, w, h float64
}

type findState struct {
	open     bool
	input    widget.Editor
	prevBtn  widget.Clickable
	nextBtn  widget.Clickable
	closeBtn widget.Clickable

	query   string
	matches []findMatch
	cur     int
	boxRef  *weblayout.Box
}

func (f *findState) init() {
	f.input.SingleLine = true
	f.input.Submit = true
}

func (f *findState) reset() {
	f.matches = nil
	f.cur = 0
	f.boxRef = nil
}

// OpenFind opens the in-page Find bar and focuses its query input.
func (w *Tab) OpenFind(gtx layout.Context) {
	w.find.open = true
	gtx.Execute(key.FocusCmd{Tag: &w.find.input})
	w.find.input.SetCaret(w.find.input.Len(), 0)
	w.updateFindMatches(false)
}

// CloseFind closes the in-page Find bar and clears match highlights.
func (w *Tab) CloseFind() {
	w.find.open = false
	w.find.reset()
}

// FindInWeb searches the active web page's layout tree for query (case-insensitive)
// and scrolls to the first match if found. It returns the total match count.
func (w *Tab) FindInWeb(query string) int {
	w.find.open = true
	w.find.input.SetText(query)
	w.find.query = query
	w.find.boxRef = nil
	w.updateFindMatches(true)
	return len(w.find.matches)
}

// FindStep advances the active find match by delta (+1 for next, -1 for previous)
// and scrolls the match into view.
func (w *Tab) FindStep(delta int) {
	n := len(w.find.matches)
	if n == 0 {
		return
	}
	w.find.cur = (w.find.cur + delta%n + n) % n
	w.scrollToFindMatch()
}

func (w *Tab) updateFindMatches(scrollToFirst bool) {
	if w.web.away != nil {
		if w.find.input.Text() != w.find.query {
			w.find.boxRef = nil // look when the page is back
		}
		return
	}
	q := w.find.input.Text()
	box := w.web.box
	if box == nil && w.web.page != nil {
		box = w.EnsureWebLayout(w.web.viewW, w.web.viewH)
	}
	if q == w.find.query && box == w.find.boxRef {
		return
	}
	w.find.query = q
	w.find.boxRef = box
	w.find.matches = collectFindMatches(box, q)
	if len(w.find.matches) == 0 {
		w.find.cur = 0
		return
	}
	if w.find.cur >= len(w.find.matches) {
		w.find.cur = 0
	}
	if scrollToFirst {
		w.scrollToFindMatch()
	}
}

func (w *Tab) scrollToFindMatch() {
	if w.find.cur < 0 || w.find.cur >= len(w.find.matches) || !w.web.has() {
		return
	}
	m := w.find.matches[w.find.cur]
	vh := w.web.viewH
	if vh <= 0 {
		vh = 600
	}
	// Only scroll if the match is outside the middle 80% of the viewport.
	if m.y < w.web.scrollY+vh*0.1 || m.y+m.h > w.web.scrollY+vh*0.9 {
		targetY := math.Max(0, m.y-vh*0.35)
		w.scrollWebBy(targetY - w.web.scrollY)
	}
}

func collectFindMatches(root *weblayout.Box, query string) []findMatch {
	q := strings.ToLower(strings.TrimSpace(query))
	if root == nil || q == "" {
		return nil
	}
	var out []findMatch
	var walk func(b *weblayout.Box)
	walk = func(b *weblayout.Box) {
		if b == nil {
			return
		}
		if b.Style != nil && (b.Style.Visibility == "hidden" || b.Style.Visibility == "collapse" || b.Style.Opacity <= 0) {
			return
		}
		for _, line := range b.Lines {
			for _, run := range line.Runs {
				if run.Text == "" {
					continue
				}
				lower := strings.ToLower(run.Text)
				start := 0
				for {
					idx := strings.Index(lower[start:], q)
					if idx < 0 {
						break
					}
					at := start + idx
					end := at + len(q)
					if end > len(run.Text) {
						end = len(run.Text)
					}
					mx := run.X
					mw := run.W
					if run.Face != nil {
						if at > 0 {
							mx += run.Face.Measure(run.Text[:at])
						}
						mw = run.Face.Measure(run.Text[at:end])
					} else if len(run.Text) > 0 {
						mx += run.W * float64(at) / float64(len(run.Text))
						mw = run.W * float64(end-at) / float64(len(run.Text))
					}
					if mw < 4 {
						mw = 4
					}
					mh := line.H
					if mh <= 0 {
						mh = 16
					}
					out = append(out, findMatch{x: mx, y: line.Y, w: mw, h: mh})
					start = at + len(q)
					if start >= len(lower) {
						break
					}
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

func (w *Tab) findBar(gtx layout.Context) layout.Dimensions {
	if !w.find.open {
		return layout.Dimensions{}
	}
	// Handle Prev/Next/Close clicks and Shift+Enter / Enter / Escape in the find input.
	if w.find.prevBtn.Clicked(gtx) {
		w.FindStep(-1)
	}
	if w.find.nextBtn.Clicked(gtx) {
		w.FindStep(1)
	}
	if w.find.closeBtn.Clicked(gtx) {
		w.CloseFind()
		gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		return layout.Dimensions{}
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &w.find.input, Name: key.NameReturn, Required: key.ModShift},
			key.Filter{Focus: &w.find.input, Name: key.NameEnter, Required: key.ModShift},
			key.Filter{Focus: &w.find.input, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			if e.Name == key.NameEscape {
				w.CloseFind()
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
				return layout.Dimensions{}
			}
			w.FindStep(-1)
		}
	}
	for {
		ev, ok := w.find.input.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			w.updateFindMatches(true)
		case widget.SubmitEvent:
			w.updateFindMatches(false)
			w.FindStep(1)
		}
	}
	// Re-sync matches if layout changed while find bar is open.
	if w.web.box != w.find.boxRef {
		w.updateFindMatches(w.find.input.Text() != w.find.query)
	}

	h := gtx.Dp(unit.Dp(34))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	gtx.Constraints = layout.Exact(sz)
	fill(gtx, w.pal.head, sz)
	hline(gtx, w.pal.rule, h-1, sz.X)
	layout.Inset{Left: 10, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, "Find", sans, 12, w.pal.dim, font.Medium)
			}),
			layout.Rigid(gap(8)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				fw := min(gtx.Dp(260), max(gtx.Dp(120), gtx.Constraints.Max.X-gtx.Dp(200)))
				fsz := image.Pt(fw, gtx.Dp(24))
				border := w.pal.rule
				if gtx.Focused(&w.find.input) {
					border = w.pal.accent
				}
				w.rounded(gtx, fsz, border)
				inner := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
				w.rounded(gtx, fsz.Sub(image.Pt(2, 2)), w.pal.page)
				inner.Pop()
				gtx.Constraints = layout.Exact(fsz)
				return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = 0
						e := material.Editor(w.th, &w.find.input, "Find in page…")
						e.Font, e.TextSize = mono, 12
						e.Color, e.HintColor, e.SelectionColor = w.pal.ink, w.pal.dim, withAlpha(w.pal.accent, 0x60)
						return e.Layout(gtx)
					})
				})
			}),
			layout.Rigid(gap(8)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := "0 / 0"
				if len(w.find.matches) > 0 {
					label = fmt.Sprintf("%d / %d", w.find.cur+1, len(w.find.matches))
				}
				return w.text(gtx, label, mono, 11.5, w.pal.dim, font.Normal)
			}),
			layout.Rigid(gap(8)),
			layout.Rigid(w.smallBtn(&w.find.prevBtn, "↑", len(w.find.matches) > 0)),
			layout.Rigid(gap(2)),
			layout.Rigid(w.smallBtn(&w.find.nextBtn, "↓", len(w.find.matches) > 0)),
			layout.Rigid(gap(4)),
			layout.Rigid(w.smallBtn(&w.find.closeBtn, "×", true)),
		)
	})
	return layout.Dimensions{Size: sz}
}

func (w *Tab) smallBtn(c *widget.Clickable, glyph string, enabled bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Dp(24), gtx.Dp(24))
			if enabled && c.Hovered() {
				w.rounded(gtx, sz, w.pal.rule)
			}
			gtx.Constraints = layout.Exact(sz)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				col := w.pal.ink
				if !enabled {
					col = withAlpha(w.pal.dim, 0x55)
				}
				return w.text(gtx, glyph, sans, 13, col, font.Normal)
			})
		})
	}
}

func (w *Tab) paintFindHighlights(gtx layout.Context, size image.Point, scale float64) {
	if !w.find.open || len(w.find.matches) == 0 {
		return
	}
	scrollY := w.web.scrollY
	for i, m := range w.find.matches {
		y0 := int(math.Floor((m.y - scrollY) * scale))
		y1 := int(math.Ceil((m.y + m.h - scrollY) * scale))
		if y1 < 0 || y0 > size.Y {
			continue
		}
		x0 := int(math.Floor(m.x * scale))
		x1 := int(math.Ceil((m.x + m.w) * scale))
		if x1 <= x0 {
			x1 = x0 + 2
		}
		r := image.Rect(x0, y0, x1, y1).Intersect(image.Rectangle{Max: size})
		if r.Empty() {
			continue
		}
		col := color.NRGBA{R: 0xff, G: 0xd5, B: 0x4f, A: 0x78}
		if i == w.find.cur {
			col = color.NRGBA{R: 0xff, G: 0x98, B: 0x00, A: 0xb8}
		}
		st := clip.Rect(r).Push(gtx.Ops)
		paint.ColorOp{Color: col}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		st.Pop()
	}
}
