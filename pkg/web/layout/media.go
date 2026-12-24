package layout

import (
	"fmt"
	"math"
	"strings"

	"godeep/pkg/web/dom"
)

// HasControls reports whether the browser draws the controls of the media
// element n.
func HasControls(n *dom.Node) bool {
	return n != nil && (n.Tag == "video" || n.Tag == "audio") && n.HasAttr("controls")
}

// MediaPart is a part of the controls of a media element. Its place is from
// the corner of what the element shows.
type MediaPart struct {
	Kind       string // play, mute, fullscreen, menu, timeline or time
	X, Y, W, H float64
	Text       string // of the time
}

// The sizes are those of mediaControls.css in Chromium.
const (
	mediaPad   = 10 // beside the controls of audio
	audioTap   = 32 // a button of audio
	videoTap   = 48 // and of video
	trackH     = 4
	trackPad   = 16
	audioMost  = 54 // the height of the bar of audio
	trackBelow = 20 // under the time line of a video
)

// MediaBar is where the bar of an audio element h high begins, and how high it is.
func MediaBar(h float64) (y, height float64) {
	height = min(h, audioMost)
	return h - height, height
}

// MediaParts are the controls that fit the media element n when it is w wide
// and h high, as Chromium picks them.
func (b *Box) MediaParts(w, h float64) (parts []MediaPart) {
	if b.MediaFace == nil {
		return nil
	}
	var at, length float64
	known := false
	if m := b.Node.Media; m != nil {
		at, length, known = m.At, m.Length, m.Length > 0
	}
	put := func(kind string, x, y, w, h float64) {
		parts = append(parts, MediaPart{Kind: kind, X: x, Y: y, W: w, H: h})
	}
	clock := func(s string, x, mid float64) float64 {
		w := b.MediaFace.Measure(s)
		parts = append(parts, MediaPart{Kind: "time", X: x, Y: mid - 8, W: w, H: 16, Text: s})
		return x + w
	}
	now, whole := MediaTime(at), " / "+MediaTime(length)
	if b.Node.Tag == "audio" {
		top, high := MediaBar(h)
		mid := top + high/2
		button := func(kind string, x float64) { put(kind, x, mid-audioTap/2, audioTap, audioTap) }
		room := w - 2*mediaPad - audioTap
		if room < 0 {
			return nil
		}
		button("play", mediaPad)
		x, right := float64(mediaPad+audioTap), w-mediaPad
		short, long := estimate(now), estimate(now)+9+estimate(MediaTime(length))
		switch {
		case room >= audioTap+long+audioTap:
			x = clock(now+whole, x+5, mid)
			right = max(right-2*audioTap, x+2*trackPad) // the bar cuts off what is too far
			button("mute", right)
			button("menu", right+audioTap)
		case room >= audioTap+short:
			x = clock(now, x+5, mid)
			right = max(right-audioTap, x+2*trackPad)
			button("mute", right)
		case room >= audioTap:
			button("menu", max(right-audioTap, x+2*trackPad))
			return parts
		default:
			return parts
		}
		if left, end := x+trackPad, right-trackPad; end-left >= trackH {
			put("timeline", left, mid-trackH/2, end-left, trackH)
		}
		return parts
	}
	mid := h - videoTap/2
	if h >= videoTap+trackH+trackBelow {
		mid -= trackH + trackBelow
		if w > 2*trackPad {
			put("timeline", trackPad, h-trackBelow-trackH, w-2*trackPad, trackH)
		}
	}
	// The ones on the right, from the edge.
	right := []string{"menu", "fullscreen", "mute"}
	switch n := math.Floor(w / videoTap); {
	case n < 1:
		return parts
	case n < 2:
		right = nil
	case n < 3:
		right = right[2:]
	case n < 4:
		right = right[1:]
	}
	button := func(kind string, x float64) { put(kind, x, mid-videoTap/2, videoTap, videoTap) }
	button("play", 0)
	if len(right) == 0 {
		return parts
	}
	x := w
	if len(right) < 3 {
		x = float64(videoTap * (1 + len(right)))
	}
	for _, kind := range right {
		x -= videoTap
		button(kind, x)
	}
	switch room := x - videoTap; {
	case known && room >= b.MediaFace.Measure(now+whole):
		clock(now+whole, videoTap, mid)
	case room >= b.MediaFace.Measure(now):
		clock(now, videoTap, mid)
	}
	return parts
}

// estimate is how wide Chromium takes a time to be when it picks what fits.
func estimate(s string) float64 {
	colons := strings.Count(s, ":")
	return float64(8*(len(s)-colons) + 3*colons)
}

// MediaTime is a time in seconds as media controls show it.
func MediaTime(s float64) string {
	if math.IsNaN(s) || math.IsInf(s, 0) {
		s = 0
	}
	n := int(math.Abs(s))
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

// MediaPartAt is the part of the controls at x, y in the media element of b,
// from the corner of its box, and how far along the time line that is.
func (b *Box) MediaPartAt(x, y float64) (kind string, along float64) {
	x -= b.BorderW[3] + b.Pad[3]
	y -= b.BorderW[0] + b.Pad[0]
	for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
		top, high := m.Y, m.H
		if m.Kind == "timeline" { // it is thin, so what is near it counts
			top, high = top-8, high+16
		}
		if m.Kind != "time" && x >= m.X && x < m.X+m.W && y >= top && y < top+high {
			return m.Kind, (x - m.X) / m.W
		}
	}
	return "", 0
}

// ControlsTop is where the buttons of a video begin that is w wide and h high:
// its subtitles stay above them.
func (b *Box) ControlsTop(w, h float64) float64 {
	top := h
	for _, m := range b.MediaParts(w, h) {
		if m.Kind != "time" {
			top = min(top, m.Y)
		}
	}
	return top
}
