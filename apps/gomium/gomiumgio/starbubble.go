package gomiumgio

import (
	"cmp"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/settings"
)

// The bubble under the star (chrome/browser/ui/views/bookmarks/
// bookmark_bubble_view.cc): the page is bookmarked at once, and here gets
// another name or folder, or loses its bookmark again.

const (
	starFolders = 5 // recently used ones that are offered by themselves
	starW       = unit.Dp(448)
	starPicture = unit.Dp(112)
)

// starBubble is a window's.
type starBubble struct {
	tab    *Tab // whose page it is about; nil: it isn't open
	url    string
	id     int64
	fresh  bool // it was bookmarked just now
	folder int64
	begun  bool // the name has the focus

	name                        widget.Editor
	done, remove, closeBtn, sel widget.Clickable
	icon                        tabIcon
	tag                         int
	at                          map[string]image.Rectangle
	area                        image.Rectangle
}

// star bookmarks the page of the tab if it isn't yet, and opens the bubble.
func (w *Tab) star() {
	b := &w.win.starred
	w.win.shutStar(true)
	at := strings.TrimSpace(w.currentURL())
	if at == "" || isBuiltInURL(at) {
		return
	}
	fresh := !w.IsBookmarked()
	if fresh && !w.ToggleBookmark() || w.win.markRoot == nil {
		return
	}
	var m *settings.WebBookmarkNode // GetMostRecentlyAddedUserNodeForURL
	for _, n := range w.win.markRoot.Marks() {
		if n.URL == at && (m == nil || n.Created > m.Created || n.Created == m.Created && n.ID > m.ID) {
			m = n
		}
	}
	if m == nil {
		return
	}
	_, in, _ := w.win.markRoot.Find(m.ID)
	*b = starBubble{tab: w, url: at, id: m.ID, fresh: fresh, folder: in.ID}
	b.name.SingleLine, b.name.Submit = true, true
	b.name.SetText(m.Title)
	b.name.SetCaret(0, b.name.Len())
}

// shutStar closes the bubble. With keep, what was changed in it counts, however
// it is closed.
func (w *Window) shutStar(keep bool) {
	b := &w.starred
	if b.tab == nil {
		return
	}
	b.tab = nil
	if !keep || w.markRoot == nil {
		return
	}
	title, folder, id := b.name.Text(), b.folder, b.id
	m, in, _ := w.markRoot.Find(id)
	if m == nil || m.Title == title && in.ID == folder {
		return
	}
	_ = w.editMarks(func(root *settings.WebBookmarkNode) error {
		m, in, i := root.Find(id)
		if m == nil {
			return errNoMark
		}
		m.Title = title
		if to, _, _ := root.Find(folder); to != nil && to.URL == "" && to != in {
			in.Children = slices.Delete(in.Children, i, i+1)
			to.Children = append(to.Children, m)
		}
		return nil
	})
	w.syncMarks()
}

// newMarksFolder is where a new bookmark goes: where the last one was put.
func newMarksFolder(root *settings.WebBookmarkNode) *settings.WebBookmarkNode {
	return recentFolders(root)[0]
}

// recentFolders are all folders, the one with the newest bookmark first. Those
// with none keep their order: the bar, the others.
func recentFolders(root *settings.WebBookmarkNode) []*settings.WebBookmarkNode {
	var all []*settings.WebBookmarkNode
	newest := map[*settings.WebBookmarkNode]int64{}
	var walk func(n *settings.WebBookmarkNode)
	walk = func(n *settings.WebBookmarkNode) {
		if n != root {
			all = append(all, n)
		}
		for _, c := range n.Children {
			if c.URL == "" {
				walk(c)
			} else {
				newest[n] = max(newest[n], c.Created)
			}
		}
	}
	walk(root)
	slices.SortStableFunc(all, func(a, b *settings.WebBookmarkNode) int { return cmp.Compare(newest[b], newest[a]) })
	return all
}

// folderItems is the menu of folders.
func (w *Window) folderItems() []menuItem {
	b := &w.starred
	pick := func(n *settings.WebBookmarkNode, label string) menuItem {
		id := n.ID
		return menuItem{label: label, own: true, check: true, on: id == b.folder, act: func(gtx layout.Context) {
			b.folder = id
			gtx.Execute(key.FocusCmd{Tag: &b.name})
		}}
	}
	all := recentFolders(w.markRoot)
	var items []menuItem
	for i, n := range all { // the bar, the others and the one it is in are always there
		if i < starFolders || n.ID == settings.BookmarksBar || n.ID == settings.OtherBookmarks || n.ID == b.folder {
			items = append(items, pick(n, n.Title))
		}
	}
	if len(items) < len(all) {
		items = append(items, menuItem{label: "Choose another folder...", line: true, sub: func() (items []menuItem) {
			var walk func(n *settings.WebBookmarkNode, deep int)
			walk = func(n *settings.WebBookmarkNode, deep int) {
				for _, c := range n.Children {
					if c.URL == "" {
						items = append(items, pick(c, strings.Repeat("    ", deep)+c.Title))
						walk(c, deep+1)
					}
				}
			}
			walk(w.markRoot, 0)
			return items
		}})
	}
	return items
}

// starOverlay draws the bubble and does what is clicked in it.
func (w *Tab) starOverlay(gtx layout.Context) {
	b := &w.win.starred
	if b.tab == nil {
		return
	}
	page := func() { gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag}) }
	if b.tab != w || strings.TrimSpace(w.currentURL()) != b.url || !w.IsBookmarked() {
		w.win.shutStar(true)
		return
	}
	if !b.begun {
		b.begun = true
		gtx.Execute(key.FocusCmd{Tag: &b.name})
	}
	menu := len(w.win.menu.items) > 0
	shut := b.done.Clicked(gtx) || b.closeBtn.Clicked(gtx)
	for {
		ev, ok := b.name.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			shut = true
		}
	}
	if b.remove.Clicked(gtx) {
		id := b.id
		w.win.shutStar(false)
		_ = w.win.editMarks(func(root *settings.WebBookmarkNode) error {
			if _, in, i := root.Find(id); in != nil {
				in.Children = slices.Delete(in.Children, i, i+1)
			}
			return nil
		})
		w.win.syncMarks()
		page()
		return
	}
	if shut {
		w.win.shutStar(true)
		page()
		return
	}
	if b.sel.Clicked(gtx) {
		r := b.at["folder"]
		w.win.menu.show(image.Pt(r.Min.X, r.Max.Y+gtx.Dp(stripH)), 0, w.win.folderItems())
		w.win.menu.still = func() bool { return b.tab == w }
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		o := w.omni.rect
		button := image.Rect(o.Max.X-gtx.Dp(8+24), o.Min.Y, o.Max.X-gtx.Dp(8), o.Max.Y) // it closes it by itself
		if e, ok := ev.(pointer.Event); ok && !menu && !e.Position.Round().In(b.area) && !e.Position.Round().In(button) {
			w.win.shutStar(true)
			return
		}
	}
	func() { // a press beside it closes it, and is still what it is there
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &b.tag)
	}()
	b.area = w.bubbleAt(gtx, w.omni.rect.Max.X-gtx.Dp(starW), &b.at, starW, w.starInside)
}

func (w *Tab) starInside(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	b := &w.win.starred
	pad := gtx.Dp(16)
	pic := gtx.Dp(starPicture)
	box := image.Rect(pad, pad, pad+pic, pad+pic)
	st := op.Offset(box.Min).Push(gtx.Ops)
	rrect(gtx, box.Size(), gtx.Dp(8), w.pal.ruleStrong)
	in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	rrect(gtx, box.Size().Sub(image.Pt(2, 2)), gtx.Dp(8)-1, w.pal.page)
	in.Pop()
	w.win.drawSite(gtx, &b.icon, w.web.icon(), image.Pt((pic-gtx.Dp(16))/2, (pic-gtx.Dp(16))/2), gtx.Dp(16))
	st.Pop()

	x := box.Max.X + pad
	title := "Edit bookmark"
	if b.fresh {
		title = "Bookmark added"
	}
	y := pad
	btn := gtx.Dp(28)
	w.win.labelMid(gtx, title, 16, w.pal.ink, image.Rect(x, y, width-pad-btn, y+btn))
	at["close"] = image.Rect(width-gtx.Dp(10)-btn, y, width-gtx.Dp(10), y+btn)
	w.win.iconButton(gtx, &b.closeBtn, at["close"], "close", 16, btn/2, color.NRGBA{}, w.pal.icon, true)
	y += btn + gtx.Dp(12)

	fieldX := x + max(w.win.labelWidth(gtx, "Name", 13), w.win.labelWidth(gtx, "Folder", 13)) + gtx.Dp(16)
	h := gtx.Dp(36)
	row := func(label string) image.Rectangle {
		w.win.labelMid(gtx, label, 13, w.pal.ink, image.Rect(x, y, fieldX, y+h))
		r := image.Rect(fieldX, y, width-pad, y+h)
		y += h + gtx.Dp(12)
		return r
	}
	at["name"] = row("Name")
	w.lineField(gtx, &b.name, at["name"])
	at["folder"] = row("Folder")
	r := at["folder"]
	func() {
		defer op.Offset(r.Min).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(r.Size())
		b.sel.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			line, thick := w.pal.ruleStrong, 1
			if gtx.Focused(&b.sel) {
				line, thick = w.pal.accent, gtx.Dp(2)
			}
			w.outlined(gtx, r.Size(), line, thick)
			if b.sel.Hovered() {
				rrect(gtx, r.Size(), gtx.Dp(8), withAlpha(w.pal.ink, 0x12))
			}
			name := ""
			if n, _, _ := w.win.markRoot.Find(b.folder); n != nil {
				name = n.Title
			}
			w.win.labelMid(gtx, name, 13, w.pal.ink, image.Rect(gtx.Dp(10), 0, r.Dx()-gtx.Dp(32), h))
			drawIcon(gtx, "arrowdown", image.Pt(r.Dx()-gtx.Dp(18), h/2), gtx.Dp(16), w.pal.icon)
			return layout.Dimensions{Size: r.Size()}
		})
	}()

	y += gtx.Dp(4)
	bg, ink := w.tonal()
	wide := func(s string) int { return w.win.labelWidth(gtx, s, 13) + gtx.Dp(32) }
	first, second := wide("Done"), wide("Remove")
	right := width - pad
	done, remove := image.Rect(right-first-gtx.Dp(8)-second, y, right-gtx.Dp(8)-second, y+h), image.Rect(right-second, y, right, y+h)
	if onMac {
		done, remove = image.Rect(right-first, y, right, y+h), image.Rect(right-first-gtx.Dp(8)-second, y, right-first-gtx.Dp(8), y+h)
	}
	w.textButton(gtx, &b.done, done, "Done", w.pal.accent, w.pal.onAccent())
	w.textButton(gtx, &b.remove, remove, "Remove", bg, ink)
	at["done"], at["remove"] = done, remove
	return y + h + pad
}

// outlined draws the box of a field.
func (w *Tab) outlined(gtx layout.Context, size image.Point, line color.NRGBA, thick int) {
	rrect(gtx, size, gtx.Dp(8), line)
	defer op.Offset(image.Pt(thick, thick)).Push(gtx.Ops).Pop()
	rrect(gtx, size.Sub(image.Pt(2*thick, 2*thick)), gtx.Dp(8)-thick, w.pal.page)
}

// lineField draws a field for one line of text at r.
func (w *Tab) lineField(gtx layout.Context, field *widget.Editor, r image.Rectangle) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	line, thick := w.pal.ruleStrong, 1
	if gtx.Focused(field) {
		line, thick = w.pal.accent, gtx.Dp(2)
	}
	w.outlined(gtx, r.Size(), line, thick)
	gtx.Constraints = layout.Exact(r.Size())
	layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			e := material.Editor(w.th, field, "")
			e.Font, e.TextSize = prose, 13
			e.Color, e.SelectionColor = w.pal.ink, withAlpha(w.pal.accent, 0x60)
			return e.Layout(gtx)
		})
	})
}
