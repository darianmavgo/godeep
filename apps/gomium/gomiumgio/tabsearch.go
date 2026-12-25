package gomiumgio

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The panel that finds a tab among those that are open or were closed
// (chrome/browser/resources/tab_search).
const (
	searchW       = unit.Dp(320)
	searchFieldH  = unit.Dp(60)
	searchRowH    = unit.Dp(48)
	searchLeast   = 5.5 // rows, however low the window is
	searchClosed  = 8   // closed tabs shown while nothing is typed
	searchLongest = 400
)

type tabFinder struct {
	open   bool
	begun  bool // it has had the focus
	input  widget.Editor
	folded bool // the closed tabs are
	fold   widget.Clickable
	list   widget.List
	items  []foundItem
	sel    int // in items, -1: none
	rows   map[any]*foundRow
	tag    bool
	at     map[string]image.Rectangle // for tests, below the tab strip
	area   image.Rectangle
}

// foundRow is what a row keeps from one picture to the next.
type foundRow struct {
	pick, shut widget.Clickable
	icon       tabIcon
}

// foundItem is a row: the title of a part, a tab, or a closed one.
type foundItem struct {
	head  string
	title string
	host  string
	at    string
	when  time.Time // it was last shown, or closed
	tab   *Tab
	entry [2]int // of closedEntry: its id and which tab
	bold  [2][][2]int
}

func (f *foundItem) id() any {
	if f.tab != nil {
		return f.tab
	}
	return f.entry
}

// foundHost is getDisplayHostnameForUrl.
func foundHost(at string) string {
	u, err := url.Parse(at)
	if err != nil || at == "" || at == "about:blank" {
		return "about:blank"
	}
	if u.Scheme == "blob" {
		return foundHost(u.Opaque)
	}
	return cmp.Or(u.Hostname(), u.Scheme+":")
}

// ago is ui::TimeFormat's short FORMAT_ELAPSED.
func ago(d time.Duration) string {
	d = max(0, d)
	n, unit := int((d+500*time.Millisecond)/time.Second), "sec"
	switch {
	case d >= 24*time.Hour-30*time.Minute:
		n, unit = int((d+12*time.Hour)/(24*time.Hour)), "day"
	case d >= time.Hour-30*time.Second:
		n, unit = int((d+30*time.Minute)/time.Hour), "hour"
	case d >= time.Minute-500*time.Millisecond:
		n, unit = int((d+30*time.Second)/time.Minute), "min"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}

// foldedIn is where q, which foldAll has made, is in s: pairs of bytes.
func foldedIn(s string, q []rune) (out [][2]int) {
	var text []rune
	var from []int
	for i, r := range s {
		if r = foldFind(r); r != 0 {
			text, from = append(text, r), append(from, i)
		}
	}
	from = append(from, len(s))
	for i := 0; len(q) > 0 && i+len(q) <= len(text); i++ {
		if slices.Equal(text[i:i+len(q)], q) {
			out = append(out, [2]int{from[i], from[i+len(q)]})
			i += len(q) - 1
		}
	}
	return out
}

// foundTabs are those of all with q in the title or the host, the best first: q
// at the beginning, then at that of a word, then elsewhere, and in each of these
// by how near the beginning it is and how often (tab_group_shared/search.ts).
func foundTabs(q string, all []foundItem) []foundItem {
	folded := foldAll(q)
	if len(folded) == 0 {
		return all
	}
	type hit struct {
		foundItem
		rank  int
		score float64
	}
	var hits []hit
	for _, it := range all {
		h := hit{foundItem: it, rank: 2}
		for i, field := range []string{it.title, it.host} {
			h.bold[i] = foldedIn(field, folded)
			for _, b := range h.bold[i] {
				h.score += max(0, float64(200-b[0])/200) * float64(2-i)
				if b[0] == 0 {
					h.rank = 0
				} else if before := []rune(field[:b[0]]); !unicode.IsLetter(before[len(before)-1]) && !unicode.IsDigit(before[len(before)-1]) && before[len(before)-1] != '_' {
					h.rank = min(h.rank, 1)
				}
			}
		}
		if len(h.bold[0])+len(h.bold[1]) > 0 {
			hits = append(hits, h)
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		return cmp.Or(a.rank-b.rank, cmp.Compare(b.score, a.score))
	})
	out := make([]foundItem, len(hits))
	for i, h := range hits {
		out[i] = h.foundItem
	}
	return out
}

// find fills the list, and says which row is the first to choose.
func (f *tabFinder) find(gtx layout.Context, w *Window) (first int) {
	q := f.input.Text()
	var open, loud, closed []foundItem
	seen := map[string]bool{}
	for i, t := range w.tabs {
		at := t.currentURL()
		seen[at] = true
		when := t.shownAt
		if i == w.cur || when.IsZero() {
			when = gtx.Now
		}
		open = append(open, foundItem{title: t.title(), host: foundHost(at), at: at, when: when, tab: t})
	}
	// The one before this one comes first; this one is the last to want.
	slices.SortStableFunc(open, func(a, b foundItem) int {
		if here := w.tab(); a.tab == here || b.tab == here {
			if a.tab == here {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.tab.shown, a.tab.shown)
	})
	next := open[0].tab
	if q == "" {
		var quiet []foundItem
		for _, it := range open {
			if it.tab.soundIcon(gtx) != "" {
				loud = append(loud, it)
			} else {
				quiet = append(quiet, it)
			}
		}
		open = quiet
	}
	for _, e := range slices.Backward(w.profile.recentlyClosed()) {
		for k, c := range e.tabs {
			if at := c.history[c.at]; !seen[at] && !isHomeURL(at) {
				seen[at] = true
				closed = append(closed, foundItem{title: c.name(), host: foundHost(at), at: at, when: e.gone, entry: [2]int{e.id, k}})
			}
		}
	}
	open, closed = foundTabs(q, open), foundTabs(q, closed)
	if q == "" {
		closed = closed[:min(len(closed), searchClosed)]
	}
	f.items = f.items[:0]
	for _, part := range []struct {
		name string
		in   []foundItem
	}{{"Audio & Video", loud}, {"Open Tabs", open}, {"Recently Closed", closed}} {
		if len(part.in) == 0 {
			continue
		}
		f.items = append(f.items, foundItem{head: part.name})
		if part.name != "Recently Closed" || !f.folded {
			f.items = append(f.items, part.in...)
		}
	}
	if q == "" {
		return max(1, slices.IndexFunc(f.items, func(it foundItem) bool { return it.tab == next }))
	}
	return 1
}

// step goes to the next row to choose, over the titles and the ends.
func (f *tabFinder) step(by int) {
	n := len(f.items)
	for range n {
		if f.sel = ((f.sel+by)%n + n) % n; f.items[f.sel].head == "" {
			return
		}
	}
	f.sel = -1
}

func (f *tabFinder) show() {
	if f.open {
		return
	}
	*f = tabFinder{open: true, sel: -1, rows: map[any]*foundRow{}, folded: f.folded}
	f.input.SingleLine, f.input.Submit, f.input.MaxLen = true, true, searchLongest
	f.list.Axis = layout.Vertical
}

// take shows the tab of a row, or opens the closed one again.
func (w *Window) take(gtx layout.Context, it foundItem) {
	w.finder.open = false
	if it.tab != nil {
		w.selectTab(slices.Index(w.tabs, it.tab))
	} else {
		w.reopenEntry(it.entry[0], it.entry[1])
	}
	gtx.Execute(key.FocusCmd{Tag: &w.tab().web.viewTag})
}

// finderEvents does what was typed and clicked, and reports whether the panel
// is still there.
func (w *Window) finderEvents(gtx layout.Context) bool {
	f := &w.finder
	if !f.begun {
		f.begun = true
		gtx.Execute(key.FocusCmd{Tag: &f.input})
		f.sel = f.find(gtx, w)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &f.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(f.area) && !e.Position.Round().In(w.searchAt) {
			f.open = false // the press is still what it is there
			return false
		}
	}
	for {
		var filters []event.Filter
		for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameHome, key.NameEnd, key.NameReturn, key.NameEnter} {
			filters = append(filters, key.Filter{Focus: &f.input, Name: n})
		}
		for _, n := range []key.Name{"N", "P"} {
			filters = append(filters, key.Filter{Focus: &f.input, Name: n, Required: key.ModCtrl})
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || f.sel < 0 {
			continue
		}
		switch e.Name {
		case key.NameUpArrow, "P":
			f.step(-1)
		case key.NameDownArrow, "N":
			f.step(1)
		case key.NameHome:
			f.sel = -1
			f.step(1)
		case key.NameEnd:
			f.sel = 0
			f.step(-1)
		default:
			w.take(gtx, f.items[f.sel])
			return false
		}
		f.follow(gtx)
	}
	typed := false
	for {
		ev, ok := f.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			typed = true
		}
	}
	if f.fold.Clicked(gtx) {
		f.folded = !f.folded
	}
	for _, it := range f.items {
		r := f.rows[it.id()]
		if it.head != "" || r == nil {
			continue
		}
		if shut := r.shut.Clicked(gtx); shut && it.tab != nil {
			w.closeTab(slices.Index(w.tabs, it.tab))
			if w.leaves {
				f.open = false
				return false
			}
			break
		}
		if r.pick.Clicked(gtx) {
			w.take(gtx, it)
			return false
		}
	}
	first := f.find(gtx, w)
	switch n := len(f.items); {
	case typed:
		f.sel, f.list.Position = first, layout.Position{}
		if n == 0 {
			f.sel = -1
		}
	case f.sel >= n:
		f.sel = 0
		f.step(-1)
	case f.sel >= 0 && f.items[f.sel].head != "":
		f.step(1)
	}
	return true
}

// follow scrolls the list to the chosen row.
func (f *tabFinder) follow(gtx layout.Context) {
	p, row := &f.list.Position, gtx.Dp(searchRowH)
	high := f.at["list"].Dy()
	top := (f.sel - 1) * row // with the title over the first
	if f.items[max(0, f.sel-1)].head == "" {
		top = f.sel * row
	}
	if now := p.First*row + p.Offset; top < now {
		p.First, p.Offset = top/row, top%row
	} else if low := (f.sel+1)*row - high; low > now {
		p.First, p.Offset = low/row, low%row
	}
	p.BeforeEnd = true
}

// layoutFinder draws the panel under its button.
func (w *Window) layoutFinder(gtx layout.Context) {
	f := &w.finder
	if !f.open || !w.finderEvents(gtx) {
		return
	}
	func() {
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &f.tag)
	}()
	at := image.Pt(w.searchAt.Min.X, w.searchAt.Max.Y+gtx.Dp(2))
	f.area = w.tab().bubbleFrom(gtx, at, &f.at, searchW, func(gtx layout.Context, width int, in map[string]image.Rectangle) int {
		return w.finderInside(gtx, width, gtx.Constraints.Max.Y-at.Y-gtx.Dp(8), in)
	})
}

func (w *Window) finderInside(gtx layout.Context, width, room int, at map[string]image.Rectangle) int {
	f := &w.finder
	side, high, row := gtx.Dp(20), gtx.Dp(searchFieldH), gtx.Dp(searchRowH)
	drawIcon(gtx, "search", image.Pt(side+gtx.Dp(10), high/2), gtx.Dp(20), w.pal.icon)
	field := image.Rect(side+gtx.Dp(20+12), 0, width-side, high)
	at["field"] = field
	if f.input.Len() == 0 {
		w.labelMid(gtx, "Search Tabs", 12, w.pal.dim, field)
		keys := keysFor(cmdTabSearch)
		end := field
		end.Min.X = field.Max.X - w.labelWidth(gtx, keys, 12)
		w.labelMid(gtx, keys, 12, w.pal.dim, end)
	}
	func() {
		defer clip.Rect(field).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Constraints{Min: image.Pt(field.Dx(), 0), Max: field.Size()}
		e := material.Editor(w.th, &f.input, "")
		e.Font, e.TextSize = prose, 12
		e.Color, e.SelectionColor = w.pal.ink, withAlpha(w.pal.accent, 0x60)
		m := op.Record(gtx.Ops)
		d := e.Layout(gtx)
		call := m.Stop()
		defer op.Offset(image.Pt(field.Min.X, (high-d.Size.Y)/2)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
	}()
	hline(gtx, w.pal.rule, high, width)
	y := high + 1
	if len(f.items) == 0 {
		says := "No Results Found"
		gone := gtx.Dp(12 + 16 + 12)
		x := (width - w.labelWidth(gtx, says, 12)) / 2
		w.labelMid(gtx, says, 12, w.pal.ink, image.Rect(x, y, width, y+gone))
		return y + gone
	}
	tall := min(len(f.items)*row, max(room-y, int(searchLeast*float32(row))))
	at["list"] = image.Rect(0, y, width, y+tall)
	defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(width, tall))
	style := material.List(w.th, &f.list)
	style.AnchorStrategy = material.Overlay
	style.Layout(gtx, len(f.items), func(gtx layout.Context, i int) layout.Dimensions {
		size := image.Pt(width, row)
		gtx.Constraints = layout.Exact(size)
		box := image.Rectangle{Max: size}.Add(image.Pt(0, y+(i-f.list.Position.First)*row-f.list.Position.Offset))
		if it := f.items[i]; it.head != "" {
			at[it.head] = box
			w.finderHead(gtx, it.head, size)
		} else {
			at[it.title] = box
			w.finderRow(gtx, it, size, i == f.sel)
		}
		return layout.Dimensions{Size: size}
	})
	return y + tall
}

func (w *Window) finderHead(gtx layout.Context, name string, size image.Point) {
	side := gtx.Dp(20)
	w.labelMid(gtx, name, 12, w.pal.dim, image.Rect(side, 0, size.X-side, size.Y))
	if name != "Recently Closed" {
		return
	}
	icon, says, d := "findup", "Collapse recently closed", gtx.Dp(24)
	if w.finder.folded {
		icon, says = "finddown", "Expand recently closed"
	}
	r := image.Rect(size.X-gtx.Dp(28)-d, (size.Y-d)/2, size.X-gtx.Dp(28), (size.Y+d)/2)
	w.iconButton(gtx, &w.finder.fold, r, icon, 16, d/2, color.NRGBA{}, w.pal.icon, true)
	w.hint(&w.finder.fold, says)
}

func (w *Window) finderRow(gtx layout.Context, it foundItem, size image.Point, chosen bool) {
	r := w.finder.rows[it.id()]
	if r == nil {
		r = &foundRow{}
		w.finder.rows[it.id()] = r
	}
	side, d := gtx.Dp(20), gtx.Dp(24)
	over := r.pick.Hovered() || r.shut.Hovered()
	end := size.X - side
	shut := image.Rect(end-d, (size.Y-d)/2, end, (size.Y+d)/2)
	if it.tab != nil && (over || chosen) {
		end = shut.Min.X - gtx.Dp(2)
	}
	r.pick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if chosen {
			fill(gtx, w.shade(0x24), size)
		} else if over {
			fill(gtx, w.shade(0x1a), size)
		}
		box, pic := gtx.Dp(40), gtx.Dp(16)
		st := op.Offset(image.Pt(side, (size.Y-box)/2)).Push(gtx.Ops)
		rrect(gtx, image.Pt(box, box), gtx.Dp(8), w.shade(0x14))
		st.Pop()
		mid := image.Pt(side+box/2, size.Y/2)
		switch at := mid.Sub(image.Pt(pic/2, pic/2)); {
		case isHomeURL(it.at):
			drawIcon(gtx, "product", mid, pic, w.pal.dim)
		case it.tab != nil:
			w.drawSite(gtx, &r.icon, it.tab.web.icon(), at, pic)
		default:
			w.drawSite(gtx, &r.icon, w.barIcon(it.at), at, pic)
		}
		x := side + box + gtx.Dp(16)
		last := end
		if it.tab != nil {
			if icon := it.tab.soundIcon(gtx); icon != "" {
				last -= pic + gtx.Dp(12)
				wide := min(last-x, w.marked(gtx, op.Offset(image.Pt(-1<<20, 0)), it.title, 12, font.Medium, w.pal.ink, it.bold[0], 1<<20))
				drawIcon(gtx, icon, image.Pt(x+wide+gtx.Dp(3+4)+pic/2, gtx.Dp(16)), pic, w.pal.accent)
			}
		}
		w.marked(gtx, op.Offset(image.Pt(x, gtx.Dp(8))), it.title, 12, font.Medium, w.pal.ink, it.bold[0], last-x)
		w.marked(gtx, op.Offset(image.Pt(x, gtx.Dp(25))), it.host+" • "+ago(gtx.Now.Sub(it.when)), 11, font.Normal, w.pal.dim, it.bold[1], end-x)
		return layout.Dimensions{Size: size}
	})
	if it.tab != nil && (over || chosen) {
		w.iconButton(gtx, &r.shut, shut, "close", 16, d/2, color.NRGBA{}, w.pal.icon, true)
		w.hint(&r.shut, "Close Tab")
	}
}

// shade is the ink at that strength on a panel. Chromium mixes the values as they
// are; Gio would mix the light, which is brighter.
func (w *Window) shade(a uint8) color.NRGBA {
	bg := w.pal.page
	if !w.pal.light {
		bg = w.pal.strip
	}
	mix := func(b, i uint8) uint8 { return uint8((int(b)*(255-int(a)) + int(i)*int(a)) / 255) }
	return color.NRGBA{mix(bg.R, w.pal.ink.R), mix(bg.G, w.pal.ink.G), mix(bg.B, w.pal.ink.B), 255}
}

// marked draws s on one line, … at its end if it is wider than room, with the
// parts in bold, and returns its width.
func (w *Window) marked(gtx layout.Context, at op.TransformOp, s string, size unit.Sp, weight font.Weight, c color.NRGBA, bold [][2]int, room int) int {
	defer at.Push(gtx.Ops).Pop()
	x := 0
	part := func(s string, weight font.Weight) {
		if s == "" || x >= room {
			return
		}
		defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Constraints{Max: image.Pt(room-x, gtx.Dp(32))}
		l := material.Label(w.th, size, strings.ReplaceAll(s, "\n", " "))
		l.Font, l.Color, l.MaxLines, l.WrapPolicy = prose, c, 1, text.WrapGraphemes
		l.Font.Weight = weight
		x += l.Layout(gtx).Size.X
	}
	from := 0
	for _, b := range bold {
		part(s[from:b[0]], weight)
		part(s[b[0]:b[1]], font.Bold)
		from = b[1]
	}
	part(s[from:], weight)
	return x
}
