package sh

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"github.com/darianmavgo/puremedia/pic"
	"godeep/pkg/settings"
)

// Files is godeep's Finder: volumes at the left, a directory at the right.
// Its keys are the Finder's: Return renames, Cmd+O or Cmd+Down opens,
// Cmd+Up goes up, Cmd+[ back, Cmd+Delete trashes, Shift+Cmd+N makes a
// folder, Space shows what is in a file. Files can be dragged to another
// folder, another Files window or a terminal.

func init() {
	builtins["files"] = builtin{"files [PATH]: the Files window (file manager) on a directory", filesCmd}
}

const filesTitle = "Files"

func filesCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: files [PATH]")
	}
	if env.OpenGio == nil {
		return fmt.Errorf("files needs the desktop")
	}
	p := "."
	if len(args) == 1 {
		p = args[0]
	}
	vol, rel, root, err := resolveShellPath(env, p)
	if err != nil {
		return err
	}
	at := "/"
	if !root {
		at = vfs.FormatPath(vol, rel)
	}
	return env.OpenGio(ctx, filesTitle, newFilesApp(env, at, env.desk))
}

// openFiles opens a Files window on p: a directory, or a file to show.
func (dk *desktop) openFiles(_ context.Context, p string) {
	_ = dk.openGioApp(filesTitle, newFilesApp(dk.env, p, dk))
}

const (
	inTrash = "trash:" // the place that isn't a directory

	fBarH  = 64 // dp: the title and buttons, down to the list's card
	fHeadH = 34 // the card's column titles
	fRowH  = 30
	fSideW = style.SideWidth
	fPad   = style.PageInset // the card from the window's edges
)

type sideItem struct {
	path   string // "", inTrash, "/Documents", "/Volumes/...", etc.
	label  string // display name or section title ("Favorites", "Locations")
	header bool   // non-clickable section header
	badge  string // "", "RO", or "RW"
	trash  bool
	dir    bool
	disk   bool
}

type fileRow struct {
	name string
	dir  bool
	size int64
	mod  time.Time
	from string // in the trash: where it was
	tr   settings.Trashed
}

type filesApp struct {
	env   Env
	dk    *desktop // nil: none (tests)
	th    *material.Theme
	close func()
	ctx   context.Context
	win   *wm.Window
	p     *proc.Proc
	wake  chan struct{}
	done  chan func() // results of work, run on the frame's goroutine
	menu  chan string // a right-click menu's chosen action (filesMenu)

	at    string // a directory, "/" (the volumes) or inTrash
	back  []string
	rows  []fileRow
	sel   map[string]bool
	cur   int // the row the keys move from
	note  string
	bad   bool // note is an error
	busy  int
	ready bool
	px    int // pixels per dp
	bodyH int // pixels of the list, as last drawn
	sort  int // 0 name, 1 size, 2 changed
	rev   bool

	side     []sideItem // sidebar sections and places
	list     widget.List
	backB    widget.Clickable
	upB      widget.Clickable
	newB     widget.Clickable
	trashB   widget.Clickable
	restoreB widget.Clickable
	wallB    widget.Clickable
	headB    [3]widget.Clickable

	renaming string
	nameEd   widget.Editor

	listTag, sideTag, peekTag bool // their addresses are event tags
	press                     image.Point
	pressed                   bool
	lastRow                   int
	lastAt                    time.Duration

	peek      string // the file shown by Space
	peekText  string
	peekImg   paint.ImageOp
	peekSize  image.Point
	peekFirst string // shown once the directory is listed

	playB widget.Clickable

	tabs        []fileTab
	tabIdx      int
	tabClicks   []widget.Clickable
	tabAddB     widget.Clickable
	tabCloseB   widget.Clickable
	viewMode    int
	viewB       [3]widget.Clickable
	infoOn      bool
	infoB       widget.Clickable
	infoCloseB  widget.Clickable
	gotoOn      bool
	gotoFocus   bool
	gotoEd      widget.Editor
	crumbClicks []widget.Clickable
	gridList    widget.List
	gridClicks  []widget.Clickable
	parentList  widget.List
	parentClicks []widget.Clickable

	pick *filePick // it is a dialog to choose files (choosefiles.go)
}

func newFilesApp(env Env, at string, dk *desktop) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &filesApp{env: env, dk: dk, th: th, close: close, at: at, sel: map[string]bool{}, lastRow: -1,
			wake: make(chan struct{}, 1), done: make(chan func(), 16), menu: make(chan string, 1), ctx: context.Background()}
		a.list.Axis = layout.Vertical
		a.nameEd.SingleLine, a.nameEd.Submit = true, true
		a.gotoEd.SingleLine, a.gotoEd.Submit = true, true
		return a
	}
}

func (a *filesApp) Closed() {
	if a.pick != nil {
		a.pick.says(nil)
	}
}

// Window is the app's window and its lifetime.
func (a *filesApp) Window(ctx context.Context, p *proc.Proc, w *wm.Window) {
	a.ctx, a.p, a.win = ctx, p, w
}
func (a *filesApp) Wake() <-chan struct{} { return a.wake }

func (a *filesApp) full(name string) string {
	if a.at == "/" {
		return vfs.MountPoint(name)
	}
	return a.at + "/" + name
}

func (a *filesApp) fail(err error) {
	if err != nil {
		a.note, a.bad = err.Error(), true
	}
}

// work runs what may take long away from the window's goroutine; then runs
// on it.
func (a *filesApp) work(what string, f func(context.Context) error, then func()) {
	a.busy++
	a.note, a.bad = what, false
	end := func(err error) {
		a.done <- func() {
			a.busy--
			a.note = ""
			a.reload()
			if err != nil {
				a.fail(err)
			} else if then != nil {
				then()
			}
		}
		select {
		case a.wake <- struct{}{}:
		default:
		}
	}
	if a.p == nil || !a.p.Go(func(context.Context) { end(f(a.ctx)) }) {
		end(f(a.ctx))
	}
}

// goTo shows another place.
func (a *filesApp) goTo(p string) {
	if p != a.at {
		a.back = append(a.back, a.at)
	}
	a.show(p)
}

func (a *filesApp) show(p string) {
	a.at, a.sel, a.cur, a.note, a.renaming, a.peek = p, map[string]bool{}, 0, "", "", ""
	a.list.ScrollTo(0)
	a.reload()
}

func (a *filesApp) goBack() {
	if n := len(a.back); n > 0 {
		p := a.back[n-1]
		a.back = a.back[:n-1]
		a.show(p)
	}
}

func (a *filesApp) goUp() {
	switch {
	case a.at == "/":
	case a.at == inTrash || strings.Count(a.at, "/") == 1 || path.Dir(a.at) == "/Volumes":
		a.goTo("/")
	default:
		was := path.Base(a.at)
		a.goTo(path.Dir(a.at))
		a.choose(was)
	}
}

// choose selects the row named name alone.
func (a *filesApp) choose(name string) {
	for i, r := range a.rows {
		if r.name == name {
			a.sel, a.cur = map[string]bool{name: true}, i
			a.list.ScrollTo(max(0, i-8))
		}
	}
}

// reload reads the place again, keeping what is selected.
func (a *filesApp) reload() {
	rows, err := a.read()
	if err != nil {
		a.fail(err)
	}
	a.rows = rows
	a.order()
	a.side = buildSidebar(a.ctx, a.env)
	if a.pick != nil {
		a.side = slices.DeleteFunc(a.side, func(it sideItem) bool { return it.trash })
	}
	a.cur = min(a.cur, max(0, len(rows)-1))
}

func isFavoriteVolume(name string) bool {
	return name == "Documents" || name == "GODEEPDATA" || vfs.IsRootVolume(name)
}

func buildSidebar(ctx context.Context, env Env) []sideItem {
	vols := userVolumes(ctx, env)
	var favDocs, favData []sideItem
	var favOther, locs []sideItem
	for _, v := range vols {
		mp := vfs.MountPoint(v)
		if isFavoriteVolume(v) {
			it := sideItem{path: mp, label: v, dir: v == "Documents", disk: v != "Documents"}
			switch v {
			case "Documents":
				favDocs = append(favDocs, it)
			case "GODEEPDATA":
				favData = append(favData, it)
			default:
				favOther = append(favOther, it)
			}
			continue
		}
		badge := "RO"
		if env.FS != nil {
			if vol, err := env.FS.Open(ctx, v); err == nil && vfs.IsWritable(vol) {
				badge = "RW"
			}
		}
		locs = append(locs, sideItem{
			path:  mp,
			label: v,
			badge: badge,
			disk:  true,
		})
	}
	slices.SortFunc(favOther, func(a, b sideItem) int {
		return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
	})
	slices.SortFunc(locs, func(a, b sideItem) int {
		return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
	})

	side := make([]sideItem, 0, len(vols)+3)
	side = append(side, sideItem{label: "Favorites", header: true})
	side = append(side, favDocs...)
	side = append(side, favData...)
	side = append(side, favOther...)
	side = append(side, sideItem{path: inTrash, label: "Trash", trash: true})
	if len(locs) > 0 {
		side = append(side, sideItem{label: "Locations", header: true})
		side = append(side, locs...)
	}
	return side
}

func (a *filesApp) read() ([]fileRow, error) {
	var rows []fileRow
	switch a.at {
	case "/":
		for _, v := range userVolumes(a.ctx, a.env) {
			rows = append(rows, fileRow{name: v, dir: true})
		}
		return rows, nil
	case inTrash:
		all, err := trashed(a.ctx, a.env)
		for _, t := range all {
			rows = append(rows, fileRow{name: path.Base(t.Stored), dir: t.Dir, size: t.Size, mod: t.Trashed,
				from: path.Dir(vfs.FormatPath(t.Volume, t.Path)), tr: t})
		}
		return rows, err
	}
	v, rel, err := openPath(a.ctx, a.env, a.at)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(v, rel)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") {
			continue // hidden, as in the Finder
		}
		r := fileRow{name: n, dir: e.IsDir()}
		if fi, err := e.Info(); err == nil {
			r.size, r.mod = fi.Size(), fi.ModTime()
		}
		if e.Type()&fs.ModeSymlink != 0 { // a link to a directory opens as one
			if fi, err := fs.Stat(v, path.Join(rel, n)); err == nil {
				r.dir = fi.IsDir()
			}
		}
		if a.pick != nil && !r.dir && !a.pick.takes(n) {
			continue
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func (a *filesApp) order() {
	slices.SortStableFunc(a.rows, func(x, y fileRow) int {
		c := 0
		switch a.sort {
		case 1:
			c = int(min(max(y.size-x.size, -1), 1))
		case 2:
			c = y.mod.Compare(x.mod)
		}
		if c == 0 {
			c = strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
		}
		if a.rev {
			c = -c
		}
		return c
	})
}

func (a *filesApp) chosen() []fileRow {
	var out []fileRow
	for _, r := range a.rows {
		if a.sel[r.name] {
			out = append(out, r)
		}
	}
	return out
}

func (a *filesApp) chosenPaths() []string {
	var out []string
	for _, r := range a.chosen() {
		out = append(out, a.full(r.name))
	}
	return out
}

func (a *filesApp) open() {
	if a.pick != nil {
		a.choosePicked()
		return
	}
	for _, r := range a.chosen() {
		switch p := a.full(r.name); {
		case a.at == inTrash:
			a.note, a.bad = "Put it back first.", false
		case r.dir:
			a.goTo(p)
			return
		case isPicture(p):
			a.look(r)
			return
		case a.dk != nil:
			a.dk.openPath(a.dk.ctx, p, false)
		}
	}
}

func (a *filesApp) trash() {
	if a.at == inTrash {
		rows := a.chosen()
		if len(rows) == 0 {
			a.work("Emptying the trash…", func(ctx context.Context) error { _, err := emptyTrash(ctx, a.env); return err }, nil)
			return
		}
		a.work("Deleting…", func(ctx context.Context) error {
			for _, r := range rows {
				if err := deleteTrash(ctx, a.env, r.tr); err != nil {
					return err
				}
			}
			return nil
		}, nil)
		return
	}
	a.trashPaths(a.chosenPaths())
}

func (a *filesApp) trashPaths(ps []string) {
	if len(ps) == 0 || a.at == "/" {
		return
	}
	a.work("Moving to the trash…", func(ctx context.Context) error {
		for _, p := range ps {
			if err := trashPath(ctx, a.env, p); err != nil {
				return err
			}
		}
		return nil
	}, nil)
}

func (a *filesApp) restore() {
	rows := a.chosen()
	if a.at != inTrash || len(rows) == 0 {
		return
	}
	a.work("Putting back…", func(ctx context.Context) error {
		for _, r := range rows {
			if _, err := restoreTrash(ctx, a.env, r.tr); err != nil {
				return err
			}
		}
		return nil
	}, nil)
}

func (a *filesApp) startRename(gtx layout.Context) {
	rows := a.chosen()
	if len(rows) != 1 || a.at == "/" || a.at == inTrash {
		return
	}
	n := rows[0].name
	a.renaming = n
	a.nameEd.SetText(n)
	end := len([]rune(strings.TrimSuffix(n, path.Ext(n))))
	if rows[0].dir || end == 0 {
		end = len([]rune(n))
	}
	a.nameEd.SetCaret(end, 0)
	gtx.Execute(key.FocusCmd{Tag: &a.nameEd})
}

func (a *filesApp) endRename(gtx layout.Context, keep bool) {
	was, name := a.renaming, a.nameEd.Text()
	if was == "" {
		return
	}
	a.renaming = ""
	gtx.Execute(key.FocusCmd{})
	if !keep {
		return
	}
	p, err := renamePath(a.ctx, a.env, a.full(was), name)
	a.reload()
	if err != nil {
		a.fail(err)
		a.choose(was)
		return
	}
	a.choose(path.Base(p))
}

func (a *filesApp) makeFolder(gtx layout.Context) {
	if a.at == "/" || a.at == inTrash {
		return
	}
	p, err := newFolder(a.ctx, a.env, a.at)
	if err != nil {
		a.fail(err)
		return
	}
	a.reload()
	a.choose(path.Base(p))
	a.startRename(gtx)
}

// placeAll moves or copies paths into dir.
func (a *filesApp) placeAll(ps []string, dir string, copyIt bool) {
	if dir == inTrash {
		a.trashPaths(ps)
		return
	}
	if dir == "/" || len(ps) == 0 {
		return
	}
	last := ""
	a.work(fmt.Sprintf("Placing %d…", len(ps)), func(ctx context.Context) error {
		for _, p := range ps {
			to, err := place(ctx, a.env, p, dir, copyIt)
			if err != nil {
				return err
			}
			last = to
		}
		return nil
	}, func() {
		if dir == a.at {
			a.choose(path.Base(last))
		}
	})
}

// Drop takes files dropped on the window: into the folder or place under
// the pointer, else into the one shown.
func (a *filesApp) Drop(d wm.Drop) bool {
	if a.pick != nil {
		return false
	}
	if len(d.Paths) == 0 {
		return true
	}
	dir := a.at
	if p, ok := a.sideAt(d.At); ok {
		dir = p
	} else if i := a.rowAt(d.At); i >= 0 && a.rows[i].dir && a.at != inTrash {
		dir = a.full(a.rows[i].name)
	}
	if a.win != nil && d.From == a.win && dir == a.at && !d.Copy || slices.Contains(d.Paths, dir) {
		return true // let go where it was
	}
	a.placeAll(d.Paths, dir, d.Copy)
	return true
}

// rowAt is the row at a point of the window, or -1.
func (a *filesApp) rowAt(p image.Point) int {
	s := a.scale()
	y := p.Y - (fBarH+fHeadH)*s
	if p.X < (fSideW+fPad)*s || y < 0 || a.bodyH > 0 && y >= a.bodyH {
		return -1
	}
	return a.rowIn(y)
}

// rowIn is the row y pixels below the top of the list.
func (a *filesApp) rowIn(y int) int {
	i := a.list.Position.First + (y+a.list.Position.Offset)/(fRowH*a.scale())
	if i < 0 || i >= len(a.rows) {
		return -1
	}
	return i
}

func (a *filesApp) sideAt(p image.Point) (string, bool) {
	s := a.scale()
	i := (p.Y - 10*s) / (fRowH * s)
	if p.X >= fSideW*s || p.Y < 10*s || i < 0 || i >= len(a.side) {
		return "", false
	}
	it := a.side[i]
	if it.header || it.path == "" {
		return "", false
	}
	return it.path, true
}

func (a *filesApp) scale() int {
	if a.px > 0 {
		return a.px
	}
	return 1
}

// look shows what is in a file.
func (a *filesApp) look(r fileRow) {
	a.peek, a.peekText, a.peekSize = r.name, "", image.Point{}
	if r.dir {
		a.peekText = "A folder"
		return
	}
	var data []byte
	p := a.full(r.name)
	if a.at == inTrash {
		p = vfs.FormatPath(r.tr.Volume, r.tr.Stored)
	}
	v, rel, err := openPath(a.ctx, a.env, p)
	if err == nil {
		var f fs.File
		if f, err = v.Open(rel); err == nil {
			limit := int64(64 << 10)
			if isPicture(r.name) {
				limit = 64 << 20
			}
			data, err = io.ReadAll(io.LimitReader(f, limit))
			f.Close()
		}
	}
	if err != nil {
		a.peekText = err.Error()
		return
	}
	if isPicture(r.name) {
		c, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err == nil && c.Width*c.Height > 100<<20 {
			err = fmt.Errorf("a picture of %d × %d is too large to show", c.Width, c.Height)
		}
		var img image.Image
		if err == nil {
			img, _, err = pic.Decode(data)
		}
		if err != nil {
			a.peekText = err.Error()
			return
		}
		a.peekSize, a.peekImg = img.Bounds().Size(), paint.NewImageOp(img)
		return
	}
	if isMediaFile(r.name) {
		a.peekText = fmt.Sprintf("Media file: %s (%s)\nModified: %s\n\nClick Open in Player to play.", r.name, size(r.size), r.mod.In(deskZone()).Format("2 Jan 2006 15:04"))
		return
	}
	if isSQLiteFile(r.name) {
		a.peekText = fmt.Sprintf("SQLite database: %s (%s)\nModified: %s\n\nOpen with `sqliter %s` to browse tables.", r.name, size(r.size), r.mod.In(deskZone()).Format("2 Jan 2006 15:04"), a.full(r.name))
		return
	}
	if bytes.IndexByte(data, 0) >= 0 {
		a.peekText = fmt.Sprintf("Not text: %s bytes, changed %s", size(r.size), r.mod.In(deskZone()).Format("2 Jan 2006 15:04"))
		return
	}
	a.peekText = strings.ToValidUTF8(strings.ReplaceAll(string(data), "\t", "    "), "�")
}

// keys handles the window's keys while no name is being typed.
func (a *filesApp) keys(gtx layout.Context) {
	filters := []event.Filter{key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameSpace},
		key.Filter{Name: key.NameUpArrow, Optional: key.ModCommand | key.ModShift}, key.Filter{Name: key.NameDownArrow, Optional: key.ModCommand | key.ModShift},
		key.Filter{Name: key.NameDeleteBackward, Required: key.ModCommand}, key.Filter{Name: "[", Required: key.ModCommand},
		key.Filter{Name: "O", Required: key.ModCommand}, key.Filter{Name: "A", Required: key.ModCommand},
		key.Filter{Name: "C", Required: key.ModCommand}, key.Filter{Name: "V", Required: key.ModCommand},
		key.Filter{Name: "N", Required: key.ModCommand | key.ModShift},
		key.Filter{Name: "T", Required: key.ModCommand}, key.Filter{Name: "W", Required: key.ModCommand},
		key.Filter{Name: "I", Required: key.ModCommand}, key.Filter{Name: "G", Required: key.ModCommand | key.ModShift},
		key.Filter{Name: "1", Required: key.ModCommand}, key.Filter{Name: "2", Required: key.ModCommand},
		key.Filter{Name: "3", Required: key.ModCommand}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		cmd := e.Modifiers.Contain(key.ModCommand)
		if a.pick != nil { // it changes nothing
			switch {
			case e.Name == key.NameReturn:
				a.open()
				continue
			case e.Name == key.NameEscape && a.peek == "":
				a.cancelPick()
				continue
			case e.Name == key.NameDeleteBackward, e.Name == "C", e.Name == "V", e.Name == "N", e.Name == "A" && !a.pick.Several:
				continue
			}
		}
		switch e.Name {
		case key.NameEscape:
			switch {
			case a.renaming != "":
				a.endRename(gtx, false)
			case a.peek != "":
				a.peek = ""
			default:
				a.sel = map[string]bool{}
			}
		case key.NameReturn:
			a.startRename(gtx)
		case key.NameSpace:
			if a.peek != "" {
				a.peek = ""
			} else if rows := a.chosen(); len(rows) > 0 {
				a.look(rows[0])
			}
		case key.NameUpArrow, key.NameDownArrow:
			step := 1
			if e.Name == key.NameUpArrow {
				step = -1
			}
			switch {
			case cmd && step < 0:
				a.goUp()
			case cmd:
				a.open()
			default:
				a.step(step, e.Modifiers.Contain(key.ModShift) && (a.pick == nil || a.pick.Several))
			}
		case key.NameDeleteBackward:
			a.trash()
		case "[":
			a.goBack()
		case "O":
			a.open()
		case "A":
			for _, r := range a.rows {
				a.sel[r.name] = true
			}
		case "C":
			a.copyPaths()
		case "V":
			a.paste()
		case "N":
			a.makeFolder(gtx)
		case "T":
			a.newTab()
		case "W":
			if !a.closeTab() {
				a.close()
			}
		case "I":
			a.infoOn = !a.infoOn
		case "G":
			a.gotoOn = true
			a.gotoFocus = true
			a.gotoEd.SetText(a.at)
		case "1":
			a.viewMode = filesViewList
		case "2":
			a.viewMode = filesViewGrid
		case "3":
			a.viewMode = filesViewCols
		}
	}
}

// paste copies the files whose paths are on the clipboard here.
func (a *filesApp) paste() {
	data, err := pasteClipboard(a.ctx, a.env, "")
	if err != nil || a.at == inTrash {
		return
	}
	var ps []string
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if !strings.HasPrefix(l, "/") {
			a.note, a.bad = "The clipboard holds no files.", false
			return
		}
		ps = append(ps, l)
	}
	a.placeAll(ps, a.at, true)
}

func (a *filesApp) step(d int, more bool) {
	if len(a.rows) == 0 {
		return
	}
	if len(a.sel) > 0 {
		a.cur = min(max(a.cur+d, 0), len(a.rows)-1)
	}
	if !more {
		a.sel = map[string]bool{}
	}
	a.sel[a.rows[a.cur].name] = true
	if p := a.list.Position; a.cur < p.First {
		a.list.ScrollTo(a.cur)
	} else if p.Count > 2 && a.cur >= p.First+p.Count-1 {
		a.list.ScrollTo(a.cur - p.Count + 2)
	}
	if a.peek != "" {
		a.look(a.rows[a.cur])
	}
}

// pointer handles presses, double clicks and drags in the list.
func (a *filesApp) pointer(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.listTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		at := e.Position.Round()
		switch e.Kind {
		case pointer.Press:
			i := a.rowIn(at.Y)
			if a.renaming != "" {
				if i >= 0 && a.rows[i].name == a.renaming {
					continue // in the name field
				}
				a.endRename(gtx, true)
				i = a.rowIn(at.Y)
			}
			if e.Buttons == pointer.ButtonSecondary {
				if a.pick != nil {
					continue
				}
				a.rightClick(i)
				continue
			}
			a.press, a.pressed = at, e.Buttons == pointer.ButtonPrimary && i >= 0
			if i < 0 {
				a.sel = map[string]bool{}
				continue
			}
			twice := i == a.lastRow && e.Time-a.lastAt < 400*time.Millisecond
			a.lastRow, a.lastAt = i, e.Time
			name := a.rows[i].name
			if a.pick != nil && !a.pick.Several {
				e.Modifiers = 0
			}
			switch {
			case e.Modifiers.Contain(key.ModCommand) || e.Modifiers.Contain(key.ModCtrl):
				if a.sel[name] {
					delete(a.sel, name)
				} else {
					a.sel[name] = true
				}
			case e.Modifiers.Contain(key.ModShift):
				for k := min(i, a.cur); k <= max(i, a.cur); k++ {
					a.sel[a.rows[k].name] = true
				}
				continue
			case !a.sel[name]:
				a.sel = map[string]bool{name: true}
			}
			a.cur = i
			if twice {
				a.lastRow = -1
				a.pressed = false
				a.open()
			}
		case pointer.Drag:
			d := at.Sub(a.press)
			if !a.pressed || a.pick != nil || d.X*d.X+d.Y*d.Y < 36*a.scale()*a.scale() {
				continue
			}
			a.pressed, a.lastRow = false, -1 // the next press isn't a double click's second
			ps := a.chosenPaths()
			if a.win == nil || len(ps) == 0 || a.at == "/" || a.at == inTrash {
				continue
			}
			label := path.Base(ps[0])
			if len(ps) > 1 {
				label = fmt.Sprintf("%d items", len(ps))
			}
			a.fail(a.win.StartDrag(a.ctx, wm.Drag{Label: label, Paths: ps, Text: quoteAllPaths(ps)}))
		default:
			a.pressed = false
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.sideTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			if p, ok := a.sideAt(e.Position.Round()); ok {
				a.goTo(p)
			}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &a.peekTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			a.peek = ""
		}
	}
}

// quoteAllPaths is what a terminal gets when files are dropped on it.
func quoteAllPaths(ps []string) string {
	q := make([]string, len(ps))
	for i, p := range ps {
		q[i] = shQuote(p)
	}
	return strings.Join(q, " ") + " "
}

func (a *filesApp) Frame(gtx layout.Context) {
	a.px = gtx.Dp(1)
	if !a.ready {
		a.ready = true
		if v, rel, err := openPath(a.ctx, a.env, a.at); err == nil { // a file: its directory, and it
			if fi, err := fs.Stat(v, rel); err == nil && !fi.IsDir() {
				a.peekFirst, a.at = path.Base(a.at), path.Dir(a.at)
			}
		}
		a.reload()
		if a.peekFirst != "" {
			a.choose(a.peekFirst)
			if rows := a.chosen(); len(rows) > 0 {
				a.look(rows[0])
			}
		}
	}
	for more := true; more; {
		select {
		case f := <-a.done:
			f()
		case do := <-a.menu:
			a.menuDo(gtx, do)
		default:
			more = false
		}
	}
	for {
		ev, ok := a.nameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			a.endRename(gtx, true)
		}
	}
	a.keys(gtx)
	a.pointer(gtx)
	if a.backB.Clicked(gtx) {
		a.goBack()
	}
	if a.upB.Clicked(gtx) {
		a.goUp()
	}
	if a.newB.Clicked(gtx) {
		a.makeFolder(gtx)
	}
	if a.trashB.Clicked(gtx) {
		a.trash()
	}
	if a.restoreB.Clicked(gtx) {
		a.restore()
	}
	for i := range a.viewB {
		if a.viewB[i].Clicked(gtx) {
			a.viewMode = i
		}
	}
	if a.infoB.Clicked(gtx) {
		a.infoOn = !a.infoOn
	}
	for i := range a.headB {
		if a.headB[i].Clicked(gtx) {
			a.rev = a.sort == i && !a.rev
			a.sort = i
			a.order()
		}
	}

	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{}.Layout(gtx,
		layout.Rigid(a.sidebar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(a.bar),
				layout.Rigid(a.tabStrip),
				layout.Rigid(a.gotoBar),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Flexed(1, a.card),
						layout.Rigid(a.infoPane),
					)
				}),
				layout.Rigid(a.pathBar),
				layout.Rigid(a.foot))
		}))
}

// fixed lays w out in a box of exactly h dp, centred from top to bottom.
func fixed(gtx layout.Context, h int, w layout.Widget) layout.Dimensions {
	sz := image.Pt(gtx.Constraints.Max.X, min(h*gtx.Dp(1), gtx.Constraints.Max.Y))
	defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: sz}
	layout.W.Layout(withMin(gtx, sz), w)
	return layout.Dimensions{Size: sz}
}

// mark tints the top h dp of where gtx draws: a chosen row.
func (a *filesApp) mark(gtx layout.Context, h int) {
	panel.Mark(gtx, a.th, image.Rect(0, 0, gtx.Constraints.Max.X, h*gtx.Dp(1)))
}

func withMin(gtx layout.Context, sz image.Point) layout.Context {
	gtx.Constraints.Min = sz
	return gtx
}

func placeName(p string) string {
	switch p {
	case inTrash:
		return "Trash"
	case "/":
		return "Volumes"
	}
	return path.Base(p)
}

func (a *filesApp) sidebar(gtx layout.Context) layout.Dimensions {
	sz := image.Pt(fSideW*a.scale(), gtx.Constraints.Max.Y)
	gtx.Constraints = layout.Exact(sz)
	defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &a.sideTag)
	paint.Fill(gtx.Ops, panel.Look(a.th).Side)
	var kids []layout.FlexChild
	kids = append(kids, layout.Rigid(layout.Spacer{Height: 10}.Layout))
	for _, item := range a.side {
		it := item
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if it.header {
				return fixed(gtx, fRowH, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 14, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						return panel.Line(a.th, 11, strings.ToUpper(it.label), panel.Muted(a.th))(gtx)
					})
				})
			}
			in := a.at == it.path || strings.HasPrefix(a.at, it.path+"/")
			if in {
				a.mark(gtx, fRowH)
			}
			return fixed(gtx, fRowH, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 14, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					rowKids := []layout.FlexChild{
						layout.Rigid(a.icon(it.trash, it.dir, it.disk)),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, panel.Line(a.th, 14, it.label, a.th.Fg)),
					}
					if it.badge != "" {
						rowKids = append(rowKids,
							layout.Rigid(layout.Spacer{Width: 6}.Layout),
							layout.Rigid(a.modeBadge(it.badge)),
						)
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, rowKids...)
				})
			})
		}))
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	return layout.Dimensions{Size: sz}
}

// modeBadge draws a compact RO/RW pill for disk volumes in the sidebar.
func (a *filesApp) modeBadge(mode string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		c := panel.Muted(a.th)
		if mode == "RW" {
			c = a.th.ContrastBg
		}
		return widget.Border{Color: c, CornerRadius: 4, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 4, Right: 4, Top: 1, Bottom: 1}.Layout(gtx, panel.Line(a.th, 10, mode, c))
		})
	}
}

// icon draws a small folder, file, disk or trash can from rectangles.
func (a *filesApp) icon(trash, dir, disk bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := gtx.Dp(1)
		box := func(x0, y0, x1, y1, r int, c color.NRGBA) {
			paint.FillShape(gtx.Ops, c, gioclip.UniformRRect(image.Rect(x0*s, y0*s, x1*s, y1*s), r*s).Op(gtx.Ops))
		}
		ac, mu := a.th.ContrastBg, panel.Muted(a.th)
		switch {
		case trash:
			box(5, 1, 11, 3, 0, mu)
			box(2, 3, 14, 5, 1, mu)
			box(3, 6, 13, 16, 1, mu)
		case disk:
			box(1, 3, 15, 13, 2, mu)
			box(10, 9, 13, 11, 0, a.th.Bg)
		case dir:
			box(1, 2, 7, 6, 1, ac)
			box(1, 4, 15, 14, 1, ac)
		default:
			box(3, 1, 13, 15, 1, mu)
			box(5, 5, 11, 6, 0, a.th.Bg)
			box(5, 8, 11, 9, 0, a.th.Bg)
		}
		return layout.Dimensions{Size: image.Pt(16*s, 16*s)}
	}
}

func (a *filesApp) bar(gtx layout.Context) layout.Dimensions {
	return fixed(gtx, fBarH, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: fPad, Right: fPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			gap := layout.Rigid(layout.Spacer{Width: 6}.Layout)
			where := []layout.FlexChild{layout.Rigid(panel.Title(a.th, placeName(a.at)))}
			if a.at != inTrash && a.at != "/" {
				where = append(where, layout.Rigid(panel.Line(a.th, 12, a.at, panel.Muted(a.th))))
			}
			kids := []layout.FlexChild{
				layout.Rigid(panel.Button(a.th, &a.backB, "‹")), gap,
				layout.Rigid(panel.Button(a.th, &a.upB, "Up")),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, where...)
				}),
			}
			switch {
			case a.pick != nil, a.at == "/":
			case a.at == inTrash:
				label := "Empty"
				if len(a.sel) > 0 {
					label = "Delete"
					kids = append(kids, gap, layout.Rigid(panel.Button(a.th, &a.restoreB, "Put Back")))
				}
				kids = append(kids, gap, layout.Rigid(panel.Danger(a.th, &a.trashB, label)))
			default:
				vNames := [3]string{"List", "Grid", "Cols"}
				for i, vn := range vNames {
					btn := panel.Button(a.th, &a.viewB[i], vn)
					if a.viewMode == i {
						btn = panel.Primary(a.th, &a.viewB[i], vn)
					}
					kids = append(kids, gap, layout.Rigid(btn))
				}
				infoBtn := panel.Button(a.th, &a.infoB, "Info")
				if a.infoOn {
					infoBtn = panel.Primary(a.th, &a.infoB, "Info")
				}
				kids = append(kids, gap, layout.Rigid(infoBtn))
				kids = append(kids, gap, layout.Rigid(panel.Button(a.th, &a.newB, "New Folder")))
				if len(a.sel) > 0 {
					kids = append(kids, gap, layout.Rigid(panel.Danger(a.th, &a.trashB, "Trash")))
				}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
		})
	})
}

// cells lays out a row's three columns.
func cells(gtx layout.Context, name, bytes, when layout.Widget) layout.Dimensions {
	return layout.Inset{Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		kids := []layout.FlexChild{layout.Flexed(1, name)}
		if gtx.Constraints.Max.X > 420*gtx.Dp(1) {
			kids = append(kids, layout.Rigid(column(84, bytes)), layout.Rigid(column(170, when)))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}

func (a *filesApp) head(gtx layout.Context) layout.Dimensions {
	titles := [3]string{"Name", "Size", "Changed"}
	if a.at == inTrash {
		titles[2] = "Trashed"
	}
	col := func(i int) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			t := titles[i]
			if a.sort == i {
				if a.rev {
					t += " ↑"
				} else {
					t += " ↓"
				}
			}
			w := gtx.Constraints.Max.X // the column keeps its width, the button is its text
			gtx.Constraints.Min = image.Point{}
			dims := a.headB[i].Layout(gtx, panel.Line(a.th, 12, t, panel.Muted(a.th)))
			dims.Size.X = w
			return dims
		}
	}
	return fixed(gtx, fHeadH, func(gtx layout.Context) layout.Dimensions { return cells(gtx, col(0), col(1), col(2)) })
}

// card is the list on its card, the column titles on top.
func (a *filesApp) card(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	in := layout.Inset{Left: fPad, Right: fPad}
	if a.note == "" {
		in.Bottom = fPad
	}
	in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := gtx.Constraints.Max
		return panel.Frame(gtx, a.th, panel.Look(a.th).Edge, 0, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(sz)
			if a.viewMode != filesViewList {
				return a.body(gtx)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(a.head), layout.Flexed(1, a.body))
		})
	})
	return layout.Dimensions{Size: size}
}

func (a *filesApp) body(gtx layout.Context) layout.Dimensions {
	sz := gtx.Constraints.Max
	a.bodyH = sz.Y
	gtx.Constraints = layout.Exact(sz)
	defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &a.listTag)
	switch a.viewMode {
	case filesViewGrid:
		a.gridBody(gtx)
	case filesViewCols:
		a.colsBody(gtx)
	default:
		l := material.List(a.th, &a.list)
		l.AnchorStrategy = material.Overlay // the columns stay under their titles
		l.Layout(gtx, len(a.rows), a.row)
		if len(a.rows) == 0 && a.note == "" {
			text := "Empty folder"
			if a.at == inTrash {
				text = "The trash is empty"
			}
			layout.Center.Layout(gtx, panel.Line(a.th, 14, text, panel.Muted(a.th)))
		}
	}
	if a.peek != "" {
		a.peekPane(gtx)
	}
	return layout.Dimensions{Size: sz}
}

// foot says what is going on or went wrong, under the card.
func (a *filesApp) foot(gtx layout.Context) layout.Dimensions {
	if a.pick != nil && !a.bad {
		return a.pickFoot(gtx)
	}
	if a.note == "" {
		return layout.Dimensions{}
	}
	c := panel.Muted(a.th)
	if a.bad {
		c = style.Bad
	}
	return fixed(gtx, 34, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		return layout.Inset{Left: fPad, Right: fPad}.Layout(gtx, panel.Line(a.th, 13, a.note, c))
	})
}

func (a *filesApp) row(gtx layout.Context, i int) layout.Dimensions {
	r := a.rows[i]
	if a.sel[r.name] {
		a.mark(gtx, fRowH)
	}
	return fixed(gtx, fRowH, func(gtx layout.Context) layout.Dimensions {
		name := func(gtx layout.Context) layout.Dimensions {
			label := panel.Line(a.th, 14, r.name, a.th.Fg)
			if a.renaming == r.name {
				label = func(gtx layout.Context) layout.Dimensions {
					return widget.Border{Color: a.th.ContrastBg, CornerRadius: 3, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							e := material.Editor(a.th, &a.nameEd, "")
							e.TextSize = 14
							return e.Layout(gtx)
						})
					})
				}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(a.icon(false, r.dir, a.at == "/")),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, label))
		}
		bytes, when := "", ""
		if !r.dir {
			bytes = size(r.size)
		}
		if !r.mod.IsZero() && r.mod.Unix() != 0 {
			when = r.mod.In(deskZone()).Format("2 Jan 2006 15:04")
		}
		return cells(gtx, name, panel.Line(a.th, 12, bytes, panel.Muted(a.th)), panel.Line(a.th, 12, when, panel.Muted(a.th)))
	})
}

// peekPane is the file shown by Space, over the list.
func (a *filesApp) peekPane(gtx layout.Context) layout.Dimensions {
	sz := gtx.Constraints.Max
	defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &a.peekTag)
	paint.Fill(gtx.Ops, panel.Look(a.th).Card)
	canWall := a.pick == nil && a.peekSize.X > 0 && a.at != inTrash && a.at != "/" && isWallpaperAsset(a.peek)
	canPlay := a.pick == nil && a.at != inTrash && a.at != "/" && isMediaFile(a.peek)
	if canWall {
		for a.wallB.Clicked(gtx) {
			a.setWallpaper(a.full(a.peek))
		}
	}
	if canPlay {
		for a.playB.Clicked(gtx) {
			if a.dk != nil {
				a.dk.openApp(a.ctx, 0, "player "+shQuote(a.full(a.peek)))
			}
		}
	}
	return layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Line(a.th, 14, a.peek+"   (Space closes)", panel.Muted(a.th))),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if canWall {
							return panel.Primary(a.th, &a.wallB, "Set as Wallpaper")(gtx)
						}
						if canPlay {
							return panel.Primary(a.th, &a.playB, "Open in Player")(gtx)
						}
						return layout.Dimensions{}
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.peekSize.X > 0 {
					return fitPicture(gtx, a.peekImg, a.peekSize)
				}
				l := material.Label(a.th, 13, a.peekText)
				return l.Layout(gtx)
			}))
	})
}

// fitPicture draws img whole, centred, as large as fits but no larger than
// it is.
func fitPicture(gtx layout.Context, img paint.ImageOp, sz image.Point) layout.Dimensions {
	room := gtx.Constraints.Max
	if sz.X == 0 || sz.Y == 0 {
		return layout.Dimensions{Size: room}
	}
	k := min(float32(room.X)/float32(sz.X), float32(room.Y)/float32(sz.Y), 1)
	at := image.Pt((room.X-int(k*float32(sz.X)))/2, 0)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(k, k))).Push(gtx.Ops).Pop()
	defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: room}
}

// copyPaths puts the chosen files' paths on the clipboard, for a paste here
// or in a terminal.
func (a *filesApp) copyPaths() {
	if ps := a.chosenPaths(); len(ps) > 0 && a.at != inTrash {
		a.fail(copyClipboard(a.ctx, a.env, "", []byte(strings.Join(ps, "\n"))))
	}
}

// ContextMenus says Files makes its own right-click menus (rightclick.go).
func (a *filesApp) ContextMenus() {}

// rightClick opens the menu for row i (-1: the empty part of the list). A
// row not chosen yet becomes the only one chosen, as in Finder.
func (a *filesApp) rightClick(i int) {
	if a.dk == nil {
		return
	}
	if i < 0 {
		a.sel = map[string]bool{}
	} else if name := a.rows[i].name; !a.sel[name] {
		a.sel, a.cur = map[string]bool{name: true}, i
	}
	items := filesMenu(a.at, i >= 0, len(a.chosen()))
	if i >= 0 && len(a.chosen()) == 1 && !a.rows[i].dir && a.at != inTrash && a.at != "/" && isWallpaperAsset(a.rows[i].name) && len(items) > 0 {
		items = slices.Insert(items, 1, menuOf("Set as Wallpaper", "wallpaper"))
	}
	if len(items) == 0 {
		return
	}
	a.dk.popup(filesTitle, items, a.chose)
}

// chose takes a menu's choice, on the desktop's goroutine: it hands it over
// and never waits.
func (a *filesApp) chose(do string) {
	select {
	case a.menu <- do:
	default:
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// filesMenu is what a right click in the list at place offers: on a row
// (n chosen) or on the empty part.
func filesMenu(place string, onRow bool, n int) []menuItem {
	switch {
	case place == inTrash && onRow:
		return []menuItem{menuOf("Put Back", "restore"), menuRule(), menuOf("Delete Now", "trash")}
	case place == inTrash:
		return []menuItem{menuOf("Empty Trash", "trash")}
	case place == "/" && onRow:
		return []menuItem{menuOf("Open", "open")}
	case place == "/":
		return nil
	case onRow:
		out := []menuItem{menuOf("Open", "open")}
		if n == 1 {
			out = append(out, menuOf("Rename", "rename"))
		}
		return append(out, menuRule(), menuOf("Copy", "copy"), menuRule(), menuOf("Move to Trash", "trash"))
	}
	return []menuItem{menuOf("New Folder", "folder"), menuOf("Paste", "paste")}
}

// menuDo does what the right-click menu chose, on the frame's goroutine.
func (a *filesApp) menuDo(gtx layout.Context, do string) {
	switch do {
	case "open":
		a.open()
	case "wallpaper":
		if ps := a.chosenPaths(); len(ps) == 1 {
			a.setWallpaper(ps[0])
		}
	case "rename":
		a.startRename(gtx)
	case "copy":
		a.copyPaths()
	case "trash":
		if a.at != inTrash {
			a.trash()
			break
		}
		q := "Delete for good?"
		if len(a.chosen()) == 0 {
			q = "Empty the trash?"
		}
		a.dk.popup(q, []menuItem{menuOf("Delete", "delete"), menuOf("Cancel", "none")}, a.chose)
	case "delete": // asked
		a.trash()
	case "restore":
		a.restore()
	case "folder":
		a.makeFolder(gtx)
	case "paste":
		a.paste()
	}
}

func (a *filesApp) setWallpaper(p string) {
	if p == "" || a.at == inTrash || a.at == "/" {
		return
	}
	a.work("Setting wallpaper…", func(ctx context.Context) error {
		opt, err := importAndSetWallpaper(ctx, a.env, p)
		if err != nil {
			return err
		}
		a.done <- func() {
			a.note, a.bad = "Wallpaper set to "+opt.Label, false
		}
		return nil
	}, nil)
}
