package gomiumgio

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"godeep/pkg/settings"
)

const maxAutocompleteItems = 6

// The sizes of a suggestion's two lines.
const (
	suggestionTitle   = unit.Sp(12)
	suggestionAddress = unit.Sp(10.5)
)

type suggestionKind int

const (
	suggestBookmark suggestionKind = iota
	suggestHistory
)

type urlSuggestion struct {
	Kind  suggestionKind
	Title string
	URL   string
}

type autocompleteState struct {
	open     bool
	query    string
	items    []urlSuggestion
	selected int // -1 when nothing is highlighted via keyboard
	hovered  int // last row under the pointer, -1 when none
	clicks   [maxAutocompleteItems]widget.Clickable
	anchorX  int
	anchorW  int
}

func (a *autocompleteState) init() {
	a.selected = -1
	a.hovered = -1
}

func (a *autocompleteState) dismiss() {
	a.open = false
	a.items = nil
	a.selected = -1
	a.hovered = -1
}

// filterSuggestions returns up to limit deduplicated suggestions from bookmarks
// and history matching query (case-insensitive substring match against title or
// URL). Bookmarks rank ahead of history, and prefix matches rank ahead of
// mid-string matches.
func filterSuggestions(query string, bookmarks []settings.WebBookmark, history []settings.WebHistoryEntry, limit int) []urlSuggestion {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 {
		return nil
	}
	seen := map[string]bool{}
	var prefixBM, prefixHist, subBM, subHist []urlSuggestion

	matchRank := func(rawURL, title string) int {
		lu := strings.ToLower(rawURL)
		lt := strings.ToLower(title)
		// Strip scheme and leading www. for cleaner prefix matching.
		hostPath := strings.TrimPrefix(strings.TrimPrefix(lu, "https://"), "http://")
		hostPath = strings.TrimPrefix(hostPath, "www.")
		if strings.HasPrefix(lu, q) || strings.HasPrefix(hostPath, q) || strings.HasPrefix(lt, q) {
			return 2
		}
		if strings.Contains(lu, q) || strings.Contains(lt, q) {
			return 1
		}
		return 0
	}

	for _, b := range bookmarks {
		if seen[b.URL] {
			continue
		}
		r := matchRank(b.URL, b.Title)
		if r == 0 {
			continue
		}
		seen[b.URL] = true
		s := urlSuggestion{Kind: suggestBookmark, Title: b.Title, URL: b.URL}
		if r == 2 {
			prefixBM = append(prefixBM, s)
		} else {
			subBM = append(subBM, s)
		}
	}
	for _, h := range history {
		if seen[h.URL] {
			continue
		}
		r := matchRank(h.URL, h.Title)
		if r == 0 {
			continue
		}
		seen[h.URL] = true
		s := urlSuggestion{Kind: suggestHistory, Title: h.Title, URL: h.URL}
		if r == 2 {
			prefixHist = append(prefixHist, s)
		} else {
			subHist = append(subHist, s)
		}
	}

	var out []urlSuggestion
	for _, group := range [][]urlSuggestion{prefixBM, prefixHist, subBM, subHist} {
		for _, item := range group {
			out = append(out, item)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// updateAutocomplete refreshes the URL-bar suggestions for the current bar text.
func (w *Tab) updateAutocomplete() {
	q := w.bar.Text()
	w.ac.query = q
	w.ac.items = filterSuggestions(q, w.win.bookmarks, w.win.historyEntries, maxAutocompleteItems)
	w.ac.open = len(w.ac.items) > 0
	if !w.ac.open {
		w.ac.selected = -1
	} else if w.ac.selected >= len(w.ac.items) {
		w.ac.selected = -1
	}
}

func (w *Tab) handleAutocompleteKeys(gtx layout.Context) {
	if !w.ac.open || len(w.ac.items) == 0 {
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &w.bar, Name: key.NameDownArrow},
			key.Filter{Focus: &w.bar, Name: key.NameUpArrow},
			key.Filter{Focus: &w.bar, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		n := len(w.ac.items)
		switch e.Name {
		case key.NameDownArrow:
			if w.ac.selected < 0 {
				w.ac.selected = 0
			} else {
				w.ac.selected = (w.ac.selected + 1) % n
			}
		case key.NameUpArrow:
			if w.ac.selected <= 0 {
				w.ac.selected = n - 1
			} else {
				w.ac.selected--
			}
		case key.NameEscape:
			w.ac.dismiss()
			return
		}
	}
}

func (w *Tab) handleAutocompleteClicks(gtx layout.Context) {
	if !w.ac.open || len(w.ac.items) == 0 {
		return
	}
	anyHovered := false
	hover := -1
	for i := 0; i < len(w.ac.items) && i < len(w.ac.clicks); i++ {
		if w.ac.clicks[i].Clicked(gtx) {
			dest := w.ac.items[i].URL
			w.ac.dismiss()
			w.navigate(dest, true)
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			return
		}
		if w.ac.clicks[i].Hovered() || w.ac.clicks[i].Pressed() {
			anyHovered = true
			hover = i
		}
	}
	// Moving onto a suggestion makes it the active row, as in Chrome.
	if hover != w.ac.hovered {
		if hover >= 0 {
			w.ac.selected = hover
		} else if w.ac.selected == w.ac.hovered {
			w.ac.selected = -1
		}
		w.ac.hovered = hover
	}
	if !gtx.Focused(&w.bar) && !anyHovered {
		w.ac.dismiss()
	}
}

// suggestionHeight is what the two lines of a suggestion need, which depends on
// the fonts there are.
func (w *Tab) suggestionHeight(gtx layout.Context) int {
	m := op.Record(gtx.Ops)
	title := w.text(gtx, "Ág", sans, suggestionTitle, w.pal.ink, font.Medium)
	address := w.text(gtx, "Ág", mono, suggestionAddress, w.pal.accent, font.Normal)
	m.Stop()
	return max(gtx.Dp(38), title.Size.Y+address.Size.Y+2*gtx.Dp(3))
}

// autocompleteOverlay renders the floating URL suggestion dropdown just below
// the address bar.
func (w *Tab) autocompleteOverlay(gtx layout.Context) {
	if !w.ac.open || len(w.ac.items) == 0 {
		return
	}
	x := w.ac.anchorX
	dropW := w.ac.anchorW
	if dropW <= 0 {
		x = gtx.Dp(130)
		dropW = max(gtx.Dp(240), gtx.Constraints.Max.X-gtx.Dp(260))
	}
	if x+dropW > gtx.Constraints.Max.X-gtx.Dp(8) {
		dropW = max(gtx.Dp(180), gtx.Constraints.Max.X-gtx.Dp(8)-x)
	}
	rowPx := w.suggestionHeight(gtx)
	padY := gtx.Dp(4)
	dropH := len(w.ac.items)*rowPx + 2*padY
	y := gtx.Dp(barH) + gtx.Dp(2)
	if y+dropH > gtx.Constraints.Max.Y {
		dropH = max(rowPx, gtx.Constraints.Max.Y-y)
	}

	sz := image.Pt(dropW, dropH)
	st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	defer st.Pop()

	// Outer border + card background.
	w.rounded(gtx, sz, w.pal.ruleStrong)
	inner := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	w.rounded(gtx, sz.Sub(image.Pt(2, 2)), w.pal.head)
	inner.Pop()

	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	for i, item := range w.ac.items {
		if i >= len(w.ac.clicks) {
			break
		}
		rowY := padY + i*rowPx
		rst := op.Offset(image.Pt(gtx.Dp(4), rowY)).Push(gtx.Ops)
		rowSz := image.Pt(dropW-gtx.Dp(8), rowPx)
		rgtx := gtx
		rgtx.Constraints = layout.Exact(rowSz)
		c := &w.ac.clicks[i]
		selected := i == w.ac.selected
		c.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			if selected || c.Hovered() || c.Pressed() {
				w.rounded(gtx, rowSz, w.pal.chosen)
			}
			pointer.CursorPointer.Add(gtx.Ops)
			layout.Inset{Left: 8, Right: 8, Top: 3, Bottom: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				glyph := "•"
				glyphCol := w.pal.dim
				if item.Kind == suggestBookmark {
					glyph = "★"
					glyphCol = rgb(0xf5c542)
				}
				title := strings.TrimSpace(item.Title)
				if title == "" {
					title = item.URL
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return w.text(gtx, glyph, sans, 13, glyphCol, font.Normal)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return w.text(gtx, title, sans, suggestionTitle, w.pal.ink, font.Medium)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return w.text(gtx, item.URL, mono, suggestionAddress, w.pal.accent, font.Normal)
							}),
						)
					}),
				)
			})
			return layout.Dimensions{Size: rowSz}
		})
		rst.Pop()
	}
}
