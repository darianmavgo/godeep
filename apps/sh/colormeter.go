package sh

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
)

const colorMeterTitle = "Color Meter"

func init() {
	builtins["colormeter"] = builtin{
		"colormeter [-text]: macOS-style Digital Color Meter (samples RGB, Hex, and HSL under the pointer)",
		colorMeterCmd,
	}
}

func rgbToHex(c color.RGBA) string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func rgbToHSL(c color.RGBA) (h, s, l int) {
	r := float64(c.R) / 255
	g := float64(c.G) / 255
	b := float64(c.B) / 255
	hi := max(r, max(g, b))
	lo := min(r, min(g, b))
	lf := (hi + lo) / 2
	var hf, sf float64
	if hi != lo {
		d := hi - lo
		if lf > 0.5 {
			sf = d / (2 - hi - lo)
		} else {
			sf = d / (hi + lo)
		}
		switch hi {
		case r:
			hf = (g - b) / d
			if g < b {
				hf += 6
			}
		case g:
			hf = (b-r)/d + 2
		case b:
			hf = (r-g)/d + 4
		}
		hf /= 6
	}
	return int(math.Round(hf * 360)), int(math.Round(sf * 100)), int(math.Round(lf * 100))
}

func colorMeterCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	wantText := len(args) > 0 && args[0] == "-text"
	if !wantText && env.OpenGio != nil {
		return env.OpenGio(ctx, colorMeterTitle, newColorMeterApp(env, env.desk))
	}
	if env.desk == nil || env.desk.m == nil {
		return errNeedsDesktop("colormeter")
	}
	p := env.desk.m.PointerAt(ctx)
	c, ok := env.desk.m.PixelAt(ctx, p)
	if !ok {
		return fmt.Errorf("colormeter: cannot sample pixel at %v", p)
	}
	h, s, l := rgbToHSL(c)
	fmt.Fprintf(env.out(), "(%d, %d)  %s  rgb(%d, %d, %d)  hsl(%d, %d%%, %d%%)\n", p.X, p.Y, rgbToHex(c), c.R, c.G, c.B, h, s, l)
	return nil
}

func (dk *desktop) openColorMeter(_ context.Context) {
	_ = dk.openGioIn(colorMeterTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(320*scale, max(240, sz.X-40))
		h := min(230*scale, max(180, sz.Y-60))
		return dk.m.NewWindow(ctx, colorMeterTitle, w, h)
	}, newColorMeterApp(dk.env, dk))
}

type colorMeterApp struct {
	env   Env
	dk    *desktop
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	mu    sync.Mutex
	pos   image.Point
	col   color.RGBA
	ok    bool
	note  string
	copyB widget.Clickable
}

func newColorMeterApp(env Env, dk *desktop) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		return &colorMeterApp{env: env, dk: dk, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1)}
	}
}

func (a *colorMeterApp) Closed()               {}
func (a *colorMeterApp) Wake() <-chan struct{} { return a.wake }
func (a *colorMeterApp) Window(ctx context.Context, p *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	if p != nil {
		p.Go(func(pctx context.Context) {
			tk := time.NewTicker(66 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-tk.C:
					if a.dk != nil && a.dk.m != nil {
						pt := a.dk.m.PointerAt(pctx)
						c, ok := a.dk.m.PixelAt(pctx, pt)
						a.mu.Lock()
						a.pos, a.col, a.ok = pt, c, ok
						a.mu.Unlock()
					}
					select {
					case a.wake <- struct{}{}:
					default:
					}
				case <-pctx.Done():
					return
				}
			}
		})
	}
}

func (a *colorMeterApp) Frame(gtx layout.Context) {
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	a.mu.Lock()
	pt, c, ok, note := a.pos, a.col, a.ok, a.note
	a.mu.Unlock()

	hex := rgbToHex(c)
	h, s, lv := rgbToHSL(c)
	if a.copyB.Clicked(gtx) && ok {
		_ = copyClipboard(a.ctx, a.env, "", []byte(hex))
		a.mu.Lock()
		a.note = "Copied " + hex
		a.mu.Unlock()
	}

	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(panel.Title(th, colorMeterTitle)),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sz := image.Pt(gtx.Dp(64), gtx.Dp(64))
							panel.Rounded(gtx, image.Rectangle{Max: sz}, 8, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 0xff})
							return layout.Dimensions{Size: sz}
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(th, 18, hex)
									lbl.Font.Weight = font.Bold
									return lbl.Layout(gtx)
								}),
								layout.Rigid(panel.Line(th, 12, fmt.Sprintf("RGB  %d, %d, %d", c.R, c.G, c.B), l.Text)),
								layout.Rigid(panel.Line(th, 12, fmt.Sprintf("HSL  %d°, %d%%, %d%%", h, s, lv), l.Muted)),
								layout.Rigid(panel.Line(th, 11, fmt.Sprintf("POS  %d, %d", pt.X, pt.Y), l.Muted)),
							)
						}),
					)
				})
			}),
			layout.Flexed(1, layout.Spacer{}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Line(th, 11, note, l.Accent)),
					layout.Rigid(panel.Primary(th, &a.copyB, "Copy Hex")),
				)
			}),
		)
	})
}
