package paint

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// mediaIcons are the shapes of the buttons, in a square of 24.
var mediaIcons = map[string]string{
	"play":       "M8 5v14l11-7z",
	"pause":      "M6 19h4V5H6v14zm8-14v14h4V5h-4z",
	"mute":       "M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z",
	"muted":      "M16.5 12c0-1.77-1.02-3.29-2.5-4.03v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51C20.63 14.91 21 13.5 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3L3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06c1.38-.31 2.63-.95 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4L9.91 6.09 12 8.18V4z",
	"exit":       "M5 16h3v3h2v-5H5v2zm3-8H5v2h5V5H8v3zm6 11h2v-3h3v-2h-5v5zm2-11V5h-2v5h5V8h-3z",
	"fullscreen": "M7 14H5v5h5v-2H7v-3zm-2-4h2V7h3V5H5v5zm12 7h-3v2h5v-5h-2v3zM14 5v2h3v3h2V5h-5z",
}

// scrim is how dark a video gets towards its bottom, for the controls to show:
// how far down, and the opacity of the black there.
var scrim = [...][2]float64{{0, 0}, {.081, .013}, {.155, .049}, {.225, .104}, {.29, .175}, {.353, .259}, {.412, .352}, {.471, .45},
	{.529, .55}, {.588, .648}, {.647, .741}, {.71, .825}, {.775, .896}, {.845, .951}, {.919, .987}, {1, 1}}

const (
	scrimH    = 112 // of the bottom of a video
	mediaIcon = 20
)

// media draws the controls of a media element, as Chromium does.
func (p painter) media(b *layout.Box) {
	if b.MediaFace == nil || b.ContentW <= 0 || b.ContentH <= 0 {
		return
	}
	n := b.Node
	video := n.Tag == "video"
	state := dom.Media{Muted: n.HasAttr("muted")}
	if n.Media != nil {
		state = *n.Media
	}
	x, y, w, h := b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0], b.ContentW, b.ContentH
	ink, bar := gray(0, 255), color.NRGBA{241, 243, 244, 255}
	switch {
	case video:
		if state.Away && b.Image != nil {
			return
		}
		ink = gray(255, 255)
		if b.Image == nil {
			p.rect(x, y, w, h, gray(0x33, 255))
		}
		x0, y0, x1, y1 := p.onPixels(x, y, w, h)
		stops := make([]skia.Stop, len(scrim))
		for i, s := range scrim {
			stops[i] = skia.Stop{At: s[0], Color: gray(0, uint8(math.Round(s[1]*255)))}
		}
		// A short video shows the lower part of it.
		full := math.Round(scrimH*p.s) / p.s
		if clip := snapped(x0*p.s, (y0+p.offY)*p.s, x1*p.s, (y1+p.offY)*p.s).Intersect(p.dst.Bounds()); !clip.Empty() {
			x, y, w, h := x0*p.s, (y1-full+p.offY)*p.s, (x1-x0)*p.s, full*p.s
			skia.FillGradient(p.dst.SubImage(clip).(*image.NRGBA), x, y, w, h, skia.Radii{}, skia.LinearGradient(x, y, w, h, 180, stops), p.opacity)
		}
	case b.Style.UsedDarkScheme:
		ink, bar = gray(255, 255), gray(59, 230)
	}
	if !video {
		top, high := layout.MediaBar(h)
		p.roundedRect(x, y+top, w, high, skia.Round(high/2), bar)
	}
	usable := hasSource(n)
	for _, m := range b.MediaParts(w, h) {
		mx, my := x+m.X, y+m.Y
		switch m.Kind {
		case "time":
			c := ink
			if !video {
				c.A = 222
			}
			base := my + (m.H-b.MediaFace.Ascent-b.MediaFace.Descent)/2 + b.MediaFace.Ascent
			skia.DrawText(p.dst, b.MediaFace.Scaled(p.s), m.Text, mx*p.s, math.Round((base+p.offY)*p.s), p.applyOpacity(c))
		case "timeline":
			track := ink
			track.A = 51
			if video {
				track.A = 77
			}
			p.fill(mx, my, m.W, m.H, 2, track)
			if state.Length > 0 {
				at, loaded := min(1, state.At/state.Length), min(1, state.Loaded/state.Length)
				if at > 0 && at < 1 { // to the middle of the thumb
					at += 6 / m.W * (1 - 2*at)
				}
				part, done := ink, ink
				part.A = 138
				if !video {
					done.A = 222
				}
				if loaded > 0 {
					p.fill(mx, my, m.W*max(at, loaded), m.H, 2, part)
				}
				if at > 0 {
					p.fill(mx, my, m.W*at, m.H, 2, done)
				}
			}
			if state.Length > 0 && state.Hot == m.Kind {
				thumb := ink
				if !video {
					thumb.A = 222
				}
				p.fill(mx+(m.W-12)*min(1, state.At/state.Length), my-4, 12, 12, 6, thumb)
			}
		case "under":
			c := color.NRGBA{32, 33, 36, 181}
			if !video {
				c.A = 15
			}
			p.fill(mx, my, m.W, m.H, m.H/2, c)
		case "volume":
			track, part, thumb := ink, ink, ink
			track.A, part.A = 77, 138
			if !video {
				track.A, thumb.A = 51, 222
			}
			p.fill(mx, my, m.W, m.H, 2, track)
			p.fill(mx, my, m.W*state.Volume, m.H, 2, part)
			if state.Hot == m.Kind {
				p.fill(mx+(m.W-12)*state.Volume, my-4, 12, 12, 6, thumb)
			}
		default:
			if usable && state.Hot == m.Kind && m.Kind != "mute" {
				c, d := color.NRGBA{32, 33, 36, 181}, 36.0
				if !video {
					c.A, d = 15, 32
				}
				p.fill(mx+(m.W-d)/2, my+(m.H-d)/2, d, d, d/2, c)
			}
			c := ink
			if !usable && (m.Kind != "menu" || video) || m.Kind == "fullscreen" && n.State&dom.Full == 0 && slices.Contains(strings.Fields(strings.ToLower(n.Get("controlslist"))), "nofullscreen") {
				c.A = 77
			}
			if m.Kind == "fullscreen" && n.State&dom.Full != 0 {
				m.Kind = "exit"
			}
			p.mediaButton(m, state, mx+(m.W-mediaIcon)/2, my+(m.H-mediaIcon)/2, c)
		}
	}
}

func (p painter) mediaButton(m layout.MediaPart, state dom.Media, x, y float64, c color.NRGBA) {
	const k = mediaIcon / 24.0
	kind := m.Kind
	switch {
	case kind == "menu":
		for _, cy := range [...]float64{6, 12, 18} {
			p.fill(x+10*k, y+(cy-2)*k, 4*k, 4*k, 2*k, c)
		}
		return
	case kind == "play" && state.Playing:
		kind = "pause"
	case kind == "mute" && state.Muted:
		kind = "muted"
	}
	skia.FillPath(p.dst, mediaIcons[kind], x*p.s, (y+p.offY)*p.s, k*p.s, p.applyOpacity(c))
}

// hasSource reports whether there is something for n to play.
func hasSource(n *dom.Node) bool {
	if n.Media != nil && (n.Media.Playing || n.Media.Length > 0) || n.Get("src") != "" {
		return true
	}
	for _, c := range n.Children {
		if c.Tag == "source" && c.Get("src") != "" {
			return true
		}
	}
	return false
}
