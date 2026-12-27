package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/wm"
	"godeep/pkg/gioapp"
	"godeep/pkg/panel"
)

// Apps are Gio, the desktop's chrome is GDL (docs/os/GUI.md §9). openGio
// opens the Gio demo (Gio Demo in the apps; desktop -g 1) as a process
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
		th := gioTheme(st.theme, st.ttf, st.ttfBold)
		demo := &gioDemo{th: th, close: cancel}
		styleWake, stopStyle := dk.watchStyle()
		defer stopStyle()
		lastGen := st.gen
		err = gioapp.Run(ctx, win, gioapp.Options{
			Wake:  styleWake,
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
		}, func(gtx layout.Context) {
			if cur := dk.style.Load(); cur != nil && cur.gen != lastGen {
				lastGen = cur.gen
				applyGioTheme(th, cur.theme)
			}
			demo.frame(gtx)
		})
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
	return dk.openGioIn(name, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		if size == (image.Point{}) {
			return dk.m.NewWindowBeside(ctx, name, max(200, sz.X*2/3), max(200, sz.Y*3/4))
		}
		return dk.m.NewFloating(ctx, name, min(size.X*scale, sz.X*9/10), min(size.Y*scale, sz.Y*8/10))
	}, mk)
}

// openGioIn opens app in the window that open makes at the display's scale.
func (dk *desktop) openGioIn(name string, open func(ctx context.Context, scale int) (*wm.Window, error), mk func(th *material.Theme, close func()) GioApp) error {
	ctx := dk.ctx
	if ctx == nil {
		return errors.New("no desktop")
	}
	child := dk.env.Table.Spawn(ctx, dk.parent.PID, proc.Spec{Name: name, Main: func(ctx context.Context, p *proc.Proc) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel() // closes the window
		st := dk.style.Load()
		win, err := open(ctx, st.scale)
		if err != nil {
			return err
		}
		th := gioTheme(st.theme, st.ttf, st.ttfBold)
		app := mk(th, cancel)
		defer app.Closed()
		if a, ok := app.(interface {
			Window(context.Context, *proc.Proc, *wm.Window)
		}); ok {
			a.Window(ctx, p, win)
		}
		if a, ok := app.(interface {
			OnScreen(context.Context, screenWindow)
		}); ok {
			a.OnScreen(ctx, win)
		}
		var drop func(wm.Drop) bool
		if a, ok := app.(interface{ Drop(wm.Drop) bool }); ok {
			drop = a.Drop
		}
		var appWake <-chan struct{}
		if wk, ok := app.(interface{ Wake() <-chan struct{} }); ok {
			appWake = wk.Wake()
		}
		styleWake, stopStyle := dk.watchStyle()
		defer stopStyle()
		var wake <-chan struct{} = styleWake
		if appWake != nil {
			merged := make(chan struct{}, 1)
			wake = merged
			p.Go(func(pctx context.Context) {
				for {
					select {
					case <-pctx.Done():
						return
					case <-appWake:
					case <-styleWake:
					}
					select {
					case merged <- struct{}{}:
					default:
					}
				}
			})
		}
		rightClick := func(image.Point) { dk.popup(name, editMenu, dk.editRun) }
		if _, ok := app.(interface{ ContextMenus() }); ok {
			rightClick = nil // the app opens its own (rightclick.go)
		}
		var drawn func(gioapp.Times)
		if a, ok := app.(interface{ Drawn(gioapp.Times) }); ok {
			drawn = a.Drawn
		}
		var mayClose func() bool
		if a, ok := app.(interface{ MayClose() bool }); ok {
			mayClose = a.MayClose
		}
		lastGen := st.gen
		err = gioapp.Run(ctx, win, gioapp.Options{
			Drawn:      drawn,
			MayClose:   mayClose,
			Wake:       wake,
			Drop:       drop,
			RightClick: rightClick,
			Scale:      float32(st.scale), Text: dk.textScale,
			ReadClipboard: func() []byte {
				data, err := pasteClipboard(ctx, dk.env, "")
				if err != nil {
					return nil
				}
				return data
			},
			WriteClipboard: func(data []byte) { _ = copyClipboard(ctx, dk.env, "", data) },
		}, func(gtx layout.Context) {
			if cur := dk.style.Load(); cur != nil && cur.gen != lastGen {
				lastGen = cur.gen
				applyGioTheme(th, cur.theme)
			}
			app.Frame(gtx)
		})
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

// gioTheme is the house look (pkg/panel) in the desktop style's colors and
// font, so a Gio app looks like the Settings window and the chrome around it.
func gioTheme(t wm.Theme, mono, bold []byte) *material.Theme {
	t = resolveThemeColors(t)
	return panel.Theme(color.NRGBA(t.Background), color.NRGBA(t.TextFocus), color.NRGBA(t.BarAccent), mono, bold)
}

func applyGioTheme(th *material.Theme, t wm.Theme) {
	t = resolveThemeColors(t)
	panel.ApplyPalette(th, color.NRGBA(t.Background), color.NRGBA(t.TextFocus), color.NRGBA(t.BarAccent))
}

func resolveThemeColors(t wm.Theme) wm.Theme {
	if t.Background.A == 0 { // no style: godeep's
		if sheet, err := wm.Style(defaultStyle); err == nil {
			if d, _, err := wm.FromSheet(sheet, 1); err == nil {
				t = d
			}
		}
	}
	return t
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
	in := layout.UniformInset(style.PageInset)
	rows := []layout.Widget{
		panel.Title(d.th, "Gio on godeep"),
		panel.Note(d.th, "Laid out by Gio, drawn on the CPU (cpurender), owned by this window's goroutine."),
		func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, d.th, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Line(d.th, 14, "A button", d.th.Fg)),
					layout.Rigid(panel.Primary(d.th, &d.btn, fmt.Sprintf("Clicked %d times", d.clicks))))
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, d.th, func(gtx layout.Context) layout.Dimensions { return panel.Field(gtx, d.th, &d.field, "Type here") })
		},
		panel.Note(d.th, "Esc closes this demo · Cmd+D opens it again"),
	}
	in.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(d.th, &d.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return layout.Inset{Bottom: style.RowGap}.Layout(gtx, rows[i])
		})
	})
}
