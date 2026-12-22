package sh

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
)

// The controls on a film, as YouTube has them: a red bar that can be
// dragged, play, next, volume and the time at the left, full screen at the
// right. They come with the pointer, stay while the film is paused and go
// after three seconds. A click on the picture plays or pauses, two make it
// full screen.

var (
	filmRed    = color.NRGBA{0xff, 0x00, 0x33, 255} // the bar, from here
	filmPink   = color.NRGBA{0xff, 0x27, 0x91, 255} // to here at its end
	filmWhite  = color.NRGBA{255, 255, 255, 255}
	filmTrack  = color.NRGBA{255, 255, 255, 70}
	filmShadow = color.NRGBA{0, 0, 0, 150}
)

const (
	controlsStay = 3 * time.Second
	bezelTime    = 500 * time.Millisecond
	doubleClick  = 400 * time.Millisecond
)

// filmState is what the controls show.
type filmState struct {
	pos, length  time.Duration
	paused       bool
	ended        bool
	volume       int
	muted        bool
	more         bool // another film follows
	full, window bool
}

// filmControls is the controls' own state: the pointer and what it did. It
// belongs to the view's goroutine.
type filmControls struct {
	filmState
	scale float32 // pixels a point
	area  image.Rectangle

	at       image.Point
	inside   bool
	stateSet bool      // true once the first filmState has been received
	moved    time.Time // the pointer (or volume OSD), last
	drag     string    // what is held: "bar", "volume"
	clicked time.Time
	bezel   time.Time // the sign in the middle began
}

// visible says whether the controls are up.
func (c *filmControls) visible(now time.Time) bool {
	return c.paused || c.ended || c.drag != "" || c.inside && now.Sub(c.moved) < controlsStay
}

// lively says whether something moves though the film doesn't.
func (c *filmControls) lively(now time.Time) bool { return now.Sub(c.bezel) < bezelTime }

func (c *filmControls) px(v float32) int { return int(v*c.unit() + 0.5) }

// unit is pixels a point, less in a small window.
func (c *filmControls) unit() float32 {
	s := max(c.scale, 1)
	return max(min(s, float32(c.area.Dx())/420), 0.5)
}

// box is where a part of the controls is.
func (c *filmControls) box(part string) image.Rectangle {
	a, side, row := c.area, c.px(12), c.px(48)
	button := func(x int) image.Rectangle { return image.Rect(x, a.Max.Y-row, x+c.px(42), a.Max.Y) }
	x := a.Min.X + side - c.px(6)
	switch part {
	case "bar":
		return image.Rect(a.Min.X+side, a.Max.Y-row-c.px(4), a.Max.X-side, a.Max.Y-row)
	case "play":
		return button(x)
	case "next":
		if !c.more {
			return image.Rectangle{}
		}
		return button(x + c.px(42))
	case "full":
		if !c.window {
			return image.Rectangle{}
		}
		return button(a.Max.X - side + c.px(6) - c.px(42))
	}
	x += c.px(42)
	if c.more {
		x += c.px(42)
	}
	switch part {
	case "mute":
		return button(x)
	case "volume":
		y := a.Max.Y - row/2
		return image.Rect(x+c.px(44), y-c.px(1.5), x+c.px(44+56), y+c.px(1.5))
	case "time":
		return image.Rect(x+c.px(44+56+12), a.Max.Y-row, a.Max.X-side-c.px(48), a.Max.Y)
	}
	return image.Rectangle{}
}

// on is the part of the controls at p, "" for the picture.
func (c *filmControls) on(p image.Point) string {
	grown := func(part string, x, y float32) bool {
		return p.In(c.box(part).Inset(-c.px(y)).Union(c.box(part).Inset(-c.px(x)))) && !c.box(part).Empty()
	}
	switch {
	case grown("volume", 8, 10):
		return "volume"
	case grown("bar", 4, 7):
		return "bar"
	}
	for _, part := range []string{"play", "next", "mute", "full"} {
		if p.In(c.box(part)) {
			return part
		}
	}
	if p.Y >= c.area.Max.Y-c.px(48) {
		return "row"
	}
	return ""
}

// along is how far p is along a part, 0 to 1.
func (c *filmControls) along(part string, p image.Point) float64 {
	b := c.box(part)
	return min(max(float64(p.X-b.Min.X)/float64(max(b.Dx(), 1)), 0), 1)
}

// event takes an event of the window and returns what the user wants, "":
// nothing. Operations are livePlayer.apply's, and "full" and "escape".
func (c *filmControls) event(e input.Event, now time.Time) string {
	held := func() string {
		if c.drag == "volume" {
			return fmt.Sprintf("vol:=%d", int(c.along("volume", c.at)*100+0.5))
		}
		return fmt.Sprintf("to:%d", int64(c.along("bar", c.at)*float64(c.length)))
	}
	switch e.Kind {
	case input.Absolute:
		p := image.Pt(int(e.X), int(e.Y))
		if p == c.at && c.inside {
			return ""
		}
		c.at, c.inside, c.moved = p, true, now
		if c.drag != "" {
			return held()
		}
	case input.Wheel:
		if e.DY != 0 && c.on(c.at) == "volume" {
			return fmt.Sprintf("vol:%+d", 5*sign(int(e.DY)))
		}
	case input.Button:
		if e.Code != 0 {
			return ""
		}
		c.moved = now
		if !e.Down {
			c.drag = ""
			return ""
		}
		part := ""
		if c.visible(now) {
			part = c.on(c.at)
		}
		switch part {
		case "bar", "volume":
			c.drag = part
			return held()
		case "play":
			return "toggle"
		case "row":
			return ""
		case "":
			if now.Sub(c.clicked) < doubleClick && c.window {
				c.clicked = time.Time{}
				return "full"
			}
			c.clicked = now
			return "toggle"
		}
		return part // next, mute, full
	case input.KeyDown, input.KeyRepeat:
		op := movieKey(e)
		if e.Kind == input.KeyRepeat && !strings.Contains(op, ":") && op != "back" && op != "forward" {
			return ""
		}
		if n, ok := strings.CutPrefix(op, "tenth:"); ok {
			k, _ := strconv.Atoi(n)
			return fmt.Sprintf("to:%d", int64(c.length)*int64(k)/10)
		}
		if strings.HasPrefix(op, "vol") || op == "mute" {
			c.inside, c.moved = true, now // shows how loud it is now
		}
		return op
	}
	return ""
}

func sign(v int) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// set takes a new state. A film that stops or goes on says so in the
// middle.
func (c *filmControls) set(s filmState, now time.Time) {
	if s.paused != c.paused && !s.ended && !c.ended {
		c.bezel = now
	}
	if c.stateSet && (s.volume != c.volume || s.muted != c.muted) {
		c.inside, c.moved = true, now // show volume controls on F10/F11/F12 and auto-hide after controlsStay
	}
	c.stateSet = true
	c.filmState = s
}

// draw puts the controls over the picture.
func (c *filmControls) draw(s gpu.Surface, now time.Time) {
	if c.area.Empty() {
		return
	}
	if age := now.Sub(c.bezel); age < bezelTime {
		c.drawBezel(s, float32(age)/float32(bezelTime))
	}
	if !c.visible(now) {
		return
	}
	a := c.area
	scrim := image.Rect(a.Min.X, max(a.Min.Y, a.Max.Y-c.px(110)), a.Max.X, a.Max.Y)
	gpu.Gradient(s, scrim, color.NRGBA{}, color.NRGBA{A: 190}, true)

	// The bar.
	bar, hot := c.box("bar"), c.drag == "bar" || c.inside && c.on(c.at) == "bar"
	if hot {
		bar.Min.Y -= c.px(2)
	}
	pos := c.pos
	if c.ended {
		pos = c.length
	}
	done := bar.Min.X
	if c.length > 0 {
		done += int(float64(bar.Dx()) * min(max(float64(pos)/float64(c.length), 0), 1))
	}
	gpu.Blend(s, image.Rect(done, bar.Min.Y, bar.Max.X, bar.Max.Y), filmTrack)
	split := bar.Min.X + bar.Dx()*4/5 // red until here, then towards pink
	gpu.Blend(s, image.Rect(bar.Min.X, bar.Min.Y, min(done, split), bar.Max.Y), filmRed)
	for x := split; x < done; x++ {
		k := (x - split) * 255 / max(bar.Max.X-split, 1)
		mix := func(a, b uint8) uint8 { return uint8((int(a)*(255-k) + int(b)*k) / 255) }
		gpu.Blend(s, image.Rect(x, bar.Min.Y, x+1, bar.Max.Y),
			color.NRGBA{mix(filmRed.R, filmPink.R), mix(filmRed.G, filmPink.G), mix(filmRed.B, filmPink.B), 255})
	}
	if hot {
		gpu.Circle(s, float32(done), float32(bar.Min.Y+bar.Max.Y)/2, 6.5*c.unit(), filmRed)
		at := c.along("bar", c.at)
		c.label(s, filmTime(time.Duration(at*float64(c.length))), c.at.X, bar.Min.Y-c.px(30))
	}

	play := "pause"
	switch {
	case c.ended:
		play = "replay"
	case c.paused:
		play = "play"
	}
	c.icon(s, c.box("play"), play)
	if c.more {
		c.icon(s, c.box("next"), "next")
	}
	level := c.volume
	if c.muted {
		level = 0
	}
	switch {
	case level == 0:
		c.icon(s, c.box("mute"), "muted")
	case level < 50:
		c.icon(s, c.box("mute"), "quiet")
	default:
		c.icon(s, c.box("mute"), "loud")
	}
	v := c.box("volume")
	x := v.Min.X + v.Dx()*level/100
	gpu.Blend(s, v, filmTrack)
	gpu.Blend(s, image.Rect(v.Min.X, v.Min.Y, x, v.Max.Y), filmWhite)
	gpu.Circle(s, float32(x), float32(v.Min.Y+v.Max.Y)/2, 6*c.unit(), filmWhite)
	if f := c.face(13); f != nil {
		t := c.box("time")
		text := filmTime(pos) + " / " + filmTime(c.length)
		if f.Width(text) <= t.Dx() {
			f.String(s.Pix(), s.Stride(), s.Bounds(), t.Min.X, (t.Min.Y+t.Max.Y-f.Height)/2, text, font.Regular, color.RGBA{240, 240, 240, 255})
		}
	}
	if c.window {
		if c.full {
			c.icon(s, c.box("full"), "unfull")
		} else {
			c.icon(s, c.box("full"), "full")
		}
	}
}

func (c *filmControls) face(points float32) *font.Face { return uiFace(points * c.unit()) }

// uiFace is the interface's font at a size in pixels, nil if there is none.
func uiFace(size float32) *font.Face {
	f, err := font.UI(float64(int(size + 0.5)))
	if err != nil {
		return nil
	}
	return f
}

// label is text on a dark chip, its middle at x.
func (c *filmControls) label(s gpu.Surface, text string, x, y int) {
	f := c.face(12)
	if f == nil {
		return
	}
	w := f.Width(text)
	x = min(max(x-w/2, c.area.Min.X+c.px(12)), c.area.Max.X-c.px(12)-w)
	r := image.Rect(x-c.px(6), y, x+w+c.px(6), y+f.Height+c.px(4))
	gpu.FillRoundRect(s, r, 4*c.unit(), color.NRGBA{20, 20, 20, 220})
	f.String(s.Pix(), s.Stride(), s.Bounds(), x, y+c.px(2), text, font.Regular, color.RGBA{255, 255, 255, 255})
}

func (c *filmControls) drawBezel(s gpu.Surface, t float32) {
	mid := c.area.Min.Add(c.area.Size().Div(2))
	r := (26 + 14*t) * c.unit()
	gpu.Circle(s, float32(mid.X), float32(mid.Y), r, color.NRGBA{0, 0, 0, uint8(130 * (1 - t))})
	what := "play"
	if c.paused {
		what = "pause"
	}
	k := int(r * 0.9)
	drawIcon(s, image.Rectangle{Min: mid.Sub(image.Pt(k, k)), Max: mid.Add(image.Pt(k, k))}, what, color.NRGBA{255, 255, 255, uint8(255 * (1 - t))})
}

// icon draws a sign in a button, with a shadow for bright pictures.
func (c *filmControls) icon(s gpu.Surface, b image.Rectangle, what string) {
	side := min(b.Dx(), b.Dy(), c.px(36))
	at := b.Min.Add(b.Size().Sub(image.Pt(side, side)).Div(2))
	r := image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}
	drawIcon(s, r.Add(image.Pt(0, max(1, c.px(1)))), what, filmShadow)
	drawIcon(s, r, what, filmWhite)
}

// drawIcon draws a sign on a grid of 36 by 36.
func drawIcon(s gpu.Surface, r image.Rectangle, what string, c color.NRGBA) {
	k := float32(r.Dx()) / 36
	x0, y0 := float32(r.Min.X), float32(r.Min.Y)
	shape := func(points ...float32) {
		var p gpu.Path
		p.MoveTo(x0+points[0]*k, y0+points[1]*k)
		for i := 2; i < len(points); i += 2 {
			p.LineTo(x0+points[i]*k, y0+points[i+1]*k)
		}
		p.Close()
		gpu.FillPath(s, &p, c)
	}
	arc := func(cx, cy, rad, width, from, to float64) {
		z := float64(k)
		drawArc(s, float64(x0)+cx*z, float64(y0)+cy*z, rad*z, width*z, from, to, c)
	}
	speaker := func() { shape(8, 15, 8, 21, 12, 21, 17, 26, 17, 10, 12, 15) }
	switch what {
	case "play":
		shape(12, 9, 12, 27, 27, 18)
	case "pause":
		shape(11, 10, 15.5, 10, 15.5, 26, 11, 26)
		shape(20.5, 10, 25, 10, 25, 26, 20.5, 26)
	case "next":
		shape(11, 11, 11, 25, 21.5, 18)
		shape(22, 11, 25, 11, 25, 25, 22, 25)
	case "replay":
		arc(18, 19, 7, 2.4, -0.25, 1.45) // clockwise from the arrow
		shape(18, 7, 18, 17, 12.5, 12)
	case "loud", "quiet":
		speaker()
		arc(17, 18, 5, 2, -0.3, 0.3)
		if what == "loud" {
			arc(17, 18, 9.5, 2, -0.3, 0.3)
		}
	case "muted":
		speaker()
		shape(20.2, 15.6, 21.6, 14.2, 28.8, 21.4, 27.4, 22.8)
		shape(27.4, 14.2, 28.8, 15.6, 21.6, 22.8, 20.2, 21.4)
	case "full", "unfull":
		corner := func(x, y, dx, dy float32) { // an L with its knee at x, y
			shape(x, y, x+7*dx, y, x+7*dx, y+2*dy, x+2*dx, y+2*dy, x+2*dx, y+7*dy, x, y+7*dy)
		}
		if what == "full" {
			corner(10, 10, 1, 1)
			corner(26, 10, -1, 1)
			corner(10, 26, 1, -1)
			corner(26, 26, -1, -1)
		} else {
			corner(16, 16, -1, -1)
			corner(20, 16, 1, -1)
			corner(16, 20, -1, 1)
			corner(20, 20, 1, 1)
		}
	}
}

// polar is the point at an angle, in half turns clockwise from the right.
func polar(cx, cy, r, half float64) (x, y float32) {
	sin, cos := math.Sincos(half * math.Pi)
	return float32(cx + r*cos), float32(cy + r*sin)
}

// drawArc draws a part of a ring, between two angles as polar has them.
func drawArc(s gpu.Surface, cx, cy, r, width, from, to float64, c color.NRGBA) {
	n := max(int(math.Abs(to-from)*48), 4)
	var p gpu.Path
	for i := range 2 * (n + 1) {
		a, q := from+(to-from)*float64(i)/float64(n), r+width/2
		if i > n {
			a, q = to-(to-from)*float64(i-n-1)/float64(n), r-width/2
		}
		if x, y := polar(cx, cy, q, a); i == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
	gpu.FillPath(s, &p, c)
}
