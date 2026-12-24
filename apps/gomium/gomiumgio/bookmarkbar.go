package gomiumgio

import (
	"context"
	"image"
	"io"
	"sort"
	"strings"
	"sync"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"godeep/pkg/settings"
)

// The bookmarks bar is Chromium 162's BookmarkBarView, without folders: Gomium
// has none.

const (
	barShown = "preference.bookmark_bar.visibility_state"

	markBarH   = unit.Dp(34)
	markH      = unit.Dp(28)
	markMaxW   = unit.Dp(150) // kMaxButtonWidth
	markInset  = unit.Dp(6)
	markPitch  = unit.Dp(4)  // between two
	markLead   = unit.Dp(6)  // before the first
	markTrail  = unit.Dp(8)  // after the last
	markBefore = unit.Dp(18) // the line before the button for the rest, which is there without a line too
)

// Values of barShown: BookmarkBarVisibilityState.
const (
	barAlways = "0"
	barNewTab = "1"
	barNever  = "2"
)

// markButton is one bookmark in the bar.
type markButton struct {
	click widget.Clickable
	other int // the tag for the other buttons of the mouse
	icon  tabIcon
	full  string // the title that name is for, in room
	room  int
	name  string
}

// elided is s, cut with an ellipsis if room is too narrow for it.
func (w *Window) elided(gtx layout.Context, s string, room int) string {
	if w.labelWidth(gtx, s, 12) <= room {
		return s
	}
	r := []rune(s)
	n := sort.Search(len(r), func(n int) bool { return w.labelWidth(gtx, string(r[:n+1])+"…", 12) > room })
	return strings.TrimRight(string(r[:n]), " ") + "…"
}

// markBar is the bookmarks bar of a window.
type markBar struct {
	buttons map[string]*markButton // by address
	more    widget.Clickable
	mu      sync.Mutex // for icons
	icons   map[string]image.Image
	asked   map[string]bool
}

// bookmarkBarShown is ShouldShowBookmarkBar.
func (w *Window) bookmarkBarShown() bool {
	switch w.ensureFetcher().Mode().Get(barShown) {
	case barAlways:
		return true
	case barNever:
		return false
	}
	return len(w.bookmarks) > 0 && isHomeURL(w.tab().currentURL())
}

// toggleBookmarkBar is Ctrl+Shift+B.
func (w *Tab) toggleBookmarkBar() {
	to := barAlways
	if w.win.ensureFetcher().Mode().Get(barShown) == barAlways {
		to = barNever
	}
	w.choose(barShown, to)
}

// barIcon is the icon of the site of a bookmark, once it is read.
func (w *Window) barIcon(at string) image.Image {
	b := &w.marks
	b.mu.Lock()
	defer b.mu.Unlock()
	if img := b.icons[at]; img != nil || b.asked[at] {
		return img
	}
	if b.asked == nil {
		b.asked, b.icons = map[string]bool{}, map[string]image.Image{}
	}
	b.asked[at] = true
	w.opt.Go("gomium-icon", func() {
		ctx, cancel := context.WithTimeout(context.Background(), closeWait)
		defer cancel()
		img := w.icons.Of(ctx, at)
		if img == nil {
			return
		}
		b.mu.Lock()
		b.icons[at] = img
		b.mu.Unlock()
		select {
		case w.wake <- struct{}{}:
		default:
		}
	})
	return nil
}

// barMarks are the bookmarks as the bar has them: the oldest first.
func (w *Window) barMarks() []settings.WebBookmark {
	all := w.Bookmarks()
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	return all
}

func (w *Tab) bookmarkBar(gtx layout.Context) layout.Dimensions {
	if !w.win.bookmarkBarShown() {
		return layout.Dimensions{}
	}
	b := &w.win.marks
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(markBarH))
	// It goes on where the toolbar's line was, and has the line under it.
	up := op.Offset(image.Pt(0, -1)).Push(gtx.Ops)
	fill(gtx, w.pal.bar, image.Pt(size.X, size.Y))
	up.Pop()
	hline(gtx, w.pal.rule, size.Y-1, size.X)

	marks := w.win.barMarks()
	if b.buttons == nil {
		b.buttons = map[string]*markButton{}
	}
	if len(marks) == 0 {
		return layout.Dimensions{Size: size}
	}
	more := gtx.Dp(16 + 2*markInset)
	last := size.X - gtx.Dp(markTrail) - more - gtx.Dp(markBefore)
	x, shown := gtx.Dp(markLead), 0
	for _, m := range marks {
		wide := min(gtx.Dp(markMaxW), gtx.Dp(2*markInset+16+6)+w.win.labelWidth(gtx, m.Title, 12))
		if x+wide+gtx.Dp(markPitch) >= last {
			break
		}
		w.bookmarkButton(gtx, m, image.Rect(x, -1, x+wide, gtx.Dp(markH)-1))
		x += wide + gtx.Dp(markPitch)
		shown++
	}
	if shown < len(marks) {
		x := last + gtx.Dp(markPitch)
		if b.more.Clicked(gtx) {
			var rest []menuItem
			for _, m := range marks[shown:] {
				rest = append(rest, menuItem{label: strings.ReplaceAll(shortened(m.Title, 40), "&", "&&"), act: func(layout.Context) { w.navigate(m.URL, true) }})
			}
			w.win.menu.show(image.Pt(x, w.viewY+gtx.Dp(markH)), 0, rest)
		}
		w.win.iconButton(gtx, &b.more, image.Rect(x, -1, x+more, gtx.Dp(markH)-1), "overflow", 16, gtx.Dp(markH)/2, w.pal.bar, w.pal.icon, true)
	}
	return layout.Dimensions{Size: size}
}

func (w *Tab) bookmarkButton(gtx layout.Context, m settings.WebBookmark, r image.Rectangle) {
	b := w.win.marks.buttons[m.URL]
	if b == nil {
		b = &markButton{}
		w.win.marks.buttons[m.URL] = b
	}
	for {
		c, ok := b.click.Update(gtx)
		if !ok {
			break
		}
		switch {
		case c.Modifiers.Contain(key.ModShortcut):
			w.win.openTab(m.URL, c.Modifiers.Contain(key.ModShift))
		default:
			w.navigate(m.URL, true)
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.other, Kinds: pointer.Press | pointer.Release})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press {
			switch e.Buttons {
			case pointer.ButtonTertiary:
				w.win.openTab(m.URL, false)
			case pointer.ButtonSecondary:
				w.bookmarkMenu(m, e.Position.Round().Add(image.Pt(r.Min.X, w.viewY+r.Min.Y)))
			}
		}
	}
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	size := r.Size()
	gtx.Constraints = layout.Exact(size)
	b.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if b.click.Hovered() {
			rrect(gtx, size, size.Y/2, withAlpha(w.pal.ink, 0x18))
		}
		in, box := gtx.Dp(markInset), gtx.Dp(16)
		w.win.drawSite(gtx, &b.icon, w.win.barIcon(m.URL), image.Pt(in, (size.Y-box)/2), box)
		text := image.Rect(in+box+gtx.Dp(6), 0, size.X-in, size.Y)
		if b.full != m.Title || b.room != text.Dx() {
			b.full, b.room, b.name = m.Title, text.Dx(), w.win.elided(gtx, m.Title, text.Dx())
		}
		w.win.labelMid(gtx, b.name, 12, w.pal.dim, text)
		return layout.Dimensions{Size: size}
	})
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &b.other)
}

// bookmarkMenu is BookmarkContextMenuController's, for one bookmark.
func (w *Tab) bookmarkMenu(m settings.WebBookmark, at image.Point) {
	items := []menuItem{
		{label: "&Open in new tab", act: func(layout.Context) { w.win.openTab(m.URL, false) }},
		{label: "&Copy", line: true, act: func(gtx layout.Context) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(m.URL))})
		}},
		{label: "&Delete", line: true, act: func(layout.Context) {
			if w.win.IsBookmarked(m.URL) {
				w.win.toggleBookmark(m.URL, m.Title)
			}
		}},
		{label: "&Bookmark manager", line: true, act: func(layout.Context) { w.win.openTab(BookmarksURL, true) }},
	}
	for i := range items {
		items[i].label = menuCase(items[i].label)
	}
	w.win.menu.show(at, 0, items)
}
