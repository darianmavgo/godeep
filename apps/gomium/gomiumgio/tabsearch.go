package gomiumgio

import (
	"cmp"
	"context"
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

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// The panel that finds a tab among those that are open or were closed, at the
// window's left edge (chrome/browser/resources/organizer_panel). Groups of tabs
// and tabs of other devices are missing.
const (
	searchW       = unit.Dp(320)
	searchTopH    = unit.Dp(40) // with ×
	searchFieldY  = unit.Dp(44)
	searchFieldH  = unit.Dp(36)
	searchListY   = unit.Dp(92)
	searchHeadH   = unit.Dp(38)
	searchRowH    = unit.Dp(52)
	searchLineH   = unit.Dp(17)
	searchNoneH   = unit.Dp(32)
	searchSome    = 3 // rows of a part, until all are wanted
	searchLongest = 400
)

// The two parts of the list.
const (
	partVisited = iota
	partClosed
)

var partNames = [2]string{"Recently visited", "Recently closed"}

type tabFinder struct {
	open  bool
	begun bool // it has had the focus
	input widget.Editor
	parts [2]finderPart
	fold  [2]widget.Clickable
	more  [2]widget.Clickable
	shut  widget.Clickable
	items []foundItem
	sel   int // in items, -1: the field
	rows  map[any]*foundRow
	tag   bool
	wheel bool
	from  int                        // how far the list is scrolled
	at    map[string]image.Rectangle // for tests, in the window
	area  image.Rectangle
}

// finderPart is how a person left a part of the list. It is kept.
type finderPart struct {
	Folded bool `json:"folded,omitempty"`
	All    bool `json:"all,omitempty"`
}

func finderParts(st *settings.Store) settings.Table[[2]finderPart] {
	return settings.ForPackage[[2]finderPart](st, "godeep/apps/gomium/gomiumgio")
}

const finderKey = "tab_search"

func (w *Window) keepParts() {
	if w.opt.Store == nil || w.incognito() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = finderParts(w.opt.Store).Put(ctx, finderKey, w.finder.parts)
}

// foundRow is what a row keeps from one picture to the next.
type foundRow struct {
	pick, shut widget.Clickable
	icon       tabIcon
}

// foundItem is a row: the title of a part, a tab, a closed one, or what says that
// there is none.
type foundItem struct {
	head  string
	none  string
	part  int
	line  bool   // a line is over it
	sound string // the icon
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

// foldedIn is where q, which content.Fold has made, is in s: pairs of bytes.
func foldedIn(s string, q []rune) (out [][2]int) {
	var text []rune
	var from []int
	for i, r := range s {
		if r = content.FoldRune(r); r != 0 {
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
	folded := content.Fold(q)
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

// find fills the list.
func (f *tabFinder) find(gtx layout.Context, w *Window) {
	q := f.input.Text()
	var all [2][]foundItem
	seen := map[string]bool{}
	here := w.tab()
	for _, t := range w.tabs {
		at := t.currentURL()
		seen[at] = true
		when := t.shownAt
		if t == here && !t.came.IsZero() {
			when = t.came
		}
		if when.IsZero() {
			when = gtx.Now
		}
		all[partVisited] = append(all[partVisited], foundItem{title: t.title(), host: foundHost(at), at: at, when: when, tab: t, sound: t.soundIcon(gtx)})
	}
	// Those with sound first, and this one is the last to want.
	rank := func(it foundItem) int {
		switch {
		case it.sound != "":
			return 0
		case it.tab == here:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(all[partVisited], func(a, b foundItem) int {
		return cmp.Or(rank(a)-rank(b), cmp.Compare(b.tab.shown, a.tab.shown))
	})
	for _, e := range slices.Backward(w.profile.recentlyClosed()) {
		for k, c := range e.tabs {
			if at := c.history[c.at]; !seen[at] && !isHomeURL(at) {
				seen[at] = true
				all[partClosed] = append(all[partClosed], foundItem{title: c.name(), host: foundHost(at), at: at, when: e.gone, entry: [2]int{e.id, k}})
			}
		}
	}
	f.items = f.items[:0]
	for p, items := range all {
		items = foundTabs(q, items)
		if q != "" && len(items) == 0 {
			continue
		}
		f.items = append(f.items, foundItem{head: partNames[p], part: p, line: len(f.items) > 0})
		switch {
		case q != "":
			f.items = append(f.items, items...)
		case f.parts[p].Folded:
		case len(items) == 0:
			f.items = append(f.items, foundItem{none: "No recently closed tabs"})
		case f.parts[p].All:
			f.items = append(f.items, items...)
		default:
			f.items = append(f.items, someOf(items)...)
		}
	}
	if len(f.items) == 0 {
		f.items = append(f.items, foundItem{none: "No results"})
	}
}

// someOf is getFilteredItems_: three, or four if some of them have sound.
func someOf(items []foundItem) []foundItem {
	loud := 0
	for loud < len(items) && loud <= searchSome && items[loud].sound != "" {
		loud++
	}
	if loud > 0 {
		return items[:min(len(items), searchSome+1)]
	}
	return items[:min(len(items), searchSome)]
}

// step goes to the next row, and over the ends through the field.
func (f *tabFinder) step(by int) {
	n := len(f.items) + 1
	for {
		if f.sel = (f.sel+1+by+n)%n - 1; f.sel < 0 || f.items[f.sel].none == "" {
			return
		}
	}
}

func (w *Window) showFinder() {
	f := &w.finder
	if f.open {
		return
	}
	*f = tabFinder{open: true, sel: -1, rows: map[any]*foundRow{}, parts: f.parts}
	if w.saved != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if p, ok, err := finderParts(w.saved).Get(ctx, finderKey); ok && err == nil {
			f.parts = p
		}
	}
	f.input.SingleLine, f.input.Submit, f.input.MaxLen = true, true, searchLongest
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

// foldPart shows or hides a part's rows.
func (w *Window) foldPart(p int) {
	w.finder.parts[p].Folded = !w.finder.parts[p].Folded
	w.keepParts()
}

// finderEvents does what was typed and clicked, and reports whether the panel
// is still there.
func (w *Window) finderEvents(gtx layout.Context) bool {
	f := &w.finder
	if !f.begun {
		f.begun = true
		gtx.Execute(key.FocusCmd{Tag: &f.input})
		f.find(gtx, w)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &f.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(f.area) && len(w.menu.items) == 0 {
			f.open = false // the press is still what it is there
			return false
		}
	}
	for {
		filters := []event.Filter{key.Filter{Focus: &f.input, Name: key.NameUpArrow}, key.Filter{Focus: &f.input, Name: key.NameDownArrow}}
		if f.sel >= 0 {
			for _, n := range []key.Name{key.NameLeftArrow, key.NameRightArrow, key.NameReturn, key.NameEnter} {
				filters = append(filters, key.Filter{Focus: &f.input, Name: n})
			}
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		var it foundItem
		if f.sel >= 0 {
			it = f.items[f.sel]
		}
		switch e.Name {
		case key.NameUpArrow:
			f.step(-1)
		case key.NameDownArrow:
			f.step(1)
		case key.NameLeftArrow, key.NameRightArrow:
			if it.head != "" && f.input.Len() == 0 && f.parts[it.part].Folded == (e.Name == key.NameRightArrow) {
				w.foldPart(it.part)
			}
		default:
			if it.head == "" {
				w.take(gtx, it)
				return false
			}
			if f.input.Len() == 0 {
				w.foldPart(it.part)
			}
		}
		f.find(gtx, w)
		f.follow(gtx)
	}
	for {
		ev, ok := f.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			f.sel, f.from = -1, 0
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &f.wheel, Kinds: pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			f.from += int(e.Scroll.Y)
		}
	}
	if f.shut.Clicked(gtx) {
		f.open = false
		gtx.Execute(key.FocusCmd{Tag: &w.tab().web.viewTag})
		return false
	}
	for p := range f.fold {
		if f.more[p].Clicked(gtx) {
			w.partMenu(p)
		}
		if f.fold[p].Clicked(gtx) && f.input.Len() == 0 {
			w.foldPart(p)
		}
	}
	for _, it := range f.items {
		r := f.rows[it.id()]
		if it.head != "" || it.none != "" || r == nil {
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
	f.find(gtx, w)
	if f.sel >= len(f.items) || f.sel >= 0 && f.items[f.sel].none != "" {
		f.sel = -1
	}
	return true
}

// partMenu is what ⋮ beside a part's name opens.
func (w *Window) partMenu(p int) {
	f := &w.finder
	show := func(all bool) func(layout.Context) {
		return func(gtx layout.Context) {
			f.parts[p].All = all
			w.keepParts()
			gtx.Execute(key.FocusCmd{Tag: &f.input})
		}
	}
	at := f.at["more "+partNames[p]]
	w.menu.show(image.Pt(at.Min.X, at.Max.Y), 0, []menuItem{
		{label: "Show most recent", check: true, on: !f.parts[p].All, act: show(false)},
		{label: "Show all", check: true, on: f.parts[p].All, act: show(true)},
	})
}

// high is how high a row is, with the line over it.
func (it *foundItem) high(gtx layout.Context) int {
	h := gtx.Dp(searchRowH)
	switch {
	case it.none != "":
		h = gtx.Dp(searchNoneH)
	case it.head != "":
		h = gtx.Dp(searchHeadH)
	}
	if it.line {
		h += gtx.Dp(searchLineH)
	}
	return h
}

// follow scrolls the list to the chosen row.
func (f *tabFinder) follow(gtx layout.Context) {
	if f.sel < 0 {
		f.from = 0
		return
	}
	y := 0
	for i := range f.sel {
		y += f.items[i].high(gtx)
	}
	f.from = min(f.from, y)
	f.from = max(f.from, y+f.items[f.sel].high(gtx)-(f.area.Dy()-gtx.Dp(searchListY)))
}

// finderColors are those of the panel: behind it, of the field and lines, and of
// what isn't a title.
func (w *Window) finderColors() (bg, field, line, dim color.NRGBA) {
	if w.pal.light {
		return rgb(0xf3f6fc), rgb(0xffffff), rgb(0xd3e3fd), rgb(0x474747)
	}
	return rgb(0x272b31), rgb(0x363840), rgb(0x363840), rgb(0xc2c3cc)
}

// layoutFinder draws the panel over the window's left side.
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
	size := image.Pt(min(gtx.Dp(searchW), gtx.Constraints.Max.X), gtx.Constraints.Max.Y)
	f.area, f.at = image.Rectangle{Max: size}, map[string]image.Rectangle{}
	bg, fieldBG, line, dim := w.finderColors()
	softShadow(gtx, size, gtx.Dp(8))
	defer clip.RRect{Rect: f.area, NE: gtx.Dp(8), SE: gtx.Dp(8)}.Push(gtx.Ops).Pop()
	fill(gtx, bg, size)
	event.Op(gtx.Ops, f) // what is under it hears nothing
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: f, Kinds: pointer.Press | pointer.Release | pointer.Move | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	pointer.CursorDefault.Add(gtx.Ops)

	d := gtx.Dp(32)
	f.at["close"] = image.Rect(size.X-gtx.Dp(4)-d, gtx.Dp(4), size.X-gtx.Dp(4), gtx.Dp(4)+d)
	w.iconButton(gtx, &f.shut, f.at["close"], "close", 20, d/2, color.NRGBA{}, dim, true)
	w.hint(&f.shut, "Close")

	field := image.Rect(gtx.Dp(12), gtx.Dp(searchFieldY), size.X-gtx.Dp(12), gtx.Dp(searchFieldY+searchFieldH))
	f.at["field"] = field
	if gtx.Focused(&f.input) && f.sel < 0 {
		ring := field.Inset(-gtx.Dp(3))
		w.roundAt(gtx, ring, w.pal.accent)
		w.roundAt(gtx, ring.Inset(max(1, gtx.Dp(1.5))), fieldBG)
	} else {
		w.roundAt(gtx, field, fieldBG)
	}
	drawIcon(gtx, "search", image.Pt(gtx.Dp(30), (field.Min.Y+field.Max.Y)/2), gtx.Dp(20), w.pal.icon)
	text := field
	text.Min.X, text.Max.X = gtx.Dp(50), size.X-gtx.Dp(28)
	if f.input.Len() == 0 {
		w.labelMid(gtx, "Search Tabs", 12, w.pal.ink, text)
		keys := keysText(keysFor(cmdTabSearch))
		end := text
		end.Min.X = text.Max.X - w.labelWidth(gtx, keys, 13)
		w.labelMid(gtx, keys, 13, dim, end)
	}
	func() {
		defer clip.Rect(text).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Constraints{Min: image.Pt(text.Dx(), 0), Max: text.Size()}
		e := material.Editor(w.th, &f.input, "")
		e.Font, e.TextSize = prose, 12
		e.Color, e.SelectionColor = w.pal.ink, withAlpha(w.pal.accent, 0x60)
		m := op.Record(gtx.Ops)
		d := e.Layout(gtx)
		call := m.Stop()
		defer op.Offset(image.Pt(text.Min.X, text.Min.Y+(text.Dy()-d.Size.Y)/2)).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
	}()

	list := image.Rect(0, gtx.Dp(searchListY), size.X, size.Y)
	tall := 0
	for i := range f.items {
		tall += f.items[i].high(gtx)
	}
	f.from = max(0, min(f.from, tall-list.Dy()))
	defer clip.Rect(list).Push(gtx.Ops).Pop()
	y := list.Min.Y - f.from
	for i, it := range f.items {
		r := image.Rect(gtx.Dp(8), y, size.X-gtx.Dp(8), y+it.high(gtx))
		y = r.Max.Y
		if it.line {
			mid := r.Min.Y + gtx.Dp(8)
			fillAt(gtx, line, image.Rect(r.Min.X+gtx.Dp(8), mid, r.Max.X-gtx.Dp(8), mid+max(1, gtx.Dp(1))))
			r.Min.Y += gtx.Dp(searchLineH)
		}
		f.at[it.head+it.title+it.none] = r
		switch {
		case it.none != "":
			w.labelMid(gtx, it.none, 12, dim, r.Add(image.Pt(gtx.Dp(16), 0)))
		case it.head != "":
			w.finderHead(gtx, it, r, i == f.sel)
		default:
			w.finderRow(gtx, it, r, i == f.sel)
		}
	}
	if hidden := tall - list.Dy(); hidden > 0 {
		bar := max(gtx.Dp(24), list.Dy()*list.Dy()/tall)
		top := list.Min.Y + (list.Dy()-bar)*f.from/hidden
		w.roundAt(gtx, image.Rect(size.X-gtx.Dp(6.5), top, size.X-gtx.Dp(1.5), top+bar), over(bg, w.pal.ink, 0x61))
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &f.wheel)
}

// roundAt is r with round ends.
func (w *Window) roundAt(gtx layout.Context, r image.Rectangle, c color.NRGBA) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	rrect(gtx, r.Size(), min(r.Dx(), r.Dy())/2, c)
}

// finderShade is what is under a row that the mouse or the keys are on.
func (w *Window) finderShade(gtx layout.Context, size image.Point, on bool) {
	if on {
		bg, _, _, _ := w.finderColors()
		rrect(gtx, size, gtx.Dp(8), over(bg, w.pal.ink, 0x13))
	}
}

func (w *Window) finderHead(gtx layout.Context, it foundItem, r image.Rectangle, chosen bool) {
	f, size, p := &w.finder, r.Size(), it.part
	_, _, _, dim := w.finderColors()
	still := f.input.Len() > 0 // nothing to fold while something is searched for
	d, mid := gtx.Dp(32), size.Y/2
	func() {
		defer op.Offset(r.Min).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(size)
		f.fold[p].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			w.finderShade(gtx, size, !still && (chosen || f.fold[p].Hovered() || f.more[p].Hovered()))
			w.marked(gtx, op.Offset(image.Pt(gtx.Dp(12), mid-gtx.Dp(8))), it.head, 12, font.Medium, dim, nil, size.X-gtx.Dp(80))
			if !still {
				icon, says := "findup", "Collapse"
				if f.parts[p].Folded {
					icon, says = "finddown", "Expand"
				}
				drawIcon(gtx, icon, image.Pt(size.X-gtx.Dp(20), mid), gtx.Dp(20), dim)
				w.hint(&f.fold[p], says)
			}
			return layout.Dimensions{Size: size}
		})
	}()
	if !still && !f.parts[p].Folded {
		end := r.Max.X - gtx.Dp(36)
		more := image.Rect(end-d, r.Min.Y+mid-d/2, end, r.Min.Y+mid+d/2)
		f.at["more "+it.head] = more
		w.iconButton(gtx, &f.more[p], more, "more", 16, d/2, color.NRGBA{}, dim, true)
		w.hint(&f.more[p], "Options")
	}
}

func (w *Window) finderRow(gtx layout.Context, it foundItem, at image.Rectangle, chosen bool) {
	r := w.finder.rows[it.id()]
	if r == nil {
		r = &foundRow{}
		w.finder.rows[it.id()] = r
	}
	_, _, _, dim := w.finderColors()
	size, d := at.Size(), gtx.Dp(32)
	on := chosen || r.pick.Hovered() || r.shut.Hovered()
	shuts := it.tab != nil && on
	end := size.X - gtx.Dp(8)
	if shuts || it.sound != "" {
		end = size.X - gtx.Dp(4) - d
	}
	func() {
		defer op.Offset(at.Min).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(size)
		r.pick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			w.finderShade(gtx, size, on)
			pic, mid := gtx.Dp(16), image.Pt(gtx.Dp(8+14), size.Y/2)
			switch corner := mid.Sub(image.Pt(pic/2, pic/2)); {
			case w.pageIcon(it.at) != "":
				drawIcon(gtx, w.pageIcon(it.at), mid, pic, w.pal.ink)
			case it.tab != nil:
				w.drawSite(gtx, &r.icon, it.tab.web.icon(), corner, pic)
			default:
				w.drawSite(gtx, &r.icon, w.barIcon(it.at), corner, pic)
			}
			says := ago(gtx.Now.Sub(it.when))
			switch it.sound {
			case "volumeup":
				says = "Currently playing"
			case "volumeoff":
				says = "Audio muted"
			}
			x := gtx.Dp(42)
			w.marked(gtx, op.Offset(image.Pt(x, gtx.Dp(9))), it.title, 13, font.Medium, w.pal.ink, it.bold[0], end-x)
			w.marked(gtx, op.Offset(image.Pt(x, gtx.Dp(31))), says, 11, font.Normal, dim, nil, end-x)
			if it.sound != "" && !shuts {
				drawIcon(gtx, it.sound, image.Pt(size.X-gtx.Dp(20), size.Y/2), pic, dim)
			}
			return layout.Dimensions{Size: size}
		})
	}()
	if shuts {
		mid := at.Min.Y + size.Y/2
		w.iconButton(gtx, &r.shut, image.Rect(at.Max.X-gtx.Dp(4)-d, mid-d/2, at.Max.X-gtx.Dp(4), mid+d/2), "close", 16, d/2, color.NRGBA{}, dim, true)
		w.hint(&r.shut, "Close tab")
	}
}

// shade is the ink at that strength on a panel. Chromium mixes the values as they
// are; Gio would mix the light, which is brighter.
func (w *Window) shade(a uint8) color.NRGBA {
	bg := w.pal.page
	if !w.pal.light {
		bg = w.pal.strip
	}
	return over(bg, w.pal.ink, a)
}

// over is what ink with this alpha makes of bg when their numbers are mixed, as
// in Chromium; Gio mixes light, and gets something brighter.
func over(bg, ink color.NRGBA, a uint8) color.NRGBA {
	mix := func(b, i uint8) uint8 { return uint8((int(b)*(255-int(a)) + int(i)*int(a)) / 255) }
	return color.NRGBA{mix(bg.R, ink.R), mix(bg.G, ink.G), mix(bg.B, ink.B), 255}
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
