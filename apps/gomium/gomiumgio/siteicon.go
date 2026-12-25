package gomiumgio

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"net/url"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	xdraw "golang.org/x/image/draw"
)

// The globe of a site without an icon: ui/resources/default_200_percent/common
// of Chromium.
var (
	//go:embed pics/default_favicon.png
	globePNG []byte
	//go:embed pics/default_favicon_dark.png
	globeDarkPNG []byte

	globes = sync.OnceValue(func() (out [2]image.Image) {
		for i, b := range [][]byte{globePNG, globeDarkPNG} {
			out[i], _ = png.Decode(bytes.NewReader(b))
		}
		return out
	})
)

// tabIcon is a site's icon as the strip shows it.
type tabIcon struct {
	of image.Image
	px int
	op paint.ImageOp
}

func (ws *webState) icon() image.Image {
	if ws.away != nil {
		return ws.away.icon
	}
	return ws.page.Icon()
}

// siteIcon draws the icon of t's site, or the globe, in a box of side px at at.
func (w *Window) siteIcon(gtx layout.Context, t *Tab, at image.Point, px int) {
	if name := w.pageIcon(t.web.url()); name != "" {
		drawIcon(gtx, name, at.Add(image.Pt(px/2, px/2)), px, w.pal.icon)
		return
	}
	w.drawSite(gtx, &t.icon, t.web.icon(), at, px)
}

// pageIcon is ownIcon as it is in w.
func (w *Window) pageIcon(at string) string {
	if name := ownIcon(at); name != "product" || !w.incognito() {
		return name
	}
	return "incognito"
}

// ownIcon is the icon of one of Gomium's own pages
// (ChromeWebUIControllerFactory::GetFaviconResourceBytes), or "".
func ownIcon(at string) string {
	if !isBuiltInURL(at) {
		return ""
	}
	u, err := url.Parse(builtInURL(at))
	if err != nil || u.Scheme != "chrome" {
		return ""
	}
	return map[string]string{"history": "history", "bookmarks": "starred", "downloads": "download", "settings": "settings", "password-manager": "passwords", "newtab": "product"}[u.Host]
}

// drawSite draws img, or the globe if there is none; kept has it as it was
// drawn last.
func (w *Window) drawSite(gtx layout.Context, kept *tabIcon, img image.Image, at image.Point, px int) {
	if img == nil {
		img = globes()[0]
		if !w.pal.light {
			img = globes()[1]
		}
	}
	if img == nil || px <= 0 {
		return
	}
	if kept.of != img || kept.px != px {
		small := image.NewRGBA(image.Rect(0, 0, px, px))
		size, to := img.Bounds().Size(), small.Rect
		if size.X > size.Y {
			h := max(1, px*size.Y/size.X)
			to = image.Rect(0, (px-h)/2, px, (px-h)/2+h)
		} else if size.Y > size.X {
			wide := max(1, px*size.X/size.Y)
			to = image.Rect((px-wide)/2, 0, (px-wide)/2+wide, px)
		}
		xdraw.CatmullRom.Scale(small, to, img, img.Bounds(), xdraw.Src, nil)
		*kept = tabIcon{img, px, paint.NewImageOp(small)}
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: image.Pt(px, px)}.Push(gtx.Ops).Pop()
	kept.op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
