package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"math"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// Search is Spotlight: Cmd+Space (or F4) opens a field that finds apps and
// files and does sums. The names of files come from an index in godeep.db
// (table file_index) that the desktop refreshes in the background, so a
// search never walks a disk.

func init() {
	builtins["search"] = builtin{"search WORDS... | search -index [VOLUME...]: find files by name in the index the desktop keeps in godeep.db, or refresh it now", searchCmd}
}

func searchCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errors.New("usage: search WORDS... | search -index [VOLUME...]")
	}
	if args[0] == "-index" {
		vols := args[1:]
		if len(vols) == 0 {
			vols = indexedVolumes(ctx, env)
		}
		for _, v := range vols {
			n, full, err := indexVolume(ctx, env, st, v, 0)
			if err != nil {
				return fmt.Errorf("%s: %w", v, err)
			}
			note := ""
			if !full {
				note = fmt.Sprintf(" (stopped at %d)", indexMax)
			}
			fmt.Fprintf(env.out(), "%s: %d files%s\n", v, n, note)
		}
		return nil
	}
	found, err := findFiles(ctx, env, st, strings.Join(args, " "), 100)
	if err != nil {
		return err
	}
	for _, f := range found {
		fmt.Fprintln(env.out(), vfs.FormatPath(f.Volume, f.Path))
	}
	if len(found) == 0 {
		return errors.New("nothing found")
	}
	return nil
}

const (
	indexMax   = 200_000 // entries per volume
	indexBatch = 400
	indexEvery = time.Hour
)

// indexedVolumes are the volumes worth searching: not the kernel's own
// views of itself.
func indexedVolumes(ctx context.Context, env Env) []string {
	var out []string
	for _, n := range userVolumes(ctx, env) {
		if v, err := env.FS.Open(ctx, n); err == nil && !vfs.IsSub(v) { // its files are in the whole one
			out = append(out, n)
		}
	}
	return out
}

// findFiles searches the names indexed on the volumes here now; the index
// also keeps those of disks that are away.
func findFiles(ctx context.Context, env Env, st *settings.Store, q string, limit int) ([]settings.IndexedFile, error) {
	all, err := st.SearchFiles(ctx, q, 4*limit)
	here := indexedVolumes(ctx, env)
	var out []settings.IndexedFile
	for _, f := range all {
		if len(out) < limit && slices.Contains(here, f.Volume) {
			out = append(out, f)
		}
	}
	return out, err
}

// userVolumes are the volumes that hold files, each once: a partition
// mounted by its label also has its device name.
func userVolumes(ctx context.Context, env Env) []string {
	if env.FS == nil {
		return nil
	}
	var out []string
	var seen []vfs.Volume
	for _, n := range env.FS.Names(ctx) { // mounts first
		if n == "proc" || n == "sys" {
			continue
		}
		if v, err := env.FS.Open(ctx, n); err == nil && reflect.TypeOf(v).Comparable() {
			if slices.Contains(seen, v) {
				continue
			}
			seen = append(seen, v)
		}
		out = append(out, n)
	}
	return out
}

// indexVolume walks a volume into the index, resting rest after each
// batch. full is false if the volume has more than indexMax entries: then
// what an earlier scan saw stays.
func indexVolume(ctx context.Context, env Env, st *settings.Store, volume string, rest time.Duration) (n int, full bool, err error) {
	v, err := env.FS.Open(ctx, volume)
	if err != nil {
		return 0, false, err
	}
	scan, err := st.IndexScan(ctx, volume)
	if err != nil {
		return 0, false, err
	}
	scan++
	batch := make([]settings.IndexedFile, 0, indexBatch)
	flush := func() error {
		err := st.IndexFiles(ctx, scan, batch)
		batch = batch[:0]
		if err == nil && rest > 0 {
			select {
			case <-time.After(rest):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return err
	}
	dirs := []string{"."} // breadth first: what is cut off is the deepest
	for len(dirs) > 0 {
		dir := dirs[0]
		dirs = dirs[1:]
		ents, err := fs.ReadDir(v, dir)
		if err != nil {
			if dir == "." {
				return n, false, err
			}
			continue // one unreadable directory
		}
		for _, e := range ents {
			if err := ctx.Err(); err != nil {
				return n, false, err
			}
			name := e.Name()
			if name == "." || name == ".." || dir == "." && name == trashDir {
				continue
			}
			if n >= indexMax {
				return n, false, flush()
			}
			p := path.Join(dir, name)
			f := settings.IndexedFile{Volume: volume, Path: p, Dir: e.IsDir()}
			if fi, err := e.Info(); err == nil {
				f.Size, f.Modified = fi.Size(), fi.ModTime()
			}
			batch = append(batch, f)
			n++
			if len(batch) == indexBatch {
				if err := flush(); err != nil {
					return n, false, err
				}
			}
			if e.IsDir() && name != ".git" && name != "node_modules" {
				dirs = append(dirs, p)
			}
		}
	}
	if err := flush(); err != nil {
		return n, false, err
	}
	return n, true, st.IndexDone(ctx, volume, scan)
}

// indexer keeps the index fresh while the desktop runs, gently.
func (dk *desktop) indexer(ctx context.Context) {
	wait := time.NewTimer(20 * time.Second) // after the boot's own work
	defer wait.Stop()
	for {
		select {
		case <-wait.C:
		case <-ctx.Done():
			return
		}
		if st, err := godeepDB(ctx, dk.env); err == nil {
			for _, v := range indexedVolumes(ctx, dk.env) {
				_, _, _ = indexVolume(ctx, dk.env, st, v, 50*time.Millisecond)
			}
		}
		wait.Reset(indexEvery)
	}
}

// --- sums -------------------------------------------------------------

// calc works out s: numbers, + - * / ^ % and parentheses. ok is false if s
// isn't a sum (a lone number isn't one either).
func calc(s string) (v float64, ok bool) {
	p := calcParser{s: strings.NewReplacer(" ", "", "×", "*", "÷", "/", "−", "-", ",", "").Replace(s)}
	v = p.sum()
	return v, p.i == len(p.s) && !p.bad && p.ops > 0 && !math.IsInf(v, 0) && !math.IsNaN(v)
}

type calcParser struct {
	s     string
	i     int
	ops   int
	depth int
	bad   bool
}

func (p *calcParser) next(set string) byte {
	if p.i < len(p.s) && strings.IndexByte(set, p.s[p.i]) >= 0 {
		p.i++
		return p.s[p.i-1]
	}
	return 0
}

func (p *calcParser) sum() float64 {
	v := p.product()
	for {
		switch p.next("+-") {
		case '+':
			p.ops++
			v += p.product()
		case '-':
			p.ops++
			v -= p.product()
		default:
			return v
		}
	}
}

func (p *calcParser) product() float64 {
	v := p.power()
	for {
		switch p.next("*/%") {
		case '*':
			p.ops++
			v *= p.power()
		case '/':
			p.ops++
			v /= p.power()
		case '%':
			p.ops++
			v = math.Mod(v, p.power())
		default:
			return v
		}
	}
}

// power binds tighter than a sign before it: -2^2 is -4.
func (p *calcParser) power() float64 {
	if p.depth++; p.depth > 100 {
		p.bad = true
		return 0
	}
	defer func() { p.depth-- }()
	if p.next("-") != 0 {
		return -p.power()
	}
	v := p.atom()
	if p.next("^") != 0 {
		p.ops++
		return math.Pow(v, p.power())
	}
	return v
}

func (p *calcParser) atom() float64 {
	if p.next("(") != 0 {
		v := p.sum()
		if p.next(")") == 0 {
			p.bad = true
		}
		return v
	}
	from := p.i
	for p.i < len(p.s) && (p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] == '.') {
		p.i++
	}
	v, err := strconv.ParseFloat(p.s[from:p.i], 64)
	if err != nil {
		p.bad = true
	}
	return v
}

// --- the window -------------------------------------------------------

type searchHit struct {
	kind, title, detail string
	open                func()
}

// searchApp is the Spotlight window.
type searchApp struct {
	dk    *desktop
	ctx   context.Context
	th    *material.Theme
	close func()
	field widget.Editor
	asked string
	hits  []searchHit
	rows  []widget.Clickable
	sel   int
	list  widget.List
	begun bool
}

// openSearch opens the search field, or closes it if it is open.
func (dk *desktop) openSearch(ctx context.Context) {
	if w := dk.m.FocusedNow(); w != nil && w.TitleNow() == searchTitle {
		w.AskClose()
		return
	}
	_ = dk.openGioSized(searchTitle, image.Pt(640, 420), func(th *material.Theme, close func()) GioApp {
		a := &searchApp{dk: dk, ctx: dk.ctx, th: th, close: close}
		a.field.SingleLine = true
		a.list.Axis = layout.Vertical
		return a
	})
}

const searchTitle = "Search"

func (a *searchApp) Closed() {}

func (a *searchApp) find(q string) {
	a.asked, a.sel, a.hits = q, 0, nil
	defer func() { a.rows = make([]widget.Clickable, len(a.hits)) }()
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	if v, ok := calc(q); ok {
		s := strconv.FormatFloat(v, 'g', 12, 64)
		a.hits = append(a.hits, searchHit{"=", s, "Return copies it", func() {
			_ = copyClipboard(a.ctx, a.dk.env, "", []byte(s))
		}})
	}
	for _, i := range matchApps(q) {
		app := menuApps[i]
		name, detail, _ := strings.Cut(app.label, ":")
		if !strings.Contains(app.key, "+") {
			name, detail = app.key, app.label
		}
		a.hits = append(a.hits, searchHit{"App", name, strings.TrimSpace(detail), func() { app.open(a.ctx, a.dk) }})
	}
	st, err := godeepDB(a.ctx, a.dk.env)
	if err != nil {
		return
	}
	found, err := findFiles(a.ctx, a.dk.env, st, q, 40)
	if err != nil {
		return
	}
	for _, f := range found {
		p := vfs.FormatPath(f.Volume, f.Path)
		kind := "File"
		if f.Dir {
			kind = "Folder"
		}
		a.hits = append(a.hits, searchHit{kind, path.Base(p), path.Dir(p), func() { a.dk.openPath(a.ctx, p, f.Dir) }})
	}
}

// matchApps are the menu's apps whose name or line has every word of q,
// those whose name starts with q first.
func matchApps(q string) []int {
	words := strings.Fields(strings.ToLower(q))
	var first, rest []int
	for i, a := range menuApps {
		text := strings.ToLower(a.key + " " + a.label)
		all := len(words) > 0
		for _, w := range words {
			all = all && strings.Contains(text, w)
		}
		switch {
		case !all:
		case strings.HasPrefix(strings.ToLower(a.key), words[0]) || strings.HasPrefix(strings.ToLower(a.label), words[0]):
			first = append(first, i)
		default:
			rest = append(rest, i)
		}
	}
	return append(first, rest...)
}

func (a *searchApp) run(i int) {
	if i >= 0 && i < len(a.hits) {
		a.close()
		a.hits[i].open()
	}
}

func (a *searchApp) Frame(gtx layout.Context) {
	if !a.begun {
		a.begun = true
		gtx.Execute(key.FocusCmd{Tag: &a.field})
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &a.field, Name: key.NameEscape}, key.Filter{Focus: &a.field, Name: key.NameReturn},
			key.Filter{Focus: &a.field, Name: key.NameEnter},
			key.Filter{Focus: &a.field, Name: key.NameUpArrow}, key.Filter{Focus: &a.field, Name: key.NameDownArrow})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			a.close()
			return
		case key.NameReturn, key.NameEnter:
			a.find(a.field.Text())
			a.run(a.sel)
			return
		case key.NameUpArrow:
			a.sel = max(0, a.sel-1)
			a.list.ScrollTo(max(0, a.sel-4))
		case key.NameDownArrow:
			a.sel = min(len(a.hits)-1, a.sel+1)
			a.sel = max(0, a.sel)
			a.list.ScrollTo(max(0, a.sel-4))
		}
	}
	for { // the field's own events
		if _, ok := a.field.Update(gtx); !ok {
			break
		}
	}
	if q := a.field.Text(); q != a.asked {
		a.find(q)
		a.list.ScrollTo(0)
	}
	for i := range a.rows {
		if a.rows[i].Clicked(gtx) {
			a.run(i)
			return
		}
	}
	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 14, Bottom: 10, Left: 18, Right: 18}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				e := material.Editor(a.th, &a.field, "Search apps and files, or type a sum")
				e.TextSize = 22
				e.HintColor = muted(a.th)
				return e.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
			defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			paint.Fill(gtx.Ops, tinted(a.th))
			return layout.Dimensions{Size: sz}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(a.hits) == 0 && strings.TrimSpace(a.asked) != "" {
				return layout.UniformInset(18).Layout(gtx, labelLine(a.th, 14, "Nothing found", muted(a.th)))
			}
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return material.List(a.th, &a.list).Layout(gtx, len(a.hits), a.row)
			})
		}))
}

func (a *searchApp) row(gtx layout.Context, i int) layout.Dimensions {
	h := a.hits[i]
	return rowButton(gtx, a.th, &a.rows[i], i == a.sel, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(column(64, labelLine(a.th, 12, h.kind, muted(a.th)))),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = gtx.Constraints.Max.X * 3 / 5
				return labelLine(a.th, 15, h.title, a.th.Fg)(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, labelLine(a.th, 12, h.detail, muted(a.th))))
	})
}

// column gives w a fixed width in dp.
func column(width int, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		px := min(gtx.Dp(unit.Dp(width)), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		rec := op.Record(gtx.Ops)
		d := w(gtx)
		call := rec.Stop()
		defer gioclip.Rect{Max: image.Pt(px, d.Size.Y)}.Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		d.Size.X = px
		return d
	}
}
