package gomiumgio

import (
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/search"
)

// suggestionH is the height of a suggestion: one line, as in Chrome.
const suggestionH = unit.Dp(40)

type suggestionKind int

const (
	suggestBookmark suggestionKind = iota
	suggestHistory
	suggestSearch // of the search engine: words to search for
	suggestSite   // of the search engine: a page
	suggestTyped  // the search for what is typed, always the first row
)

type urlSuggestion struct {
	Kind  suggestionKind
	Title string
	URL   string
	row   search.Row // of the search engine
}

type autocompleteState struct {
	open     bool
	query    string
	items    []urlSuggestion
	selected int // -1 when nothing is highlighted via keyboard
	hovered  int // last row under the pointer, -1 when none
	clicks   []widget.Clickable
	anchorX  int
	anchorW  int
}

func (a *autocompleteState) init() {
	a.selected = -1
	a.hovered = -1
}

// active is the row that Enter takes: the first if it is what is typed and no
// other is chosen.
func (a *autocompleteState) active() int {
	if a.selected < 0 && len(a.items) > 0 && a.items[0].Kind == suggestTyped {
		return 0
	}
	return a.selected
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
	most := w.win.ensureFetcher().Mode().Int("suggestions.most")
	rows := w.engineRows(q)
	if typed := strings.Join(strings.Fields(q), " "); typed != "" && searchedFor(typed) {
		rows = slices.Insert(rows, 0, urlSuggestion{Kind: suggestTyped, Title: typed})
	}
	for _, it := range filterSuggestions(q, w.win.bookmarks, w.win.recentHistory(), most) {
		if !slices.ContainsFunc(rows, func(r urlSuggestion) bool { return r.URL == it.URL }) {
			rows = append(rows, it)
		}
	}
	w.ac.items = rows[:min(most, len(rows))]
	if more := len(w.ac.items) - len(w.ac.clicks); more > 0 {
		w.ac.clicks = append(w.ac.clicks, make([]widget.Clickable, more)...)
	}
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
			w.ac.selected = (w.ac.active() + 1) % n
			w.aheadPressed(w.ac.selected)
		case key.NameUpArrow:
			if w.ac.selected = w.ac.active() - 1; w.ac.selected < 0 {
				w.ac.selected = n - 1
			}
			w.aheadPressed(w.ac.selected)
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
			dest := w.destination(i)
			w.ac.dismiss()
			w.navigate(dest, true)
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			return
		}
		if w.ac.clicks[i].Pressed() {
			w.aheadPressed(i)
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
	rowPx := gtx.Dp(suggestionH)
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
		selected := i == w.ac.active()
		c.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			if selected || c.Hovered() || c.Pressed() {
				w.rounded(gtx, rowSz, w.pal.chosen)
			}
			pointer.CursorPointer.Add(gtx.Ops)
			w.suggestion(gtx, item, rowSz)
			return layout.Dimensions{Size: rowSz}
		})
		rst.Pop()
	}
}

// suggestion draws one row: the page's title, then its address, which start
// under the text of the address field.
func (w *Tab) suggestion(gtx layout.Context, item urlSuggestion, sz image.Point) {
	icon, col := "history", w.pal.dim
	if item.Kind == suggestSearch || item.Kind == suggestSite || item.Kind == suggestTyped {
		icon = "search"
	}
	if item.Kind == suggestBookmark {
		icon, col = "starred", w.pal.accent
	}
	drawIcon(gtx, icon, image.Pt(gtx.Dp(13), sz.Y/2), gtx.Dp(16), col)
	r := image.Rect(gtx.Dp(33), 0, sz.X-gtx.Dp(8), sz.Y)
	put := func(s string, c color.NRGBA) {
		if r.Min.X < r.Max.X {
			w.win.labelMid(gtx, s, addressSize, c, r)
			r.Min.X += w.win.labelWidth(gtx, s, addressSize)
		}
	}
	if item.Kind == suggestSearch || item.Kind == suggestTyped {
		put(item.Title, w.pal.ink)
		if item.Kind == suggestTyped {
			put(" - "+w.win.engine().Name+" Search", w.pal.dim)
		}
		return
	}
	if title := strings.TrimSpace(item.Title); title != "" {
		put(title, w.pal.ink)
		put(" - ", w.pal.dim)
	}
	put(item.URL, w.pal.link)
}
