//go:build signin

package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	gioevent "gioui.org/io/event"
	"gioui.org/io/input"
	giokey "gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"godeep/apps/gomium"
)

// view shows the page of a session, and gives it what a person clicks and
// types. All of it is on one goroutine, as a page wants it.
type view struct {
	g      inGomium
	shown  paint.ImageOp
	at     time.Time
	scroll float64
}

var viewKeys = []giokey.Name{giokey.NameReturn, giokey.NameEnter, giokey.NameTab, giokey.NameDeleteBackward, giokey.NameDeleteForward}

func (v *view) frame(ctx context.Context, gtx layout.Context) {
	defer clip.Rect{Max: image.Pt(1280, 800)}.Push(gtx.Ops).Pop()
	gioevent.Op(gtx.Ops, v)
	filters := []gioevent.Filter{giokey.FocusFilter{Target: v},
		pointer.Filter{Target: v, Kinds: pointer.Press | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}}
	for _, n := range viewKeys {
		filters = append(filters, giokey.Filter{Focus: v, Name: n, Optional: giokey.ModShift})
	}
	for {
		e, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		do := ""
		switch e := e.(type) {
		case pointer.Event:
			if e.Kind == pointer.Scroll {
				v.scroll = max(0, v.scroll+float64(e.Scroll.Y))
				do = fmt.Sprintf("scroll %.0f", v.scroll)
				break
			}
			gtx.Execute(giokey.FocusCmd{Tag: v})
			do = fmt.Sprintf("click %g %g", e.Position.X, float64(e.Position.Y)+v.scroll)
		case giokey.EditEvent:
			do = "type " + e.Text
		case giokey.Event:
			if e.State == giokey.Press {
				do = "key " + map[giokey.Name]string{giokey.NameReturn: "enter", giokey.NameEnter: "enter", giokey.NameTab: "tab", giokey.NameDeleteBackward: "backspace", giokey.NameDeleteForward: "delete"}[e.Name]
			}
		}
		if do != "" {
			_ = v.g.s.Exec(ctx, do) // a click beside a field is no error of the test
			v.at = time.Time{}
		}
	}
	v.g.wait(10 * time.Millisecond)
	if time.Since(v.at) > 200*time.Millisecond {
		if img, err := v.g.s.Picture(); err == nil {
			v.shown = paint.NewImageOp(img)
		}
		v.at = time.Now()
	}
	v.shown.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(30 * time.Millisecond)})
}

// person shows the session in a window until done says so.
func (g inGomium) person(ctx context.Context, done func() bool) error {
	win := new(app.Window)
	win.Option(app.Title("Gomium as chromium162: the test waits for you here"), app.Size(1280, 800))
	v := &view{g: g}
	var ops op.Ops
	var asked time.Time
	var over error
	for {
		switch e := win.Event().(type) {
		case app.DestroyEvent:
			if over == nil && !done() {
				return errors.New("the window was closed before the sign-in was done")
			}
			if errors.Is(over, errDone) {
				return nil
			}
			return errors.Join(over, e.Err)
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			v.frame(ctx, gtx)
			e.Frame(gtx.Ops)
			if over == nil && time.Since(asked) > time.Second {
				asked = time.Now()
				if ctx.Err() != nil {
					over = ctx.Err()
				} else if done() {
					over = errDone
				}
				if over != nil {
					win.Perform(system.ActionClose)
				}
			}
		}
	}
}

var errDone = errors.New("done")

// person: the window of Chromium is there already.
func (c *inChromium) person(ctx context.Context, done func() bool) error {
	for !done() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil
}

// TestPersonTypes: what is typed and clicked in the view gets to the page.
func TestPersonTypes(t *testing.T) {
	srv, err := newServer(newRecord())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.answer = func(q *Seen) Answer {
		html := []Header{{"Content-Type", "text/html"}}
		if q.Method == "POST" {
			return Answer{200, html, "<!doctype html><p>got " + string(q.Body)}
		}
		return Answer{200, html, `<!doctype html><style>body{margin:0}</style><form method=post><input name=code style="width:300px;height:40px"></form>`}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: 1280, Height: 800, Scale: 1, Mode: "chromium162", NoDB: true}, gomium.WebTermEnv{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Open(ctx, "http://"+srv.Plain.Addr().String()+"/", true); err != nil {
		t.Fatal(err)
	}
	v := &view{g: inGomium{s: s}}
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		v.frame(ctx, layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 800))})
		router.Frame(&ops)
	}
	frame()
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(50, 20)})
	frame()
	router.Queue(giokey.EditEvent{Text: "12"}, giokey.EditEvent{Text: "3x"})
	frame()
	router.Queue(giokey.Event{Name: giokey.NameDeleteBackward, State: giokey.Press})
	frame()
	router.Queue(giokey.Event{Name: giokey.NameReturn, State: giokey.Press})
	for range 20 {
		frame()
	}
	if got, err := v.g.eval(ctx, "document.body.innerText"); err != nil || strings.TrimSpace(got) != "got code=123" {
		t.Errorf("the page has %q, %v", got, err)
	}
}
