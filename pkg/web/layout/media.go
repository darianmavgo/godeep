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
	return n != nil && (n.Tag == "video" || n.Tag == "audio") &&
		n.State&dom.NoControls == 0 && (n.HasAttr("controls") || n.State&dom.WithControls != 0)
}

// MediaPart is a part of the controls of a media element. Its place is from
// the corner of what the element shows.
type MediaPart struct {
	Kind       string // play, mute, fullscreen, menu, timeline, volume (its slider), under (what lies below that and the mute button) or time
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
	volumeW    = 52 // the slider for the volume
	volumePad  = 16 // before it
	mediaThumb = 12 // what is held of a slider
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
	known, slider := false, false
	if m := b.Node.Media; m != nil {
		at, length, known, slider = m.At, m.Length, m.Length > 0, m.Slider
	}
	put := func(kind string, x, y, w, h float64) {
		parts = append(parts, MediaPart{Kind: kind, X: x, Y: y, W: w, H: h})
	}
	clock := func(s string, x, mid float64) float64 {
		w := b.MediaFace.Measure(s)
		parts = append(parts, MediaPart{Kind: "time", X: x, Y: mid - 8, W: w, H: 16, Text: s})
		return x + w
	}
	volume := func(muteX, mid float64) {
		if b.Node.Tag == "audio" {
			put("under", muteX+audioTap-100, mid-16, 100, 32)
		} else {
			put("under", muteX+videoTap-4-112, mid-18, 112, 36)
		}
		put("volume", muteX-volumeW, mid-trackH/2, volumeW, trackH)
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
			mute := right
			if slider && right-volumeW-volumePad >= x+2*trackPad {
				volume(mute, mid)
				right -= volumeW + volumePad
			}
			button("mute", mute)
			button("menu", mute+audioTap)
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
		if kind == "mute" && slider && len(right) == 3 && x-volumeW-volumePad >= videoTap {
			volume(x, mid)
		}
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
		if m.Kind == "timeline" || m.Kind == "volume" { // it is thin, so what is near it counts
			top, high = top-8, high+16
		}
		if m.Kind != "time" && m.Kind != "under" && x >= m.X && x < m.X+m.W && y >= top && y < top+high {
			return m.Kind, (x - m.X) / m.W
		}
	}
	return "", 0
}

// along is how far along a slider its thumb is if it is held at x, from the
// corner of what the element shows.
func (m MediaPart) along(x float64) float64 {
	return max(0, min(1, (x-m.X-mediaThumb/2)/(m.W-mediaThumb)))
}

// MediaAlong is how far along the slider kind is held at x, from the corner of
// the box of b.
func (b *Box) MediaAlong(kind string, x float64) float64 {
	for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
		if m.Kind == kind {
			return m.along(x - b.BorderW[3] - b.Pad[3])
		}
	}
	return 0
}

// MediaKeeps reports whether the page hears nothing of a press at x, y, from the
// corner of the box of b: all of the player of audio keeps those, and of a video
// the row of buttons and the time line.
func (b *Box) MediaKeeps(x, y float64) bool {
	x -= b.BorderW[3] + b.Pad[3]
	y -= b.BorderW[0] + b.Pad[0]
	if b.MediaFace == nil || x < 0 || x >= b.ContentW || y < 0 || y >= b.ContentH {
		return false
	}
	if b.Node.Tag == "audio" {
		top, high := MediaBar(b.ContentH)
		return y >= top && y < top+high
	}
	for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
		switch m.Kind {
		case "play":
			if y >= m.Y && y < m.Y+m.H {
				return true
			}
		case "timeline":
			if x >= m.X && x < m.X+m.W && y >= m.Y-8 && y < m.Y+m.H+8 {
				return true
			}
		}
	}
	return false
}

// MediaPanelAt reports whether y, from the corner of the box of b, is at the
// height of the controls.
func (b *Box) MediaPanelAt(y float64) bool {
	y -= b.BorderW[0] + b.Pad[0]
	for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
		if (m.Kind == "play" || m.Kind == "timeline") && y >= m.Y-8 && y < m.Y+m.H+8 {
			return true
		}
	}
	return false
}

// MediaVolumeAt reports whether x, y, from the corner of the box of b, is where
// the slider for the volume is open for: the mute button, and the slider itself
// once it is there.
func (b *Box) MediaVolumeAt(x, y float64) bool {
	x -= b.BorderW[3] + b.Pad[3]
	y -= b.BorderW[0] + b.Pad[0]
	for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
		if (m.Kind == "mute" || m.Kind == "under") && x >= m.X && x < m.X+m.W && y >= m.Y && y < m.Y+m.H {
			return true
		}
	}
	return false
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
