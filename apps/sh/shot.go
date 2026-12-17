package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/settings"
)

// Screenshots, with macOS's keys: Shift+Cmd+3 the whole screen, Shift+Cmd+4
// a part (Space: a window), Shift+Cmd+5 a menu. Each is a PNG in
// godeep.db's table screenshots; `screenshot save` copies one to a file.

func init() {
	builtins["screenshot"] = builtin{"screenshot [screen | region | window] | ls | show [ID] | save ID PATH | rm ID: take a picture of the screen (kept in godeep.db), or look at, export and delete them", screenshotCmd}
}

func screenshotCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	usage := errors.New("usage: screenshot [screen | region | window] | ls | show [ID] | save ID PATH | rm ID")
	op := "screen"
	if len(args) > 0 {
		op = args[0]
	}
	switch op {
	case "screen", "region", "window":
		if len(args) > 1 {
			return usage
		}
		port, err := ipc.Lookup[LookReq, []byte](env.Ports, LookPort)
		if err != nil {
			return fmt.Errorf("%w (is a desktop running?)", err)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err = port.Call(ctx, LookReq{Op: "shot", Text: op})
		return err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	var id int64
	if len(args) > 1 {
		if id, err = strconv.ParseInt(args[1], 10, 64); err != nil {
			return usage
		}
	}
	switch {
	case op == "ls" && len(args) == 1:
		all, err := st.Screenshots(ctx)
		if err != nil {
			return err
		}
		w := table(env.out())
		fmt.Fprintln(w, "ID\tSIZE\tBYTES\tNAME")
		for _, s := range all {
			fmt.Fprintf(w, "%d\t%dx%d\t%s\t%s\n", s.ID, s.Width, s.Height, size(s.Size), s.Name)
		}
		return w.Flush()
	case op == "show" && len(args) <= 2:
		if env.OpenGio == nil {
			return errors.New("screenshot show needs the desktop; screenshot save ID PATH writes a file")
		}
		return env.OpenGio(ctx, "Screenshots", newShotApp(ctx, env, st, id))
	case op == "save" && len(args) == 3:
		s, err := st.Screenshot(ctx, id)
		if err != nil {
			return err
		}
		w, rel, err := writable(ctx, env, args[2])
		if err != nil {
			return err
		}
		return w.WriteFile(rel, s.PNG)
	case op == "rm" && len(args) == 2:
		return st.DeleteScreenshot(ctx, id)
	}
	return usage
}

// shoot takes a picture: kind is screen, region or window. The last two
// wait for the person, so it runs on a goroutine of the desktop's.
func (dk *desktop) shoot(ctx context.Context, kind string) {
	dk.parent.Go(func(context.Context) {
		err := dk.takeShot(ctx, kind)
		if err != nil && !errors.Is(err, wm.ErrCancelled) && ctx.Err() == nil {
			_ = notify(ctx, dk.env, "Screenshot", "No screenshot", err.Error(), "")
			dk.house.now()
		}
	})
}

func (dk *desktop) takeShot(ctx context.Context, kind string) error {
	st, err := godeepDB(ctx, dk.env)
	if err != nil {
		return err
	}
	var r image.Rectangle
	if kind != "screen" {
		if r, err = dk.m.Pick(ctx, kind == "window"); err != nil {
			return err
		}
	}
	img, err := dk.m.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !r.Empty() {
		part := image.NewRGBA(image.Rectangle{Max: r.Size()})
		draw.Draw(part, part.Rect, img, r.Min, draw.Src)
		img = part
	}
	now := wallNow(dk.env)()
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return err
	}
	name := "Screenshot " + now.In(deskZone()).Format("2006-01-02 at 15.04.05") + ".png"
	id, err := st.AddScreenshot(ctx, settings.Screenshot{Name: name, Created: now, Width: img.Rect.Dx(), Height: img.Rect.Dy(), PNG: buf.Bytes()})
	if err != nil {
		return err
	}
	err = notify(ctx, dk.env, "Screenshot", "Screenshot taken", fmt.Sprintf("%d × %d. Click to open it.", img.Rect.Dx(), img.Rect.Dy()), "screenshot show "+strconv.FormatInt(id, 10))
	dk.house.now()
	return err
}

// shotMenu is Shift+Cmd+5.
var shotMenu = []struct{ line, kind string }{
	{"Capture the whole screen\tShift+Cmd+3", "screen"},
	{"Capture a window", "window"},
	{"Capture a part of the screen\tShift+Cmd+4", "region"},
	{"Show the screenshots", "show"},
}

func shotMenuLines() []string {
	var out []string
	for _, l := range shotMenu {
		out = append(out, l.line)
	}
	return out
}

// openShots opens the viewer on screenshot id ("" or 0: the newest).
func (dk *desktop) openShots(ctx context.Context, id string) {
	st, err := godeepDB(ctx, dk.env)
	if err != nil {
		return
	}
	n, _ := strconv.ParseInt(id, 10, 64)
	_ = dk.openGioApp("Screenshots", newShotApp(dk.ctx, dk.env, st, n))
}

// shotApp looks through the screenshots: the list at the left, one large.
type shotApp struct {
	ctx   context.Context
	env   Env
	st    *settings.Store
	th    *material.Theme
	close func()

	all   []settings.Screenshot
	cur   int
	img   paint.ImageOp
	size  image.Point
	note  string
	list  widget.List
	rows  []widget.Clickable
	del   widget.Clickable
	save  widget.Clickable
	first int64
	ready bool
}

func newShotApp(ctx context.Context, env Env, st *settings.Store, id int64) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &shotApp{ctx: ctx, env: env, st: st, th: th, close: close, first: id}
		a.list.Axis = layout.Vertical
		return a
	}
}

func (a *shotApp) Closed() {}

func (a *shotApp) load() {
	all, err := a.st.Screenshots(a.ctx)
	if err != nil {
		a.note = err.Error()
		return
	}
	a.all, a.rows = all, make([]widget.Clickable, len(all))
	a.show(min(a.cur, len(all)-1))
}

func (a *shotApp) show(i int) {
	a.size, a.note = image.Point{}, ""
	if i < 0 || i >= len(a.all) {
		a.note = "No screenshots yet. Shift+Cmd+3 takes one."
		return
	}
	a.cur = i
	s, err := a.st.Screenshot(a.ctx, a.all[i].ID)
	if err != nil {
		a.note = err.Error()
		return
	}
	img, err := png.Decode(bytes.NewReader(s.PNG))
	if err != nil {
		a.note = err.Error()
		return
	}
	a.size, a.img = img.Bounds().Size(), paint.NewImageOp(img)
}

func (a *shotApp) Frame(gtx layout.Context) {
	if !a.ready {
		a.ready = true
		a.load()
		for i, s := range a.all {
			if s.ID == a.first && i != 0 {
				a.show(i)
			}
		}
	}
	step := 0
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameDeleteBackward, Required: key.ModCommand})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			switch e.Name {
			case key.NameEscape:
				a.close()
			case key.NameUpArrow:
				step = -1
			case key.NameDownArrow:
				step = 1
			case key.NameDeleteBackward:
				a.remove()
			}
		}
	}
	if n := a.cur + step; step != 0 && n >= 0 && n < len(a.all) {
		a.show(n)
	}
	for i := range a.rows {
		if a.rows[i].Clicked(gtx) {
			a.show(i)
		}
	}
	if a.del.Clicked(gtx) {
		a.remove()
	}
	if a.save.Clicked(gtx) {
		a.export()
	}
	paint.Fill(gtx.Ops, a.th.Bg)
	layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Dp(230)
			gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
			return material.List(a.th, &a.list).Layout(gtx, len(a.all), func(gtx layout.Context, i int) layout.Dimensions {
				s := a.all[i]
				return rowButton(gtx, a.th, &a.rows[i], i == a.cur, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(labelLine(a.th, 13, s.Created.In(deskZone()).Format("2 Jan 2006 15:04:05"), a.th.Fg)),
						layout.Rigid(labelLine(a.th, 11, fmt.Sprintf("%d × %d, %s", s.Width, s.Height, size(s.Size)), muted(a.th))))
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(smallButton(a.th, &a.save, "Save to Files")),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(smallButton(a.th, &a.del, "Delete")),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, labelLine(a.th, 13, a.note, muted(a.th))))
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Flexed(1, a.picture))
			})
		}))
}

// picture is the screenshot, whole, as large as fits.
func (a *shotApp) picture(gtx layout.Context) layout.Dimensions {
	return fitPicture(gtx, a.img, a.size)
}

func (a *shotApp) remove() {
	if a.cur < len(a.all) {
		if err := a.st.DeleteScreenshot(a.ctx, a.all[a.cur].ID); err != nil {
			a.note = err.Error()
			return
		}
		a.load()
	}
}

// export writes the picture to the Pictures directory beside godeep.db.
func (a *shotApp) export() {
	if a.cur >= len(a.all) {
		return
	}
	s, err := a.st.Screenshot(a.ctx, a.all[a.cur].ID)
	if err == nil {
		dir := "/Volumes/GODEEPDATA/Pictures"
		w, rel, werr := writable(a.ctx, a.env, dir)
		if err = werr; err == nil {
			_ = w.Mkdir(rel) // there already: fine
			err = w.WriteFile(rel+"/"+s.Name, s.PNG)
		}
		a.note = "Saved in " + dir
	}
	if err != nil {
		a.note = err.Error()
	}
}

// --- small pieces the desktop's Gio apps share ------------------------

func muted(th *material.Theme) color.NRGBA {
	mix := func(a, b uint8) uint8 { return uint8((int(a)*3 + int(b)) / 4) }
	return color.NRGBA{R: mix(th.Fg.R, th.Bg.R), G: mix(th.Fg.G, th.Bg.G), B: mix(th.Fg.B, th.Bg.B), A: 0xff}
}

// tinted is the background of a chosen row.
func tinted(th *material.Theme) color.NRGBA {
	mix := func(a, b uint8) uint8 { return uint8((int(a) + int(b)*3) / 4) }
	return color.NRGBA{R: mix(th.ContrastBg.R, th.Bg.R), G: mix(th.ContrastBg.G, th.Bg.G), B: mix(th.ContrastBg.B, th.Bg.B), A: 0xff}
}

func labelLine(th *material.Theme, sp unit.Sp, s string, c color.NRGBA) layout.Widget {
	l := material.Label(th, sp, s)
	l.Color, l.MaxLines = c, 1
	return l.Layout
}

func smallButton(th *material.Theme, b *widget.Clickable, label string) layout.Widget {
	s := material.Button(th, b, label)
	s.TextSize, s.CornerRadius = 12, 6
	s.Inset = layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 10}
	s.Background, s.Color = tinted(th), th.Fg
	return s.Layout
}

// rowButton is a full-width row that can be clicked, tinted when chosen.
func rowButton(gtx layout.Context, th *material.Theme, b *widget.Clickable, chosen bool, w layout.Widget) layout.Dimensions {
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rec := op.Record(gtx.Ops)
		d := layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, w)
		call := rec.Stop()
		if chosen {
			r := image.Rectangle{Max: d.Size}.Inset(gtx.Dp(2))
			paint.FillShape(gtx.Ops, tinted(th), gioclip.UniformRRect(r, gtx.Dp(6)).Op(gtx.Ops))
		}
		call.Add(gtx.Ops)
		return d
	})
}
