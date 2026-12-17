package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/gioapp"
)

// Apps are Gio, the desktop's chrome is GDL (docs/os/GUI.md §9). openGio
// opens the Gio demo (Cmd+D; desktop -g 1) as a process
// of its own, like a terminal: its goroutine owns the window until the
// window is closed or Esc is pressed in it.
func (dk *desktop) openGio(ctx context.Context) { dk.openGioAfter(ctx, 0, 0) }

// openGioAfter opens the Gio demo once at least terms terminals have
// their windows, waiting at most wait for them (new windows take the
// focus, so the demo opens on top of the ones the boot starts).
func (dk *desktop) openGioAfter(ctx context.Context, terms int, wait time.Duration) {
	dk.mu.Lock()
	dk.n++
	name := fmt.Sprintf("gio%d", dk.n)
	dk.mu.Unlock()
	dk.env.Table.Spawn(ctx, dk.parent.PID, proc.Spec{Name: name, Main: func(ctx context.Context, p *proc.Proc) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel() // closes the window
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) {
			dk.mu.Lock()
			up := len(dk.terms)
			dk.mu.Unlock()
			if up >= terms {
				break
			}
			select {
			case <-time.After(20 * time.Millisecond):
			case <-ctx.Done():
				return nil
			}
		}
		st := dk.style.Load()
		sz := dk.m.Size()
		w, h := max(200, sz.X/2), max(200, sz.Y/2)
		win, err := dk.m.NewWindow(ctx, name+" · Gio", w, h)
		if err != nil {
			return err
		}
		th := gioTheme(st.theme, dk.assets.mono, dk.assets.bold)
		demo := &gioDemo{th: th, close: cancel}
		err = gioapp.Run(ctx, win, gioapp.Options{
			Scale: float32(st.scale), Text: dk.textScale,
			ReadClipboard: func() []byte {
				data, err := pasteClipboard(ctx, dk.env, "")
				if err != nil {
					return nil
				}
				return data
			},
			WriteClipboard: func(data []byte) {
				_ = copyClipboard(ctx, dk.env, "", data)
			},
		}, demo.frame)
		if demo.closed {
			return nil // Esc: closed by the user
		}
		return err
	}})
}

// openGioApp opens app in a window of its own, as a process under the
// desktop (it outlives the terminal command that asked for it). Esc is
// the app's, not a close key: closing is the window's [x] or the app's
// own close.
func (dk *desktop) openGioApp(name string, mk func(th *material.Theme, close func()) GioApp) error {
	return dk.openGioSized(name, image.Point{}, mk)
}

// openGioSized opens app floating above the tiles at size (in dp; zero: a
// tile like any other). An app with a Window method is given its window
// (to start drags), one with Drop what is dropped on it.
func (dk *desktop) openGioSized(name string, size image.Point, mk func(th *material.Theme, close func()) GioApp) error {
	ctx := dk.ctx
	if ctx == nil {
		return errors.New("no desktop")
	}
	child := dk.env.Table.Spawn(ctx, dk.parent.PID, proc.Spec{Name: name, Main: func(ctx context.Context, p *proc.Proc) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel() // closes the window
		st := dk.style.Load()
		sz := dk.m.Size()
		var win *wm.Window
		var err error
		if size == (image.Point{}) {
			win, err = dk.m.NewWindow(ctx, name, max(200, sz.X*2/3), max(200, sz.Y*3/4))
		} else {
			win, err = dk.m.NewFloating(ctx, name, min(size.X*st.scale, sz.X*9/10), min(size.Y*st.scale, sz.Y*8/10))
		}
		if err != nil {
			return err
		}
		app := mk(gioTheme(st.theme, dk.assets.mono, dk.assets.bold), cancel)
		defer app.Closed()
		if a, ok := app.(interface {
			Window(context.Context, *proc.Proc, *wm.Window)
		}); ok {
			a.Window(ctx, p, win)
		}
		var drop func(wm.Drop) bool
		if a, ok := app.(interface{ Drop(wm.Drop) bool }); ok {
			drop = a.Drop
		}
		var wake <-chan struct{}
		if wk, ok := app.(interface{ Wake() <-chan struct{} }); ok {
			wake = wk.Wake()
		}
		err = gioapp.Run(ctx, win, gioapp.Options{
			Wake:  wake,
			Drop:  drop,
			Scale: float32(st.scale), Text: dk.textScale,
			ReadClipboard: func() []byte {
				data, err := pasteClipboard(ctx, dk.env, "")
				if err != nil {
					return nil
				}
				return data
			},
			WriteClipboard: func(data []byte) { _ = copyClipboard(ctx, dk.env, "", data) },
		}, app.Frame)
		if ctx.Err() != nil {
			return nil // closed by the app
		}
		return err
	}})
	dk.parent.Go(func(context.Context) { // an app that dies says so
		err := child.Wait(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		if dk.env.Log != nil {
			fmt.Fprintf(recorder{dk.env.Log}, "desktop: %s stopped: %v\n", name, err)
		}
		why, _, _ := strings.Cut(err.Error(), "\n")
		_ = notify(ctx, dk.env, name, name+" stopped", why, "")
	})
	return nil
}

// gofontMono is Go Mono's typeface name in gofont.Collection: every Gio
// app's text is monospace (proportional fonts break godeep's column
// layouts).
const gofontMono = "Go Mono"

// gioTheme is a Material theme in the desktop style's colors and font, so
// a Gio app looks like the chrome around it. The style's font (from
// godeep.db) comes first, Go's fonts behind it.
func gioTheme(t wm.Theme, mono, bold []byte) *material.Theme {
	th := material.NewTheme()
	faces := gofont.Collection()
	for _, b := range [][]byte{bold, mono} {
		if len(b) == 0 {
			continue
		}
		if f, err := opentype.ParseCollection(b); err == nil {
			faces = append(f, faces...)
		}
	}
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	th.Face = gofontMono // godeep's UI is monospace; the style's own font below
	if len(mono) > 0 {
		if f, err := opentype.ParseCollection(mono); err == nil && len(f) > 0 {
			th.Face = f[0].Font.Typeface
		}
	}
	nrgba := func(c color.RGBA) color.NRGBA { return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }
	th.Palette = material.Palette{
		Bg: nrgba(t.Background), Fg: nrgba(t.TextFocus),
		ContrastBg: nrgba(t.BarAccent), ContrastFg: nrgba(t.Background),
	}
	if t.Background.A == 0 {
		th.Palette = material.NewTheme().Palette
	}
	return th
}

// gioDemo is a small Material screen: a title, a counter button and a
// text field. Its state is the frame's own (one goroutine, no locks).
type gioDemo struct {
	th     *material.Theme
	close  func() // ends the window's process (Esc)
	closed bool
	clicks int
	btn    widget.Clickable
	field  widget.Editor
	list   widget.List
}

func (d *gioDemo) frame(gtx layout.Context) {
	// Esc closes the demo, whichever widget has the focus.
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && !d.closed {
			d.closed = true
			if d.close != nil {
				d.close()
			}
		}
	}
	paint.Fill(gtx.Ops, d.th.Bg)
	for d.btn.Clicked(gtx) {
		d.clicks++
	}
	d.field.SingleLine = true
	d.list.Axis = layout.Vertical
	in := layout.UniformInset(unit.Dp(24))
	rows := []layout.Widget{
		material.H4(d.th, "Gio on godeep").Layout,
		material.Body1(d.th, "Laid out by Gio, drawn on the CPU (cpurender), owned by this window's goroutine.").Layout,
		material.Caption(d.th, "Esc closes this demo · Cmd+D opens it again").Layout,
		func(gtx layout.Context) layout.Dimensions {
			return material.Button(d.th, &d.btn, fmt.Sprintf("Clicked %d times", d.clicks)).Layout(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			e := material.Editor(d.th, &d.field, "Type here")
			return widget.Border{Color: d.th.ContrastBg, CornerRadius: unit.Dp(6), Width: unit.Dp(1)}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(8)).Layout(gtx, e.Layout)
				})
		},
	}
	in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(d.th, &d.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, rows[i])
		})
	})
}
