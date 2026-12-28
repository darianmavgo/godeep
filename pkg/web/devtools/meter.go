package devtools

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	skia "github.com/darianmavgo/gomium/web/raster"
)

// The frame rate meter of Rendering, as Chromium's compositor draws it in the corner of
// the page (cc/layers/heads_up_display_layer_impl.cc, cc/metrics/frame_sorter.cc).

const (
	// FrameTime is how long a frame of a page is.
	FrameTime = time.Second / 60

	meterFrames = 180
	meterWidth  = meterFrames + 16
	meterHeight = 91 + 37
	// restFrame is after how long the next frame isn't one of the same movement.
	restFrame = 100 * time.Millisecond
	// readFor is how long a number stays, that it can be read.
	readFor = 250 * time.Millisecond
)

// Meter counts the frames of a window.
type Meter struct {
	frames []bool // the last ones, the newest at the end: whether each was drawn in time
	last   time.Time
	wanted bool // when that was drawn, the page asked for another

	rate float64 // as it is written
	read time.Time
}

// Frame is one that is drawn at a time. more says that the page wants another after it.
func (m *Meter) Frame(at time.Time, more bool) {
	if gap := at.Sub(m.last); !m.last.IsZero() && (m.wanted || gap < restFrame) {
		for range min(int(math.Round(float64(gap)/float64(FrameTime)))-1, meterFrames) {
			m.frames = append(m.frames, false)
		}
	}
	m.frames = append(m.frames, true)
	m.frames = m.frames[max(0, len(m.frames)-meterFrames):]
	m.last, m.wanted = at, more
	if at.Sub(m.read) > readFor {
		m.rate, m.read = m.average(), at
	}
}

// average is of all frames that the meter has room for, so it rises from zero.
func (m *Meter) average() float64 {
	drawn := 0
	for _, ok := range m.frames {
		if ok {
			drawn++
		}
	}
	return float64(100*drawn/meterFrames) / 100 / FrameTime.Seconds()
}

// Picture is the meter, with scale pixels in one of the window's.
func (m *Meter) Picture(scale float64) *image.NRGBA {
	px := func(v float64) int { return int(math.Round(v * scale)) }
	img := image.NewNRGBA(image.Rect(0, 0, px(meterWidth), px(meterHeight)))
	fill := func(x, y, w, h float64, c color.NRGBA) {
		skia.FillRect(img, float64(px(x)), float64(px(y)), float64(max(1, px(x+w)-px(x))), float64(max(1, px(y+h)-px(y))), c)
	}
	fonts := skia.NewFonts()
	text := func(s string, x, y, size float64, c color.NRGBA, right bool) {
		face := fonts.Face("Arial", size*scale, 400, false)
		if x *= scale; right {
			x -= face.Measure(s)
		}
		skia.DrawText(img, face, s, x, y*scale, c)
	}
	var (
		title = color.NRGBA{232, 232, 232, 255}
		green = color.NRGBA{0, 255, 0, 255}
		line  = color.NRGBA{0, 255, 0, 64}
	)
	const left, top, bottom = 4, 45, 85 // of the graph
	fill(0, 0, meterWidth, meterHeight, color.NRGBA{A: 217})
	text("Frame Rate", left, 17, 13, title, false)
	rate := "n/a"
	if len(m.frames) > 0 {
		rate = fmt.Sprintf("%5.1f fps", m.rate)
	}
	text(rate, left+meterFrames+8, 37, 12, green, true)
	fill(left, top-1, meterFrames, 1, line)
	fill(left, bottom, meterFrames, 1, line)
	for i, ok := range m.frames {
		c := color.NRGBA{174, 221, 255, 191}
		if !ok {
			c = color.NRGBA{202, 91, 29, 255}
		}
		fill(float64(left+meterFrames-len(m.frames)+i), top, 1, bottom-top, c)
	}
	text("GPU raster", left, 91+16, 13, title, false)
	text("off", meterWidth-4, 91+32, 12, color.NRGBA{255, 0, 0, 255}, true)
	return img
}

// Meter is the frame rate meter, nil while it isn't asked for.
func (o *Overlay) Meter() *Meter { return o.meter }

func (o *Overlay) setMeter(on bool) {
	if on == (o.meter != nil) {
		return
	}
	if o.meter = nil; on {
		o.meter = &Meter{}
	}
	o.changed()
}

// shows is a command that turns something on or off.
func (o *Overlay) shows(set func(on bool)) Command {
	return func(c *Call) (any, error) {
		var in struct{ Show bool }
		if err := need(c, "show"); err != nil {
			return nil, err
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		set(in.Show)
		return nil, nil
	}
}
