package gomiumgio

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The toolbar's button for downloads and the list under it
// (chrome/browser/ui/views/download/bubble, chrome/browser/download/bubble).
// Not yet: files on their way, as their bytes aren't counted, and those that
// another window saved.

const (
	loadsShown  = time.Hour       // the button stays that long after the last file
	loadsActive = time.Minute     // it is marked that long, if nobody opened the list
	loadsPeek   = 5 * time.Second // a new file is shown that long without being asked
	loadsMost   = 100
	loadsHigh   = unit.Dp(450)
)

type loadRow struct {
	*downloadResult
	done         time.Time
	open, folder widget.Clickable
}

// loadList is a window's.
type loadList struct {
	rows  []*loadRow // the newest first
	last  time.Time
	fresh bool // nobody has looked since the last file

	open  bool
	peek  bool      // only the newest, for a moment
	until time.Time // when that ends: from when it is first drawn
	swept int       // how many of Profile.unlisted were heeded
	area  image.Rectangle

	btn, closeBtn, all widget.Clickable
	at                 map[string]image.Rectangle
	list               widget.List
}

// unlisted says which files were taken off the list of downloads, for the
// windows of a profile, which look at their next picture.
type unlisted struct {
	mu   sync.Mutex
	gone []func(*loadRow) bool
}

func (u *unlisted) add(gone func(*loadRow) bool) {
	u.mu.Lock()
	u.gone = append(u.gone, gone)
	u.mu.Unlock()
}

func (l *loadList) sweep(u *unlisted) {
	u.mu.Lock()
	news := u.gone[l.swept:]
	l.swept = len(u.gone)
	u.mu.Unlock()
	if len(news) == 0 {
		return
	}
	for _, gone := range news {
		l.rows = slices.DeleteFunc(l.rows, gone)
	}
	if l.last = (time.Time{}); len(l.rows) > 0 {
		l.last = l.rows[0].done
	} else {
		l.shut()
	}
}

// downloaded tells of a file that was saved or couldn't be. Of those that the
// person didn't allow nothing is said.
func (w *Tab) downloaded(res *downloadResult) {
	if res == nil || errors.Is(res.err, errDownloads) {
		return
	}
	w.noteDownload(res)
	l, now := &w.win.loads, time.Now()
	l.sweep(&w.win.profile.unlisted)
	if res.start.IsZero() {
		res.start = now
	}
	l.rows = slices.Insert(l.rows, 0, &loadRow{downloadResult: res, done: now})
	l.rows = l.rows[:min(len(l.rows), loadsMost)]
	l.last, l.fresh = now, true
	if !l.open || l.peek {
		l.open, l.peek, l.until = true, true, time.Time{}
	}
}

func (l *loadList) shut() { l.open, l.peek = false, false }

// buttonShown reports whether the toolbar has the button.
func (l *loadList) buttonShown(gtx layout.Context) bool {
	if l.open {
		return true
	}
	end := l.last.Add(loadsShown)
	if l.last.IsZero() || !gtx.Now.Before(end) {
		return false
	}
	gtx.Execute(op.InvalidateCmd{At: end})
	return true
}

// active reports whether the button is marked.
func (l *loadList) active(gtx layout.Context) bool {
	end := l.last.Add(loadsActive)
	if !l.fresh || !gtx.Now.Before(end) {
		return false
	}
	gtx.Execute(op.InvalidateCmd{At: end})
	return true
}

// name is what the file is called now, which may have a number in it.
func (r *loadRow) name() string {
	if r.path != "" {
		return r.path[strings.LastIndexAny(r.path, `/\`)+1:]
	}
	return r.filename
}

func (r *loadRow) status(files *FileManager, now time.Time) string {
	switch {
	case r.err != nil && r.why != "":
		return r.why
	case r.err != nil:
		return "Network error"
	case files != nil && files.Exists != nil && !files.Exists(r.path):
		return "Deleted"
	}
	return bytesize(r.size) + " • " + elapsed(now.Sub(r.done))
}

// elapsed is ui::TimeFormat's FORMAT_ELAPSED, and "Done" for the first minute.
func elapsed(d time.Duration) string {
	n, unit := int(d.Minutes()), "minute"
	switch {
	case d < time.Minute:
		return "Done"
	case d >= 24*time.Hour:
		n, unit = int(d.Hours()/24), "day"
	case d >= time.Hour:
		n, unit = int(d.Hours()), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s ago", n, unit)
}

// loadsEvents does what was clicked in the list and on its button.
func (w *Tab) loadsEvents(gtx layout.Context) {
	l := &w.win.loads
	l.sweep(&w.win.profile.unlisted)
	if l.btn.Clicked(gtx) {
		if l.open && !l.peek {
			l.shut()
		} else {
			l.open, l.peek, l.fresh = true, false, false
		}
	}
	if l.closeBtn.Clicked(gtx) {
		l.shut()
	}
	if l.all.Clicked(gtx) {
		l.shut()
		w.win.openTab(DownloadsURL, true)
	}
	for _, r := range l.rows {
		open, folder := r.open.Clicked(gtx), r.folder.Clicked(gtx)
		if !open && !folder || r.err != nil {
			continue
		}
		l.fresh = false
		l.shut()
		if err := w.openFile(r.name(), r.path, folder); err != nil {
			w.showActionToast(err.Error(), 4*time.Second)
		}
		return
	}
}

// loadsOverlay draws the list under the button.
func (w *Tab) loadsOverlay(gtx layout.Context) {
	l := &w.win.loads
	if !l.open {
		return
	}
	if l.peek {
		if r := l.rows[0]; l.until.IsZero() || r.open.Hovered() || r.folder.Hovered() {
			l.until = gtx.Now.Add(loadsPeek)
		}
		if !gtx.Now.Before(l.until) {
			l.shut()
			return
		}
		gtx.Execute(op.InvalidateCmd{At: l.until})
	}
	func() { // a press beside it closes it, and is still what it is there
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, l)
	}()
	right := gtx.Constraints.Max.X - gtx.Dp(23+2*toolPitch) + gtx.Dp(toolSize)/2
	l.area = w.bubbleAt(gtx, right-gtx.Dp(320), &l.at, 320, func(gtx layout.Context, width int, at map[string]image.Rectangle) int {
		if l.peek {
			w.loadRow(gtx, l.rows[0], image.Pt(0, gtx.Dp(8)), width, at)
			return gtx.Dp(8 + loadRowH + 8)
		}
		pad, y := gtx.Dp(20), gtx.Dp(12)
		w.win.labelMid(gtx, "Recent download history", 14, w.pal.ink, image.Rect(pad, y, width-gtx.Dp(48), y+gtx.Dp(28)))
		at["close"] = image.Rect(width-gtx.Dp(12+28), y, width-gtx.Dp(12), y+gtx.Dp(28))
		w.win.iconButton(gtx, &l.closeBtn, at["close"], "close", 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
		y += gtx.Dp(28 + 8)

		row := gtx.Dp(loadRowH)
		room := gtx.Constraints.Max.Y - gtx.Dp(barH) - y - gtx.Dp(60)
		high := max(row, min(len(l.rows)*row, gtx.Dp(loadsHigh), room))
		func() {
			defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
			gtx := gtx
			gtx.Constraints = layout.Exact(image.Pt(width, high))
			l.list.Axis = layout.Vertical
			from := y
			style := material.List(w.th, &l.list)
			style.AnchorStrategy = material.Overlay
			style.Layout(gtx, len(l.rows), func(gtx layout.Context, i int) layout.Dimensions {
				in := map[string]image.Rectangle{}
				w.loadRow(gtx, l.rows[i], image.Point{}, width, in)
				for k, r := range in {
					at[k] = r.Add(image.Pt(0, from+(i-l.list.Position.First)*row-l.list.Position.Offset))
				}
				return layout.Dimensions{Size: image.Pt(width, row)}
			})
		}()
		y += high
		hline(gtx, w.pal.rule, y+gtx.Dp(4), width)
		y += gtx.Dp(8)
		at["all"] = image.Rect(0, y, width, y+gtx.Dp(40))
		w.hoverRow(gtx, &l.all, at["all"], func(gtx layout.Context) {
			w.win.labelMid(gtx, "Full download history", 13, w.pal.ink, image.Rect(pad, 0, width-gtx.Dp(48), gtx.Dp(40)))
			drawIcon(gtx, "openinnew", image.Pt(width-pad-gtx.Dp(10), gtx.Dp(20)), gtx.Dp(20), w.pal.icon)
		})
		return y + gtx.Dp(40+8)
	})
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: l, Kinds: pointer.Press})
		if !ok {
			return
		}
		b := gtx.Dp(toolSize) / 2
		button := image.Rect(right-2*b, 0, right, gtx.Dp(barH))
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(l.area) && !e.Position.Round().In(button) {
			l.shut()
		}
	}
}

const loadRowH = unit.Dp(52)

// hoverRow draws a button as wide as a list, darker under the mouse.
func (w *Tab) hoverRow(gtx layout.Context, c *widget.Clickable, r image.Rectangle, draw func(gtx layout.Context)) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if c.Hovered() || gtx.Focused(c) {
			fill(gtx, withAlpha(w.pal.ink, 0x12), r.Size())
		}
		draw(gtx)
		return layout.Dimensions{Size: r.Size()}
	})
}

// loadRow draws a file: its name, how it is, and the button for its folder while
// the mouse is there. Where they are goes in at, by the file's name.
func (w *Tab) loadRow(gtx layout.Context, r *loadRow, at image.Point, width int, in map[string]image.Rectangle) {
	h, pad := gtx.Dp(loadRowH), gtx.Dp(20)
	box := image.Rectangle{Min: at, Max: at.Add(image.Pt(width, h))}
	name := r.name()
	in[name] = box
	files := w.opt.Files
	folder := r.err == nil && files != nil && files.Show != nil
	hover := r.open.Hovered() || r.folder.Hovered()
	end := width - pad
	btn := image.Rect(end-gtx.Dp(28), (h-gtx.Dp(28))/2, end, (h+gtx.Dp(28))/2)
	if folder && hover {
		end = btn.Min.X - gtx.Dp(8)
	}
	w.hoverRow(gtx, &r.open, box, func(gtx layout.Context) {
		drawIcon(gtx, "draft", image.Pt(pad+gtx.Dp(10), h/2), gtx.Dp(20), w.pal.icon)
		x := pad + gtx.Dp(20+12)
		func() { // with … if it is too long
			defer op.Offset(image.Pt(x, gtx.Dp(9))).Push(gtx.Ops).Pop()
			gtx := gtx
			gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, end-x), h)}
			l := material.Label(w.th, 13, name)
			l.Font, l.Color, l.MaxLines, l.WrapPolicy = prose, w.pal.ink, 1, text.WrapGraphemes
			l.Layout(gtx)
		}()
		col := w.pal.dim
		if r.err != nil {
			col = w.pal.code
		}
		w.win.labelMid(gtx, r.status(files, gtx.Now), 12, col, image.Rect(x, gtx.Dp(26), end, gtx.Dp(44)))
	})
	if folder {
		in[name+"/folder"] = btn.Add(at)
		if hover {
			w.win.iconButton(gtx, &r.folder, btn.Add(at), "folderopen", 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
		}
	}
}

func folderLabel() string {
	if runtime.GOOS == "darwin" {
		return "Show in Finder"
	}
	return "Show in folder"
}
