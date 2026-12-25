package wm

import (
	"context"
	"image"
	"image/color"
	"math"
	"strconv"
)

// Level is what a key of the function row has just set, shown for a moment
// near the bottom of the panel: a picture, a bar and the number. It lies above
// every window, also one in full screen, and never takes the focus or a click.
type Level struct {
	Icon    LevelIcon
	Percent int // 0 to 100
}

// LevelIcon is the picture of a Level.
type LevelIcon int

const (
	LevelVolume LevelIcon = iota
	LevelMuted
	LevelBrightness
)

type levelState struct {
	on  bool
	now Level
	box image.Rectangle
}

// SetLevel shows l in place of what is shown, and nil takes it away.
func (m *Manager) SetLevel(ctx context.Context, l *Level) error {
	return m.do(ctx, func() { m.setLevel(l) })
}

func (m *Manager) setLevel(l *Level) {
	m.damage = m.damage.Union(m.level.box)
	if l == nil {
		m.level = levelState{}
		return
	}
	s := m.th.Scale
	side := min(180*s, m.size.X/2, m.size.Y/2)
	at := image.Pt((m.size.X-side)/2, m.size.Y-m.size.Y/8-side)
	m.level = levelState{on: true, now: *l, box: image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}}
	m.level.now.Percent = min(max(l.Percent, 0), 100)
	m.damage = m.damage.Union(m.level.box)
}

func (m *Manager) drawLevel(clip image.Rectangle) {
	b := m.level.box
	if !m.level.on || !b.Overlaps(clip) {
		return
	}
	look, s, side := m.th.look(), m.th.Scale, b.Dx()
	m.card(b, clip)
	ink, dim := color.RGBA(look.Text), color.RGBA(look.Muted)
	in := b.Inset(max(1, s)).Intersect(clip)

	icon := side * 45 / 100
	at := b.Min.Add(image.Pt((side-icon)/2, side*14/100))
	m.drawShape(image.Rectangle{Min: at, Max: at.Add(image.Pt(icon, icon))}, in, ink, levelShape(m.level.now))

	pad, h := side*12/100, max(6*s, 2)
	y := b.Min.Y + side*70/100
	bar := image.Rect(b.Min.X+pad, y, b.Max.X-pad, y+h)
	m.fillRounded(bar, bar, in, h/2, color.RGBA(look.Edge))
	full := color.RGBA(look.Accent)
	if m.level.now.Icon == LevelMuted {
		full = dim
	}
	part := bar
	part.Max.X = bar.Min.X + bar.Dx()*m.level.now.Percent/100
	m.fillRounded(part, bar, in, h/2, full)

	text := strconv.Itoa(m.level.now.Percent) + "%"
	if m.level.now.Icon == LevelMuted {
		text = "Muted"
	}
	m.drawBarText(b.Min.X+(side-m.textWidth(text))/2, bar.Max.Y+(b.Max.Y-bar.Max.Y-m.lineH())/2, text, ink, in)
}

// levelShape is the picture of l in the square from 0 to 1: whether a point is
// ink. A speaker has as many waves as it is loud.
func levelShape(l Level) func(x, y float64) bool {
	if l.Icon == LevelBrightness {
		return func(x, y float64) bool {
			x, y = x-0.5, y-0.5
			r := math.Hypot(x, y)
			if r < 0.2 {
				return true
			}
			// Eight rays: how far the point is from the middle of the nearest.
			step := math.Pi / 4
			a := math.Atan2(y, x)
			off := math.Abs(a-math.Round(a/step)*step) * r
			return r > 0.29 && r < 0.44 && off < 0.032
		}
	}
	waves := 0
	if l.Icon == LevelVolume && l.Percent > 0 {
		waves = 1 + min((l.Percent-1)*3/100, 2)
	}
	return func(x, y float64) bool {
		d := math.Abs(y - 0.5)
		if x > 0.08 && x < 0.26 && d < 0.13 || // the box and the cone
			x >= 0.22 && x < 0.46 && d < 0.13+max(0, x-0.26)*0.95 {
			return true
		}
		if l.Icon == LevelMuted {
			cx := math.Abs(x - 0.74)
			return cx < 0.15 && math.Abs(cx-d) < 0.045
		}
		r, ahead := math.Hypot(x-0.44, y-0.5), x-0.44
		for i := range waves {
			if at := 0.17 + 0.145*float64(i); math.Abs(r-at) < 0.03 && ahead > d*0.95 {
				return true
			}
		}
		return false
	}
}

// drawShape paints c where in says so of the square b, with soft edges.
func (m *Manager) drawShape(b, clip image.Rectangle, c color.RGBA, in func(x, y float64) bool) {
	const n = 4 // points along a side of a pixel
	r := b.Intersect(clip).Intersect(image.Rectangle{Max: m.size})
	pix, stride, side := m.screen.Pix(), m.screen.Stride(), float64(b.Dx())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			hits := uint32(0)
			for i := range n * n {
				px := (float64(x-b.Min.X) + (float64(i%n)+0.5)/n) / side
				py := (float64(y-b.Min.Y) + (float64(i/n)+0.5)/n) / side
				if in(px, py) {
					hits++
				}
			}
			if hits == 0 {
				continue
			}
			a := hits * 255 / (n * n)
			p := pix[y*stride+4*x:][:4]
			p[0], p[1], p[2], p[3] = over(c.B, p[0], a), over(c.G, p[1], a), over(c.R, p[2], a), 0xff
		}
	}
}

func (l Level) String() string {
	return [...]string{"volume ", "muted ", "brightness "}[l.Icon] + strconv.Itoa(l.Percent)
}
