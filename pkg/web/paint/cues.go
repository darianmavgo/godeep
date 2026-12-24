package paint

import (
	"image/color"
	"math"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// cuePart is some text of a line of a subtitle, x from the line's beginning.
type cuePart struct {
	text      string
	face      *skia.Face
	x, w      float64
	underline bool
}

// cueLine is a line of a subtitle.
type cueLine struct {
	parts []cuePart
	w     float64
}

func (l *cueLine) add(text string, face *skia.Face, underline bool) {
	w := face.Measure(text)
	if n := len(l.parts); n > 0 && l.parts[n-1].face == face && l.parts[n-1].underline == underline {
		last := &l.parts[n-1]
		last.text += text
		w = face.Measure(last.text) - last.w
		last.w += w
	} else {
		l.parts = append(l.parts, cuePart{text, face, l.w, w, underline})
	}
	l.w += w
}

// cues draws the subtitles that show over a video, as Chromium does.
func (p painter) cues(b *layout.Box) {
	if b.Node == nil || b.CueFonts == nil {
		return
	}
	m := b.Node.Media
	if m == nil || len(m.Cues) == 0 || b.ContentW <= 0 || b.ContentH <= 0 {
		return
	}
	x, y, w, h := b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0], b.ContentW, b.ContentH
	size := min(w, h) * 0.05
	face := func(r dom.CueRun) *skia.Face {
		weight := 400
		if r.Bold {
			weight = 700
		}
		return b.CueFonts.Face("sans-serif", size, weight, r.Italic)
	}
	plain := face(dom.CueRun{})
	step := math.Round(plain.Ascent) + math.Round(plain.Descent)
	if step <= 0 {
		return
	}
	bottom := h
	if layout.HasControls(b.Node) {
		bottom = min(h, b.ControlsTop(w, h))
	}
	taken := make([][4]float64, 0, len(m.Cues)) // left, top, right, bottom
	for _, c := range m.Cues {
		lines := cueLines(c, w*c.Width/100, face)
		high := step * float64(len(lines))
		left, wide := w*c.Left/100, w*c.Width/100
		top := h * c.Line / 100
		if c.Snap {
			top = cueTop(math.Floor(c.Line+0.5), step, high, h, bottom, func(top float64) bool {
				if top < 0 || top+high > h || bottom < h && top+high > bottom {
					return false
				}
				for _, t := range taken {
					if left < t[2] && t[0] < left+wide && top < t[3] && t[1] < top+high {
						return false
					}
				}
				return true
			})
		}
		taken = append(taken, [4]float64{left, top, left + wide, top + high})
		for i, l := range lines {
			lx, ly := x+left+(wide-l.w)*c.Align, y+top+float64(i)*step
			if ly < y || ly+step > y+h+0.5 || l.w <= 0 {
				continue
			}
			p.rect(lx, ly, l.w, step, p.applyOpacity(color.NRGBA{A: 204}))
			base := ly + math.Round(plain.Ascent)
			for _, t := range l.parts {
				ink := p.applyOpacity(gray(255, 255))
				skia.DrawText(p.dst, t.face.Scaled(p.s), t.text, (lx+t.x)*p.s, math.Round((base+p.offY)*p.s), ink)
				if t.underline {
					p.rect(lx+t.x, base+max(1, math.Round(size/10)), t.w, max(1, math.Round(size/18)), ink)
				}
			}
		}
	}
}

// cueTop is where a subtitle goes that counts lines (WebVTT, "adjust the
// positions of boxes"): the nearest place that is free, from line on away from
// the edge that it counts from, and then the other way. If there is none it is
// where it began.
func cueTop(line, step, high, h, bottom float64, free func(top float64) bool) float64 {
	top, by := line*step, step
	if line < 0 {
		top, by = top+bottom, -step
	}
	from, switched := top, false
	for !free(top) {
		if by < 0 && top < 0 || by > 0 && top+high > h {
			if switched {
				return from
			}
			switched, top, by = true, from, -by
		}
		top += by
	}
	return top
}

// cueLines breaks the text of c into lines at most wide.
func cueLines(c dom.Cue, wide float64, face func(dom.CueRun) *skia.Face) []cueLine {
	lines := []cueLine{{}}
	var word []dom.CueRun // what can't be broken, in parts of one kind
	flush := func() {
		at, w := &lines[len(lines)-1], 0.0
		for i, r := range word {
			if i == len(word)-1 { // spaces hang over the end
				r.Text = strings.TrimRight(r.Text, " ")
			}
			w += face(r).Measure(r.Text)
		}
		if c.Snap && at.w > 0 && at.w+w > wide+0.01 {
			lines = append(lines, cueLine{})
			at = &lines[len(lines)-1]
		}
		for _, r := range word {
			at.add(r.Text, face(r), r.Underline)
		}
		word = word[:0]
	}
	for _, r := range c.Text {
		start := 0
		cut := func(end int) {
			if end > start {
				part := r
				part.Text = r.Text[start:end]
				word = append(word, part)
			}
			start = end
		}
		for i, ch := range r.Text {
			switch {
			case ch == '\n':
				cut(i)
				flush()
				lines = append(lines, cueLine{})
				start = i + 1
			case i > 0 && r.Text[i-1] == ' ' && ch != ' ', ch >= 0x2e80 && ch < 0xff00 && !strings.ContainsRune("、。，．！？：；」』）】", ch):
				cut(i)
				flush()
			}
		}
		cut(len(r.Text))
		if strings.HasSuffix(r.Text, " ") {
			flush()
		}
	}
	flush()
	return lines
}
