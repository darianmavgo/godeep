package cliphist

import (
	"context"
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

// Tab selects the active view in the Clipboard History & Emoji Picker window.
type Tab int

const (
	TabHistory Tab = iota
	TabEmoji
)

// GioOptions wires the Clipboard History & Emoji Picker GioApp to its Store,
// clipboard copy callback, and window lifecycle.
type GioOptions struct {
	Store  *Store
	OnCopy func(text string)
	Close  func()
}

// GioApp is a dark-themed Gio desktop Clipboard History & Emoji Picker window.
type GioApp struct {
	th    *material.Theme
	opts  GioOptions
	store *Store

	tab       Tab
	query     string
	emojiCat  string
	selected  int
	status    string
	statusErr bool

	entries []Entry
	emojis  []Emoji

	searchEd     widget.Editor
	histTabBtn   widget.Clickable
	emojiTabBtn  widget.Clickable
	copyBtn      widget.Clickable
	pinBtn       widget.Clickable
	delBtn       widget.Clickable
	clearBtn     widget.Clickable
	catBtns      []widget.Clickable
	list         widget.List
	itemBtns     []widget.Clickable
}

// NewGioApp creates a Gio Clipboard History & Emoji Picker window.
func NewGioApp(th *material.Theme, opts GioOptions) *GioApp {
	st := opts.Store
	if st == nil {
		st = NewStore(nil)
	}
	a := &GioApp{
		th:       th,
		opts:     opts,
		store:    st,
		tab:      TabHistory,
		emojiCat: "All",
		selected: -1,
		catBtns:  make([]widget.Clickable, len(emojiCategories)),
	}
	a.searchEd.SingleLine = true
	a.searchEd.Submit = true
	a.list.Axis = layout.Vertical
	a.refresh()
	return a
}

// Tab returns the active tab (TabHistory or TabEmoji).
func (a *GioApp) Tab() Tab { return a.tab }

// SetTab switches between TabHistory and TabEmoji.
func (a *GioApp) SetTab(t Tab) {
	if a.tab == t {
		return
	}
	a.tab = t
	a.selected = -1
	a.list.Position = layout.Position{}
	a.refresh()
}

// SetQuery sets the search filter text and refreshes the active tab.
func (a *GioApp) SetQuery(q string) {
	a.query = q
	if a.searchEd.Text() != q {
		a.searchEd.SetText(q)
	}
	a.refresh()
}

// SetEmojiCategory sets the active emoji category filter.
func (a *GioApp) SetEmojiCategory(cat string) {
	a.emojiCat = cat
	a.refresh()
}

// HistoryEntries returns the currently visible clipboard history entries.
func (a *GioApp) HistoryEntries() []Entry {
	out := make([]Entry, len(a.entries))
	copy(out, a.entries)
	return out
}

// EmojiEntries returns the currently visible emoji entries.
func (a *GioApp) EmojiEntries() []Emoji {
	out := make([]Emoji, len(a.emojis))
	copy(out, a.emojis)
	return out
}

// Select sets the selected row index in the active tab.
func (a *GioApp) Select(idx int) {
	n := a.itemCount()
	if n == 0 {
		a.selected = -1
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	a.selected = idx
}

// Status returns the current status bar message.
func (a *GioApp) Status() string { return a.status }

// CopySelected copies the selected history entry or emoji via opts.OnCopy.
func (a *GioApp) CopySelected() bool {
	if a.tab == TabHistory {
		if a.selected < 0 || a.selected >= len(a.entries) {
			return false
		}
		text := a.entries[a.selected].Text
		a.copyText(text)
		return true
	}
	if a.selected < 0 || a.selected >= len(a.emojis) {
		return false
	}
	em := a.emojis[a.selected]
	a.copyText(em.Char)
	_, _ = a.store.Add(context.Background(), em.Char)
	a.status = fmt.Sprintf("copied %s (%s)", em.Char, em.Name)
	a.statusErr = false
	return true
}

// TogglePinSelected pins or unpins the selected clipboard history entry.
func (a *GioApp) TogglePinSelected() bool {
	if a.tab != TabHistory || a.selected < 0 || a.selected >= len(a.entries) {
		return false
	}
	id := a.entries[a.selected].ID
	pinned, found, err := a.store.TogglePin(context.Background(), id)
	if err != nil {
		a.status = err.Error()
		a.statusErr = true
		return false
	}
	if !found {
		return false
	}
	if pinned {
		a.status = fmt.Sprintf("pinned #%d", id)
	} else {
		a.status = fmt.Sprintf("unpinned #%d", id)
	}
	a.statusErr = false
	a.refresh()
	return true
}

// DeleteSelected removes the selected clipboard history entry.
func (a *GioApp) DeleteSelected() bool {
	if a.tab != TabHistory || a.selected < 0 || a.selected >= len(a.entries) {
		return false
	}
	id := a.entries[a.selected].ID
	found, err := a.store.Remove(context.Background(), id)
	if err != nil {
		a.status = err.Error()
		a.statusErr = true
		return false
	}
	if !found {
		return false
	}
	a.status = fmt.Sprintf("deleted #%d", id)
	a.statusErr = false
	a.refresh()
	return true
}

// ClearUnpinned removes all unpinned entries while keeping pinned entries.
func (a *GioApp) ClearUnpinned() {
	if err := a.store.Clear(context.Background()); err != nil {
		a.status = err.Error()
		a.statusErr = true
		return
	}
	a.status = "cleared unpinned history"
	a.statusErr = false
	a.refresh()
}

func (a *GioApp) copyText(text string) {
	if a.opts.OnCopy != nil {
		a.opts.OnCopy(text)
	}
	preview := strings.ReplaceAll(text, "\n", "↵")
	if len(preview) > 40 {
		preview = preview[:37] + "..."
	}
	a.status = "copied: " + preview
	a.statusErr = false
}

func (a *GioApp) itemCount() int {
	if a.tab == TabHistory {
		return len(a.entries)
	}
	return len(a.emojis)
}

func (a *GioApp) refresh() {
	a.entries = a.store.Search(a.query)
	a.emojis = SearchEmoji(a.query, a.emojiCat)
	n := a.itemCount()
	if n == 0 {
		a.selected = -1
	} else if a.selected < 0 || a.selected >= n {
		a.selected = 0
	}
}

// Layout draws one frame of the Clipboard History & Emoji Picker window.
func (a *GioApp) Layout(gtx layout.Context) layout.Dimensions {
	if a.handleKeys(gtx) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	for {
		ev, ok := a.searchEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			a.CopySelected()
		}
	}
	if q := a.searchEd.Text(); q != a.query {
		a.query = q
		a.refresh()
	}

	if a.histTabBtn.Clicked(gtx) {
		a.SetTab(TabHistory)
	}
	if a.emojiTabBtn.Clicked(gtx) {
		a.SetTab(TabEmoji)
	}
	if a.copyBtn.Clicked(gtx) {
		a.CopySelected()
	}
	if a.pinBtn.Clicked(gtx) {
		a.TogglePinSelected()
	}
	if a.delBtn.Clicked(gtx) {
		a.DeleteSelected()
	}
	if a.clearBtn.Clicked(gtx) {
		a.ClearUnpinned()
	}
	for i, cat := range emojiCategories {
		if a.catBtns[i].Clicked(gtx) {
			a.SetEmojiCategory(cat)
		}
	}

	n := a.itemCount()
	for len(a.itemBtns) < n {
		a.itemBtns = append(a.itemBtns, widget.Clickable{})
	}
	for i := 0; i < n; i++ {
		if a.itemBtns[i].Clicked(gtx) {
			a.selected = i
			if a.tab == TabEmoji {
				a.CopySelected()
			}
		}
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutTopBar(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return clipHrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutControls(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return clipHrule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.layoutItems(gtx, look)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return clipHrule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutStatusBar(gtx, look)
		}),
	)
}

func (a *GioApp) handleKeys(gtx layout.Context) (closed bool) {
	event.Op(gtx.Ops, a)
	filters := []event.Filter{
		key.Filter{Name: key.NameUpArrow},
		key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NameReturn},
		key.Filter{Name: key.NameEnter},
		key.Filter{Name: key.NameEscape},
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
		case key.NameUpArrow:
			a.Select(a.selected - 1)
		case key.NameDownArrow:
			a.Select(a.selected + 1)
		case key.NameReturn, key.NameEnter:
			a.CopySelected()
		case key.NameEscape:
			if a.query != "" {
				a.SetQuery("")
			}
		case "W":
			if (ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl)) && a.opts.Close != nil {
				a.opts.Close()
				return true
			}
		}
	}
	return false
}

func (a *GioApp) layoutTopBar(gtx layout.Context, look style.Look) layout.Dimensions {
	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Button(a.th, &a.histTabBtn, "History")),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(panel.Button(a.th, &a.emojiTabBtn, "Emoji")),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				hint := "Search clipboard history…"
				if a.tab == TabEmoji {
					hint = "Search emoji by name or keyword…"
				}
				ed := material.Editor(a.th, &a.searchEd, hint)
				ed.TextSize = unit.Sp(12)
				ed.Color = look.Text
				ed.HintColor = look.Muted
				return ed.Layout(gtx)
			}),
		)
	})
}

func (a *GioApp) layoutControls(gtx layout.Context, look style.Look) layout.Dimensions {
	return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if a.tab == TabHistory {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(panel.Button(a.th, &a.copyBtn, "Copy")),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(panel.Button(a.th, &a.pinBtn, "Pin")),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(panel.Button(a.th, &a.delBtn, "Delete")),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(panel.Button(a.th, &a.clearBtn, "Clear Unpinned")),
			)
		}
		children := make([]layout.FlexChild, 0, len(emojiCategories)*2)
		for i, cat := range emojiCategories {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: 4}.Layout))
			}
			children = append(children, layout.Rigid(panel.Button(a.th, &a.catBtns[i], cat)))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (a *GioApp) layoutItems(gtx layout.Context, look style.Look) layout.Dimensions {
	if a.tab == TabHistory {
		if len(a.entries) == 0 {
			return layout.Center.Layout(gtx, panel.Line(a.th, 12, "No clipboard history entries", look.Muted))
		}
		return material.List(a.th, &a.list).Layout(gtx, len(a.entries), func(gtx layout.Context, i int) layout.Dimensions {
			e := a.entries[i]
			chosen := i == a.selected
			badge := "  "
			if e.Pinned {
				badge = "📌"
			}
			preview := strings.ReplaceAll(e.Text, "\n", " ↵ ")
			return panel.Row(gtx, a.th, &a.itemBtns[i], chosen, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(panel.Line(a.th, 12, badge, look.Accent)),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, panel.Line(a.th, 12, preview, look.Text)),
				)
			})
		})
	}

	if len(a.emojis) == 0 {
		return layout.Center.Layout(gtx, panel.Line(a.th, 12, "No matching emoji", look.Muted))
	}
	return material.List(a.th, &a.list).Layout(gtx, len(a.emojis), func(gtx layout.Context, i int) layout.Dimensions {
		em := a.emojis[i]
		chosen := i == a.selected
		return panel.Row(gtx, a.th, &a.itemBtns[i], chosen, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 16, em.Char)
					l.Color = look.Text
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 12, em.Name)
					l.Color = look.Text
					l.Font.Weight = font.Medium
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(panel.Line(a.th, 11, em.Category, look.Muted)),
			)
		})
	})
}

func (a *GioApp) layoutStatusBar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	summary := fmt.Sprintf("%d items", len(a.entries))
	if a.tab == TabEmoji {
		summary = fmt.Sprintf("%d emoji (%s)", len(a.emojis), a.emojiCat)
	}
	statusCol := style.Good
	if a.statusErr {
		statusCol = style.Bad
	}
	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Line(a.th, 11, summary, look.Text)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.status == "" {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
				}
				return layout.Inset{Left: 10}.Layout(gtx, panel.Line(a.th, 11, "· "+a.status, statusCol))
			}),
			layout.Rigid(panel.Line(a.th, 11, "Enter Copy · Esc Clear Search", look.Muted)),
		)
	})
}

func clipHrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
