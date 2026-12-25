package gomiumgio

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The toolbar's button for downloads and the list under it
// (chrome/browser/ui/views/download/bubble, chrome/browser/download/bubble).
// Not yet: those that another window saved.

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
	hold, stop   widget.Clickable // while it is on its way
	again        widget.Clickable // when it failed
}

// going reports whether the file is still on its way.
func (r *loadRow) going() bool { return r.on != nil && r.err == nil && r.path == "" }

// high is how high its row is.
func (r *loadRow) high() unit.Dp {
	if r.going() {
		return loadRowH + 7
	}
	return loadRowH
}

// failed reports whether it should have come.
func (r *loadRow) failed() bool { return r.err != nil && !errors.Is(r.err, errCanceled) }

// retry reports whether it can be asked for again.
func (r *loadRow) retry() bool { return r.failed() && savable(r.downloadResult.again.URL) }

// loadList is a window's.
type loadList struct {
	rows  []*loadRow // the newest first
	last  time.Time
	fresh bool // nobody has looked since the last file

	open  bool
	peek  bool // only news, for a moment
	news  *loadRow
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
		l.rows = slices.DeleteFunc(l.rows, func(r *loadRow) bool { return !r.going() && gone(r) })
	}
	if l.peek && !slices.Contains(l.rows, l.news) {
		l.shut()
	}
	if l.last = (time.Time{}); len(l.rows) > 0 {
		l.last = l.rows[0].done
	} else {
		l.shut()
	}
}

// downloaded tells of a file that was saved or couldn't be, or that is on its way
// from now on. Of those that the person didn't allow nothing is said.
func (w *Tab) downloaded(res *downloadResult) {
	if res == nil || errors.Is(res.err, errDownloads) {
		return
	}
	l, now := &w.win.loads, time.Now()
	l.sweep(&w.win.profile.unlisted)
	if res.start.IsZero() {
		res.start = now
	}
	r := &loadRow{downloadResult: res, done: now}
	if !r.going() {
		w.noteDownload(res)
	} else {
		w.showAgain(DownloadsURL)
	}
	if i := slices.IndexFunc(l.rows, func(r *loadRow) bool { return res.on != nil && r.on == res.on }); i >= 0 {
		r = l.rows[i]
		r.downloadResult, r.done = res, now
	} else {
		l.rows = slices.Insert(l.rows, 0, r)
		l.rows = l.rows[:min(len(l.rows), loadsMost)]
	}
	l.last, l.fresh = now, true
	if r.going() || errors.Is(r.err, errCanceled) {
		return
	}
	if r.err == nil && r.on != nil && r.on.progress(now).opens {
		w.openRow(r, false)
		return
	}
	if !l.open || l.peek {
		l.open, l.peek, l.until, l.news = true, true, time.Time{}, r
	}
}

// showAgain loads the tabs again that show one of the browser's own pages: one that
// is on its way elsewhere, if it stays after all.
func (w *Tab) showAgain(page string) {
	for _, t := range w.win.tabs {
		switch {
		case t.currentURL() != page:
		case t.loading && !t.live:
			t.stale = true
		default:
			t.reload()
		}
	}
}

// going are the files on their way, and how much of them has come: below 0 if
// nobody knows.
func (l *loadList) going(now time.Time) (n int, part float32) {
	got, total := int64(0), int64(0)
	for _, r := range l.rows {
		if !r.going() {
			continue
		}
		n++
		p := r.on.progress(now)
		if p.total <= 0 {
			part = -1
		}
		got, total = got+p.got, total+p.total
	}
	if part == 0 && total > 0 {
		part = float32(float64(got) / float64(total))
	}
	return n, part
}

// loadsPace is how often the picture of a file on its way changes.
const loadsPace = 500 * time.Millisecond

func (l *loadList) shut() { l.open, l.peek = false, false }

// buttonShown reports whether the toolbar has the button.
func (l *loadList) buttonShown(gtx layout.Context) bool {
	if n, _ := l.going(gtx.Now); n > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(loadsPace)})
		return true
	}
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
	if n, _ := l.going(gtx.Now); n > 0 {
		return true
	}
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
	case r.going():
		return r.on.progress(now).bubble()
	case errors.Is(r.err, errCanceled):
		return whyCanceled
	case r.err != nil && r.why == "No file":
		return "File wasn’t available on site"
	case r.err != nil && r.why != "":
		return "Something went wrong"
	case r.err != nil:
		return "Check internet connection"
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
		hold, stop, again := r.hold.Clicked(gtx), r.stop.Clicked(gtx), r.again.Clicked(gtx)
		switch {
		case r.going() && stop:
			r.on.cancel()
		case r.going() && hold:
			r.on.pause(!r.on.progress(gtx.Now).paused)
		case r.going() && open:
			r.on.mu.Lock()
			r.on.opens = !r.on.opens
			r.on.mu.Unlock()
		case r.retry() && again:
			l.rows = slices.DeleteFunc(l.rows, func(o *loadRow) bool { return o == r })
			w.tryAgain(r.downloadResult.again)
			return
		case (open || folder) && r.err == nil && !r.going():
			l.fresh = false
			l.shut()
			w.openRow(r, folder)
			return
		}
	}
}

func (w *Tab) openRow(r *loadRow, folder bool) {
	if err := w.openFile(r.name(), r.path, folder); err != nil {
		w.showActionToast(err.Error(), 4*time.Second)
	}
}

// loadsOverlay draws the list under the button.
func (w *Tab) loadsOverlay(gtx layout.Context) {
	l := &w.win.loads
	if !l.open {
		return
	}
	if l.peek {
		if r := l.news; l.until.IsZero() || r.hovered() {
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
			w.loadRow(gtx, l.news, image.Pt(0, gtx.Dp(8)), width, at)
			return gtx.Dp(8 + l.news.high() + 8)
		}
		pad, y := gtx.Dp(20), gtx.Dp(12)
		w.win.labelMid(gtx, "Recent download history", 14, w.pal.ink, image.Rect(pad, y+gtx.Dp(3), width-gtx.Dp(48), y+gtx.Dp(31)))
		at["close"] = image.Rect(width-gtx.Dp(12+28), y, width-gtx.Dp(12), y+gtx.Dp(28))
		w.win.iconButton(gtx, &l.closeBtn, at["close"], "close", 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
		y += gtx.Dp(28 + 11)

		row, rows := gtx.Dp(loadRowH), 0
		for _, r := range l.rows {
			rows += gtx.Dp(r.high())
		}
		room := gtx.Constraints.Max.Y - gtx.Dp(barH) - y - gtx.Dp(60)
		high := max(row, min(rows, gtx.Dp(loadsHigh), room))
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
				above := from - l.list.Position.Offset
				for _, r := range l.rows[min(l.list.Position.First, i):i] {
					above += gtx.Dp(r.high())
				}
				for k, r := range in {
					at[k] = r.Add(image.Pt(0, above))
				}
				return layout.Dimensions{Size: image.Pt(width, gtx.Dp(l.rows[i].high()))}
			})
		}()
		y += high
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
			fill(gtx, w.win.shade(overRow), r.Size())
		}
		draw(gtx)
		return layout.Dimensions{Size: r.Size()}
	})
}

// loadRow draws a file: its name, how it is, and the button for its folder while
// the mouse is there. Where they are goes in at, by the file's name.
func (w *Tab) loadRow(gtx layout.Context, r *loadRow, at image.Point, width int, in map[string]image.Rectangle) {
	h, pad := gtx.Dp(loadRowH), gtx.Dp(20)
	box := image.Rectangle{Min: at, Max: at.Add(image.Pt(width, gtx.Dp(r.high())))}
	name := r.name()
	in[name] = box
	files := w.opt.Files
	folder := r.err == nil && files != nil && files.Show != nil
	hover, going := r.hovered(), r.going()
	folder = folder && !going
	end := width - pad
	btn := image.Rect(end-gtx.Dp(28), (h-gtx.Dp(28))/2, end, (h+gtx.Dp(28))/2)
	left := btn.Sub(image.Pt(gtx.Dp(28+8), 0))
	switch {
	case going && hover:
		end = left.Min.X - gtx.Dp(8)
	case folder && hover:
		end = btn.Min.X - gtx.Dp(8)
	case r.retry():
		btn = image.Rect(width-pad-gtx.Dp(87), gtx.Dp(5), width-pad, gtx.Dp(29))
		end = btn.Min.X
	}
	col, icon, dim := w.pal.icon, "draft", w.pal.dim
	if r.err != nil {
		icon = "downloadoff"
		if r.failed() {
			col = rgb(0xf2b8b5) // kColorSysError
			if w.pal.light {
				col = rgb(0xb3261e)
			}
			dim = col
		}
	}
	w.hoverRow(gtx, &r.open, box, func(gtx layout.Context) {
		drawIcon(gtx, icon, image.Pt(pad+gtx.Dp(10), h/2), gtx.Dp(20), col)
		x := pad + gtx.Dp(20+12)
		func() { // with … if it is too long
			defer op.Offset(image.Pt(x, gtx.Dp(9))).Push(gtx.Ops).Pop()
			gtx := gtx
			gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, end-x), h)}
			l := material.Label(w.th, 13, name)
			l.Font, l.Color, l.MaxLines, l.WrapPolicy = prose, w.pal.ink, 1, text.WrapGraphemes
			l.Layout(gtx)
		}()
		w.win.labelMid(gtx, r.status(files, gtx.Now), 12, dim, image.Rect(x, gtx.Dp(26), end, gtx.Dp(44)))
		if going {
			w.progressBar(gtx, image.Rect(pad, gtx.Dp(50), width-pad, gtx.Dp(53)), r.on.progress(gtx.Now))
		}
	})
	if going {
		in[name+"/hold"], in[name+"/cancel"] = left.Add(at), btn.Add(at)
		if hover {
			icon := "holding"
			if r.on.progress(gtx.Now).paused {
				icon = "resuming"
			}
			w.win.iconButton(gtx, &r.hold, left.Add(at), icon, 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
			w.win.iconButton(gtx, &r.stop, btn.Add(at), "canceling", 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
		}
	}
	if r.retry() {
		in[name+"/again"] = btn.Add(at)
		w.hoverRow(gtx, &r.again, btn.Add(at), func(gtx layout.Context) {
			defer op.Offset(image.Pt(gtx.Dp(16), gtx.Dp(3))).Push(gtx.Ops).Pop()
			w.win.weighed(gtx, "Try again", 13, font.Medium, w.pal.accent)
		})
	}
	if folder {
		in[name+"/folder"] = btn.Add(at)
		if hover {
			w.win.iconButton(gtx, &r.folder, btn.Add(at), "folderopen", 16, gtx.Dp(14), color.NRGBA{}, w.pal.icon, true)
		}
	}
}

func (r *loadRow) hovered() bool {
	return r.open.Hovered() || r.folder.Hovered() || r.hold.Hovered() || r.stop.Hovered() || r.again.Hovered()
}

// progressBar is views::ProgressBar: what has come over what is to come. Where
// nobody knows how much that is, a piece of it goes along.
func (w *Tab) progressBar(gtx layout.Context, r image.Rectangle, p progress) {
	fillRound(gtx, over(w.pal.bar, w.pal.ink, 0x33), r)
	done, part := r, p.part()
	if part < 0 {
		if p.paused {
			return
		}
		const round = 2 * time.Second
		at := float32(gtx.Now.UnixNano()%int64(round)) / float32(round)
		done.Min.X += int(float32(r.Dx()) * at * 0.75)
		done.Max.X = done.Min.X + r.Dx()/4
		gtx.Execute(op.InvalidateCmd{})
	} else {
		done.Max.X = r.Min.X + int(float32(r.Dx())*part)
	}
	col := w.pal.accent
	if p.paused {
		col = w.pal.dim
	}
	fillRound(gtx, col, done)
}

func fillRound(gtx layout.Context, col color.NRGBA, r image.Rectangle) {
	if !r.Empty() {
		paint.FillShape(gtx.Ops, col, clip.UniformRRect(r, r.Dy()/2).Op(gtx.Ops))
	}
}

// progressRing is DownloadProgressRing, around the arrow of the button.
func (w *Tab) progressRing(gtx layout.Context, mid image.Point, part float32) {
	c, rad := f32.Pt(float32(mid.X), float32(mid.Y)), float32(gtx.Metric.PxPerDp)*ringRadius
	ring := func(col color.NRGBA, sweep float64) {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(c.Sub(f32.Pt(0, rad)))
		p.ArcTo(c, c, float32(sweep*2*math.Pi))
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: gtx.Metric.PxPerDp * ringWidth}.Op())
	}
	back := w.pal.icon
	back.A = 0x33
	ring(back, 1)
	if part > 0 {
		ring(w.pal.accent, float64(min(part, 1)))
	}
}

func folderLabel() string {
	if runtime.GOOS == "darwin" {
		return "Show in Finder"
	}
	return "Show in folder"
}

// loadsBadge says how many files are on their way, beside the arrow: from two on
// (DownloadsImageBadge).
func (w *Tab) loadsBadge(gtx layout.Context, mid image.Point, n int) {
	if n < 2 {
		return
	}
	text, s := strconv.Itoa(n), gtx.Dp(toolSize)/2
	if n > 9 {
		text = "9+"
	}
	r := image.Rectangle{Min: mid, Max: mid.Add(image.Pt(s, s))}
	fillRound(gtx, w.pal.bar, r)
	x := r.Min.X + (s-w.win.labelWidth(gtx, text, 11))/2
	w.win.labelMid(gtx, text, 11, w.pal.accent, image.Rect(x, r.Min.Y, r.Max.X, r.Max.Y))
}

// DownloadProgressRing's.
const ringRadius, ringWidth = 9, 2
