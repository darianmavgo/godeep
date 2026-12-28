package sh

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"io"
	"io/fs"
	"path"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"godeep/pkg/panel"
	"github.com/darianmavgo/puremedia/pic"
)

const previewTitle = "Preview"

func init() {
	builtins["preview"] = builtin{
		"preview [PATH]: macOS-style image & document viewer (zoom, rotate 90°, Set as Wallpaper)",
		previewCmd,
	}
}

// rotateRGBA90 returns a new *image.RGBA rotated 90 degrees clockwise.
func rotateRGBA90(src *image.RGBA) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return &image.RGBA{}
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := range h {
		for x := range w {
			s := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			d := dst.PixOffset(h-1-y, x)
			copy(dst.Pix[d:d+4], src.Pix[s:s+4])
		}
	}
	return dst
}

func previewCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	p := ""
	if len(args) > 0 {
		p = args[0]
	}
	if env.OpenGio != nil {
		return env.OpenGio(ctx, previewTitle, newPreviewApp(env, env.desk, p))
	}
	if p == "" {
		return fmt.Errorf("usage: preview PATH")
	}
	v, rel, err := openPath(ctx, env, p)
	if err != nil {
		return err
	}
	fi, err := fs.Stat(v, rel)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "preview: %s (%s)\n", p, size(fi.Size()))
	return nil
}

func (dk *desktop) openPreview(_ context.Context, p string) {
	_ = dk.openGioIn(previewTitle, func(ctx context.Context, scale int) (*wm.Window, error) {
		sz := dk.m.Size()
		w := min(720*scale, max(440, sz.X-40))
		h := min(540*scale, max(340, sz.Y-60))
		return dk.m.NewWindow(ctx, previewTitle, w, h)
	}, newPreviewApp(dk.env, dk, p))
}

type previewApp struct {
	env   Env
	dk    *desktop
	th    *material.Theme
	close func()
	ctx   context.Context
	wake  chan struct{}

	path    string
	loaded  bool
	rgba    *image.RGBA
	imgOp   paint.ImageOp
	text    string
	info    string
	zoom    float32
	zoomInB widget.Clickable
	zoomOut widget.Clickable
	zoom100 widget.Clickable
	rotB    widget.Clickable
	wallB   widget.Clickable
	scroll  widget.List
}

func newPreviewApp(env Env, dk *desktop, p string) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		a := &previewApp{env: env, dk: dk, th: th, close: close, ctx: context.Background(), wake: make(chan struct{}, 1), path: p, zoom: 1.0}
		a.scroll.Axis = layout.Vertical
		return a
	}
}

func (a *previewApp) Closed()               {}
func (a *previewApp) Wake() <-chan struct{} { return a.wake }
func (a *previewApp) Window(ctx context.Context, _ *proc.Proc, _ *wm.Window) {
	a.ctx = ctx
	a.load()
}

func (a *previewApp) load() {
	a.loaded = true
	if a.path == "" {
		a.text = "No file selected.\n\nRun `preview /Volumes/GODEEPDATA/path/to/image.png` or open a file from Files."
		return
	}
	v, rel, err := openPath(a.ctx, a.env, a.path)
	if err != nil {
		a.text = err.Error()
		return
	}
	f, err := v.Open(rel)
	if err != nil {
		a.text = err.Error()
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil {
		a.text = err.Error()
		return
	}
	if isPicture(a.path) {
		img, _, err := pic.Decode(data)
		if err != nil {
			a.text = err.Error()
			return
		}
		b := img.Bounds()
		rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
		a.rgba = rgba
		a.imgOp = paint.NewImageOp(rgba)
		a.info = fmt.Sprintf("%d × %d px · %s", b.Dx(), b.Dy(), size(int64(len(data))))
		return
	}
	a.text = strings.ToValidUTF8(string(data), "")
	a.info = size(int64(len(data)))
}

func (a *previewApp) Frame(gtx layout.Context) {
	if !a.loaded {
		a.load()
	}
	th := a.th
	l := panel.Look(th)
	paint.Fill(gtx.Ops, l.Page)

	if a.zoomInB.Clicked(gtx) {
		a.zoom = min(4.0, a.zoom*1.25)
	}
	if a.zoomOut.Clicked(gtx) {
		a.zoom = max(0.25, a.zoom/1.25)
	}
	if a.zoom100.Clicked(gtx) {
		a.zoom = 1.0
	}
	if a.rotB.Clicked(gtx) && a.rgba != nil {
		a.rgba = rotateRGBA90(a.rgba)
		a.imgOp = paint.NewImageOp(a.rgba)
		b := a.rgba.Bounds()
		a.info = fmt.Sprintf("%d × %d px", b.Dx(), b.Dy())
	}
	if a.wallB.Clicked(gtx) && a.path != "" && a.dk != nil {
		_, _ = changePref(a.ctx, a.env, "appearance", defAppearance, func(ap *appearancePref) error {
			ap.Wallpaper = a.path
			return nil
		})
		a.dk.refresh(a.ctx)
		a.info = "Set as wallpaper"
	}

	title := previewTitle
	if a.path != "" {
		title = path.Base(a.path)
	}

	layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				ch := []layout.FlexChild{
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(panel.Title(th, title)),
							layout.Rigid(panel.Line(th, 11, a.info, l.Muted)),
						)
					}),
				}
				if a.rgba != nil {
					ch = append(ch,
						layout.Rigid(panel.Button(th, &a.zoomOut, "−")),
						layout.Rigid(layout.Spacer{Width: 4}.Layout),
						layout.Rigid(panel.Button(th, &a.zoom100, fmt.Sprintf("%d%%", int(a.zoom*100+0.5)))),
						layout.Rigid(layout.Spacer{Width: 4}.Layout),
						layout.Rigid(panel.Button(th, &a.zoomInB, "+")),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(panel.Button(th, &a.rotB, "Rotate 90°")),
					)
					if isWallpaperAsset(a.path) {
						ch = append(ch, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(panel.Primary(th, &a.wallB, "Set as Wallpaper")))
					}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, ch...)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Card(gtx, th, func(gtx layout.Context) layout.Dimensions {
					if a.rgba != nil {
						sz := a.rgba.Bounds().Size()
						room := gtx.Constraints.Max
						if sz.X == 0 || sz.Y == 0 {
							return layout.Dimensions{Size: room}
						}
						fit := min(float32(room.X)/float32(sz.X), float32(room.Y)/float32(sz.Y), 1)
						k := fit * a.zoom
						dw, dh := int(k*float32(sz.X)), int(k*float32(sz.Y))
						at := image.Pt((room.X-dw)/2, (room.Y-dh)/2)
						defer gioclip.Rect{Max: room}.Push(gtx.Ops).Pop()
						defer op.Offset(at).Push(gtx.Ops).Pop()
						defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(k, k))).Push(gtx.Ops).Pop()
						defer gioclip.Rect{Max: sz}.Push(gtx.Ops).Pop()
						a.imgOp.Add(gtx.Ops)
						paint.PaintOp{}.Add(gtx.Ops)
						return layout.Dimensions{Size: room}
					}
					return material.List(th, &a.scroll).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						lbl := material.Label(th, 13, a.text)
						return lbl.Layout(gtx)
					})
				})
			}),
		)
	})
}
