package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strconv"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/deskmode"
	"godeep/kernel/ipc"
	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
)

// Screenshots, with macOS's keys: Shift+Cmd+3 the whole screen, Shift+Cmd+4
// a part (Space: a window), Shift+Cmd+5 a menu. Each screenshot is saved
// directly as a PNG file in /Volumes/GODEEPDATA/Screenshots (persistent SSD)
// and indexed in godeep.db's table screenshots.

const screenshotsDir = "/Volumes/GODEEPDATA/Screenshots"

func init() {
	builtins["screenshot"] = builtin{"screenshot [screen | region | window] | ls | show [ID] | save ID PATH | rm ID: take a picture of the screen (saved in /Volumes/GODEEPDATA/Screenshots and godeep.db), or look at, export and delete them", screenshotCmd}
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
		if err == nil {
			fmt.Fprintf(env.out(), "screenshot: saved in %s\n", screenshotsDir)
		}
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
	// Brief shutter blink so taking a screenshot is immediately obvious.
	if dk.m.SetDim(ctx, 30) == nil {
		time.Sleep(90 * time.Millisecond)
		_ = dk.m.SetDim(ctx, 0)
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
	pngBytes := buf.Bytes()
	name := "Screenshot " + now.In(deskZone()).Format("2006-01-02 at 15.04.05") + ".png"
	filePath := screenshotsDir + "/" + name
	savedFile := false
	if w, rel, werr := writable(ctx, dk.env, screenshotsDir); werr == nil {
		_ = w.Mkdir(rel) // already exists: fine
		if w.WriteFile(rel+"/"+name, pngBytes) == nil {
			savedFile = true
		}
	}
	id, err := st.AddScreenshot(ctx, settings.Screenshot{Name: name, Created: now, Width: img.Rect.Dx(), Height: img.Rect.Dy(), PNG: pngBytes})
	if err != nil {
		return err
	}
	body := fmt.Sprintf("%s (%d × %d) — click to view", filePath, img.Rect.Dx(), img.Rect.Dy())
	if !savedFile {
		body = fmt.Sprintf("Saved in godeep.db (%d × %d; %s unavailable) — click to view", img.Rect.Dx(), img.Rect.Dy(), screenshotsDir)
	}
	err = notify(ctx, dk.env, "Screenshot", "Screenshot saved", body, "screenshot show "+strconv.FormatInt(id, 10))
	dk.house.now()
	return err
}

// shotMenu is Shift+Cmd+5.
var shotMenu = []struct{ line, kind, action string }{
	{"Capture the whole screen", "screen", "screenshot"},
	{"Capture a window", "window", ""},
	{"Capture a part of the screen", "region", "screenshot_region"},
	{"Show the screenshots", "show", ""},
}

func shotMenuLines(m *deskmode.Mode) []string {
	var out []string
	for _, l := range shotMenu {
		line := l.line
		if k := m.Shortcut(l.action); k != "" {
			line += "\t" + k
		}
		out = append(out, line)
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
	a.note = screenshotsDir + "/" + s.Name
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
			return panel.Sidebar(gtx, a.th, 230, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.Y -= gtx.Dp(10)
				defer op.Offset(image.Pt(0, gtx.Dp(10))).Push(gtx.Ops).Pop()
				return material.List(a.th, &a.list).Layout(gtx, len(a.all), func(gtx layout.Context, i int) layout.Dimensions {
					s := a.all[i]
					return panel.Row(gtx, a.th, &a.rows[i], i == a.cur, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(panel.Line(a.th, 13, s.Created.In(deskZone()).Format("2 Jan 2006 15:04:05"), a.th.Fg)),
							layout.Rigid(panel.Line(a.th, 11, fmt.Sprintf("%d × %d, %s", s.Width, s.Height, size(s.Size)), panel.Muted(a.th))))
					})
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(style.PageInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(panel.Button(a.th, &a.save, "Save to Files")),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(panel.Danger(a.th, &a.del, "Delete")),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, panel.Line(a.th, 13, a.note, panel.Muted(a.th))))
					}),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return panel.Card(gtx, a.th, a.picture) }))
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

// export writes the picture to /Volumes/GODEEPDATA/Screenshots.
func (a *shotApp) export() {
	if a.cur >= len(a.all) {
		return
	}
	s, err := a.st.Screenshot(a.ctx, a.all[a.cur].ID)
	if err == nil {
		w, rel, werr := writable(a.ctx, a.env, screenshotsDir)
		if err = werr; err == nil {
			_ = w.Mkdir(rel) // there already: fine
			err = w.WriteFile(rel+"/"+s.Name, s.PNG)
		}
		a.note = "Saved: " + screenshotsDir + "/" + s.Name
	}
	if err != nil {
		a.note = err.Error()
	}
}
