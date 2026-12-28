package paint

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// Picture is how a layer is drawn, step by step (paint_chunks_to_cc_layer.cc).
type Picture struct {
	w, h float64
	all  []node
}

// node is a step, or a group of them that something is done to.
type node struct {
	open  []Step
	draw  func(p painter)
	p     painter
	shift [2]float64 // from the layout to the space of the canvas it is drawn on
	kids  []node
	shut  int // how many restores end it

	clip *clip
	eff  *effect
	turn *css.Matrix4 // what is in it is drawn on another canvas, and put here through that
}

// Picture is how y is drawn.
func (y *Layer) Picture() *Picture {
	p := &Picture{w: y.W, h: y.H}
	if y.part == nil {
		return p
	}
	if y.Plain {
		c := y.part.color
		ink := inkSay(c)
		ink["flags"] = "none"
		p.all = []node{{open: []Step{{"drawPaint", dict{"paint": ink}}}, draw: func(p painter) {
			at := p.dst.Rect
			p.rect(float64(at.Min.X)/p.s, float64(at.Min.Y)/p.s, float64(at.Dx())/p.s, float64(at.Dy())/p.s, c)
		}, p: painter{opacity: 1}}}
		return p
	}
	clear := inkSay(color.NRGBA{})
	clear["flags"], clear["blendMode"] = "none", "Src"
	p.all = []node{{open: []Step{{"drawPaint", dict{"paint": clear}}}}}
	base := y.part.props
	for base.t.gone {
		base.t = base.t.up
	}
	b := &builder{canvas: base.t, origin: y.off, at: base}
	kids := b.chunks(y.part.chunks)
	if y.off != [2]float64{} {
		kids = []node{{open: []Step{saveStep, moveStep(-y.off[0], -y.off[1])}, kids: kids, shut: 1}}
	}
	p.all = append(p.all, kids...)
	return p
}

// builder is where the picture has got to.
type builder struct {
	canvas *xform // whose space the canvas has
	origin [2]float64
	at     props
	rest   []*chunk
}

func (b *builder) chunks(all []*chunk) []node {
	b.rest = nil
	for _, c := range all {
		if len(c.items) > 0 && c.kind != scrollHit {
			b.rest = append(b.rest, c)
		}
	}
	return b.group(b.at)
}

func (e *effect) in(a *effect) bool {
	for ; e != a; e = e.up {
		if e == nil {
			return false
		}
	}
	return true
}

func (c *clip) in(a *clip) bool {
	for ; c != a; c = c.up {
		if c == nil {
			return false
		}
	}
	return true
}

// place is what goes from the space of t to that of the canvas. plain says that it only moves.
func (b *builder) place(t *xform) (m css.Matrix4, plain bool) {
	at := joint(t, b.canvas)
	m = t.upTo(at)
	if at != b.canvas {
		if x, y, ok := moves(b.canvas.upTo(at)); ok {
			m = css.Move4(-x, -y, 0).Mul(m)
		}
	}
	_, _, plain = moves(m)
	return m, plain
}

// shift is what takes a place in the layout, of what is in t, to the canvas.
func (b *builder) shift(t *xform) [2]float64 {
	m, _ := b.place(t)
	x, y, _ := moves(m)
	return [2]float64{x - t.at[0] - b.origin[0], y - t.at[1] - b.origin[1]}
}

// between is the matrix from the space of to to that of from, and the step for it.
func between(from, to *xform) (m css.Matrix4, step []Step) {
	at := joint(from, to)
	m = to.upTo(at)
	if x, y, ok := moves(from.upTo(at)); ok {
		m = css.Move4(-x, -y, 0).Mul(m)
	}
	x, y, ok := moves(m)
	switch {
	case ok && x == 0 && y == 0:
		return m, nil
	case ok:
		return m, []Step{moveStep(x, y)}
	}
	return m, []Step{{"concat44", dict{"matrix44": Columns(m)}}}
}

// on runs f with the canvas that things in t are drawn on, and returns the node for it: n
// itself, or n with the other canvas in it.
func (b *builder) on(t *xform, n node, f func(n *node)) node {
	m, plain := b.place(t)
	if plain {
		f(&n)
		return n
	}
	was := *b
	m = css.Move4(-b.origin[0], -b.origin[1], 0).Mul(m)
	n.turn = &m
	b.canvas, b.origin = t, [2]float64{}
	f(&n)
	b.canvas, b.origin = was.canvas, was.origin
	return n
}

// group are the nodes of the chunks that are in the effect and the clip of at.
func (b *builder) group(at props) (l []node) {
	for len(b.rest) > 0 {
		c := b.rest[0]
		if !c.e.in(at.e) || c.e == at.e && !c.c.in(at.c) {
			return l
		}
		if c.e != at.e { // the outermost effect of it that isn't open
			e := c.e
			for e.up != at.e {
				e = e.up
			}
			if e.out != at.c && !e.out.in(at.c) {
				return l
			}
			if e.out != at.c {
				l = append(l, b.clip(at, e.out))
				continue
			}
			l = append(l, b.effect(at, e))
			continue
		}
		if c.c != at.c {
			l = append(l, b.clip(at, c.c))
			continue
		}
		b.rest = b.rest[1:]
		_, move := between(at.t, c.t)
		fill := func(n *node) {
			shift := b.shift(c.t)
			for _, i := range c.items {
				for _, o := range i.ops {
					n.kids = append(n.kids, node{open: o.steps, draw: o.draw, p: i.p, shift: shift})
				}
			}
		}
		if move == nil {
			var n node
			fill(&n)
			l = append(l, n.kids...)
			continue
		}
		// What comes next in the same place stays in it.
		n := b.on(c.t, node{open: append([]Step{saveStep}, move...), shut: 1}, func(n *node) {
			fill(n)
			for len(b.rest) > 0 && b.rest[0].props == c.props {
				c = b.rest[0]
				b.rest = b.rest[1:]
				fill(n)
			}
		})
		l = append(l, n)
	}
	return l
}

// clip opens the outermost clip around to that isn't open.
func (b *builder) clip(at props, to *clip) node {
	c := to
	for c.up != at.c {
		c = c.up
	}
	_, move := between(at.t, c.t)
	r, rad := c.r, c.rad
	step := clipStep(r, rad, true, false)
	if c.points != nil {
		step = Step{"clipPath", dict{"SkRegion::Op": "kIntersect_Op", "path": pathSay(c.points, false), "softClipEdgeStyle": true}}
	}
	n := node{open: append(append([]Step{saveStep}, move...), step), shut: 1}
	return b.on(c.t, n, func(n *node) {
		n.clip, n.shift = c, b.shift(c.t)
		n.kids = b.group(props{c.t, c, at.e})
	})
}

func (b *builder) effect(at props, e *effect) node {
	alpha := color.NRGBA{A: uint8(math.Round(e.opacity * 255))}
	layerStep := func(c color.NRGBA) (Step, dict) {
		ink := inkSay(c)
		ink["flags"] = "none"
		return Step{"saveLayer", dict{"paint": ink, "saveFlags": 0}}, ink
	}
	n := node{eff: e}
	_, move := between(at.t, e.t)
	if move != nil {
		n.open, n.shut = append([]Step{saveStep}, move...), 1
	}
	var bounds []dict
	if e.opacity < 1 || e.blend != "" || e.mask || e.back {
		s, ink := layerStep(alpha)
		if e.blend != "" {
			ink["blendMode"] = blendSay(e.blend)
		}
		n.open, n.shut, bounds = append(n.open, s), n.shut+1, append(bounds, s.Params)
	}
	if e.filters != nil {
		s, ink := layerStep(color.NRGBA{A: 255})
		ink["imageFilter"] = "SkImageFilter"
		n.open, n.shut, bounds = append(n.open, s), n.shut+1, append(bounds, s.Params)
	}
	z := zone{}
	for _, c := range b.rest {
		if !c.e.in(e) {
			break
		}
		z = z.with(seen(c.ink, c.props, props{joint(c.t, e.t), jointClip(c.c, e.out), nil}))
	}
	for _, d := range bounds {
		d["bounds"] = z.say()
	}
	return b.on(e.t, n, func(n *node) {
		n.shift = b.shift(e.t)
		n.kids = b.group(props{e.t, at.c, e})
	})
}

func blendSay(css string) string {
	out, up := []byte{}, true
	for _, c := range []byte(css) {
		if c == '-' {
			up = true
			continue
		}
		if up {
			c, up = c&^0x20, false
		}
		out = append(out, c)
	}
	return string(out)
}

// Log are the steps, in their order.
func (p *Picture) Log() []Step {
	l := []Step{}
	var walk func(all []node)
	walk = func(all []node) {
		for i := range all {
			l = append(l, all[i].open...)
			walk(all[i].kids)
			for range all[i].shut {
				l = append(l, restoreStep)
			}
		}
	}
	walk(p.all)
	return l
}

// replay is a drawing under way.
type replay struct {
	n, from, to int
	done        bool
	times       []float64 // of each step, if that is asked for
	timed       bool
	last        time.Time
}

// steps counts k steps, and reports whether they all are to be done.
func (r *replay) steps(k int, p painter) bool {
	for range k {
		if r.done {
			return false
		}
		r.n++
		if r.timed {
			now := time.Now()
			r.times = append(r.times, now.Sub(r.last).Seconds())
			r.last = now
		}
		if r.to != 0 && r.n > r.to {
			r.done = true
			return false
		}
		if r.n == r.from {
			c := uint8(0)
			if p.group != nil && p.group.white {
				c = 255
			}
			at := p.dst.Rect
			for y := at.Min.Y; y < at.Max.Y; y++ {
				row := p.dst.Pix[p.dst.PixOffset(at.Min.X, y):][:4*at.Dx()]
				for i := range row {
					if row[i] = c; i%4 == 3 {
						row[i] = 255
					}
				}
			}
		}
	}
	return !r.done
}

// at is p for what is drawn by with, whose places in the layout are off by shift.
func (p painter) at(with painter, shift [2]float64) painter {
	by := image.Pt(int(math.Round(shift[0]*p.s)), int(math.Round(shift[1]*p.s)))
	dst := *p.dst
	dst.Rect = dst.Rect.Sub(by)
	with.dst, with.s, with.group = &dst, p.s, p.group
	with.minX, with.maxX = float64(dst.Rect.Min.X)/p.s, float64(dst.Rect.Max.X)/p.s
	with.minY, with.maxY = float64(dst.Rect.Min.Y)/p.s, float64(dst.Rect.Max.Y)/p.s
	with.view.Scale = p.s
	page := with
	page.page = &page
	with.page = &page
	return with
}

func (r *replay) all(p painter, l []node) {
	for i := range l {
		if r.done {
			return
		}
		r.node(p, &l[i])
	}
}

func (r *replay) node(p painter, n *node) {
	if n.draw != nil {
		if r.steps(len(n.open), p) && !p.dst.Rect.Empty() {
			n.draw(p.at(n.p, n.shift))
		}
		return
	}
	if !r.steps(len(n.open), p) {
		return
	}
	inside := func(p painter) {
		switch {
		case n.clip != nil:
			q, undo := p.cut(n.clip, n.shift)
			r.all(q, n.kids)
			if undo != nil {
				undo()
			}
		case n.eff != nil:
			r.effect(p, n)
		default:
			r.all(p, n.kids)
		}
	}
	if n.turn == nil {
		inside(p)
	} else {
		r.turned(p, *n.turn, inside)
	}
	r.steps(n.shut, p)
}

// again has draw run as often as it takes from the step that r is at.
func (r *replay) again(draw func(p painter)) func(p painter) {
	n, done, k := r.n, r.done, len(r.times)
	return func(p painter) {
		r.n, r.done, r.times = n, done, r.times[:k]
		draw(p)
	}
}

// cut is p for what c lets through.
func (p painter) cut(c *clip, shift [2]float64) (painter, func()) {
	x, y := shift[0]+c.t.at[0], shift[1]+c.t.at[1]
	z := c.r.move(x, y)
	if c.of != nil {
		in := p.at(c.by, shift)
		q, undo, ok := in.within(c.of)
		by := in.dst.Rect.Min.Sub(p.dst.Rect.Min)
		if !ok {
			p.dst = &image.NRGBA{}
			return p, undo
		}
		dst := *q.dst
		dst.Rect = dst.Rect.Sub(by)
		p.dst = &dst
		return p, undo
	}
	r := snapped(z.x0*p.s, z.y0*p.s, z.x1*p.s, z.y1*p.s)
	in := r.Intersect(p.dst.Rect)
	if in.Empty() {
		p.dst = &image.NRGBA{}
		return p, nil
	}
	p.dst = p.dst.SubImage(in).(*image.NRGBA)
	if c.rad.Max() > 0 {
		return p, skia.ClipCorners(p.dst, r, c.rad.Scale(p.s))
	}
	return p, nil
}

func (r *replay) effect(p painter, n *node) {
	e := n.eff
	area := p.dst.Rect
	if area.Empty() {
		r.all(p, n.kids)
		return
	}
	at := p.at(e.by, n.shift)
	if e.back && e.b != nil {
		at.opacity = e.opacity
		at.backdrop(e.b, boxRadius(e.b))
	}
	if e.opacity >= 1 && e.blend == "" && e.filters == nil && !e.mask {
		r.all(p, n.kids)
		return
	}
	area = area.Inset(-int(math.Ceil(spread(e.filters) * p.s)))
	s := p.lifted(area, r.again(func(q painter) { r.all(q, n.kids) }))
	for _, f := range e.filters {
		if f.Op != "url" {
			s.Filter(f, p.s, false)
		}
	}
	if e.mask {
		by := at.dst.Rect.Min.Sub(p.dst.Rect.Min)
		m := at.mask(e.b, area.Add(by))
		s.Mask(m)
	}
	if e.blend != "" {
		if e.opacity < 1 {
			s.Fade(e.opacity)
		}
		s.Blend(skia.Copy(p.dst, area.Intersect(p.dst.Rect)), e.blend)
		s.Draw(p.dst, 1, 1)
		return
	}
	s.Draw(p.dst, 1, e.opacity)
}

// turned has draw paint on a canvas of its own, which m puts on that of p.
func (r *replay) turned(p painter, m css.Matrix4, draw func(p painter)) {
	// Of the places x, y of the canvas, in the page's pixels: x' = (a x + b y + c) / k.
	f := [9]float64{m[0], m[1], m[3], m[4], m[5], m[7], m[12], m[13], m[15]}
	back, ok := invert3(f)
	if !ok || p.dst.Rect.Empty() {
		none := p
		none.dst = &image.NRGBA{}
		draw(none)
		return
	}
	z := zone{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	d := p.dst.Rect
	for _, c := range [4][2]int{{d.Min.X, d.Min.Y}, {d.Max.X, d.Min.Y}, {d.Min.X, d.Max.Y}, {d.Max.X, d.Max.Y}} {
		x, y, front := through(back, float64(c[0])/p.s, float64(c[1])/p.s)
		if !front {
			x, y = 4000, 4000
		}
		z = zone{min(z.x0, x), min(z.y0, y), max(z.x1, x), max(z.y1, y)}
	}
	s := p.s
	if most := float64(1 << 23); z.w()*z.h()*s*s > most {
		s = math.Sqrt(most / (z.w() * z.h()))
	}
	area := image.Rect(int(math.Floor(z.x0*s))-2, int(math.Floor(z.y0*s))-2, int(math.Ceil(z.x1*s))+2, int(math.Ceil(z.y1*s))+2)
	q := p
	q.s = s
	from := q.lifted(area, r.again(draw)).Image()
	out := image.NewNRGBA(d)
	const n = 2
	for y := d.Min.Y; y < d.Max.Y; y++ {
		for x := d.Min.X; x < d.Max.X; x++ {
			var sum [4]float64
			for i := range n * n {
				px, py := (float64(x)+(float64(i%n)+0.5)/n)/p.s, (float64(y)+(float64(i/n)+0.5)/n)/p.s
				sx, sy, front := through(back, px, py)
				if !front {
					continue
				}
				sx, sy = sx*s-0.5, sy*s-0.5
				fx, fy := math.Floor(sx), math.Floor(sy)
				at := image.Pt(int(fx), int(fy))
				if !at.In(area) || !at.Add(image.Pt(1, 1)).In(area) {
					continue
				}
				fx, fy = sx-fx, sy-fy
				o := from.PixOffset(at.X, at.Y)
				for k := range sum {
					sum[k] += float64(from.Pix[o+k])*(1-fx)*(1-fy) + float64(from.Pix[o+4+k])*fx*(1-fy) + float64(from.Pix[o+from.Stride+k])*(1-fx)*fy + float64(from.Pix[o+from.Stride+4+k])*fx*fy
				}
			}
			o := out.PixOffset(x, y)
			for k := range sum {
				out.Pix[o+k] = uint8(sum[k]/(n*n) + 0.5)
			}
		}
	}
	(&skia.Sheet{Rect: d, Pix: out.Pix}).Draw(p.dst, 1, 1)
}

func through(m [9]float64, x, y float64) (float64, float64, bool) {
	k := m[6]*x + m[7]*y + m[8]
	if k <= 1e-6 {
		return 0, 0, false
	}
	return (m[0]*x + m[1]*y + m[2]) / k, (m[3]*x + m[4]*y + m[5]) / k, true
}

func invert3(m [9]float64) (o [9]float64, ok bool) {
	a, b, c := m[4]*m[8]-m[5]*m[7], m[5]*m[6]-m[3]*m[8], m[3]*m[7]-m[4]*m[6]
	d := m[0]*a + m[1]*b + m[2]*c
	if math.Abs(d) < 1e-9 {
		return o, false
	}
	o = [9]float64{a, m[2]*m[7] - m[1]*m[8], m[1]*m[5] - m[2]*m[4], b, m[0]*m[8] - m[2]*m[6], m[2]*m[3] - m[0]*m[5], c, m[1]*m[6] - m[0]*m[7], m[0]*m[4] - m[1]*m[3]}
	for i := range o {
		o[i] /= d
	}
	return o, true
}

const mostPixels = 1 << 28

// Draw is the picture after the steps from from to to, 0 for the last one, scale times as
// large as it is.
func (p *Picture) Draw(from, to int, scale float64) *image.NRGBA {
	w, h := math.Ceil(p.w*scale), math.Ceil(p.h*scale)
	if w < 1 || h < 1 || w*h > mostPixels {
		return nil
	}
	r := &replay{from: from, to: to}
	base := painter{s: scale, opacity: 1, view: layout.View{Still: true, Scale: scale}}
	s := base.lifted(image.Rect(0, 0, int(w), int(h)), r.again(func(q painter) { r.all(q, p.all) }))
	for i := 0; i+3 < len(s.Pix); i += 4 {
		if a := int(s.Pix[i+3]); a > 0 && a < 255 {
			for k := range 3 {
				s.Pix[i+k] = uint8(min(255, (int(s.Pix[i+k])*255+a/2)/a))
			}
		}
	}
	return s.Image()
}

// PNG is Draw as a file in base64.
func (p *Picture) PNG(from, to int, scale float64) (string, bool) {
	img := p.Draw(from, to, scale)
	if img == nil {
		return "", false
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return "", false
	}
	return base64.StdEncoding.EncodeToString(b.Bytes()), true
}

// Profile is how many seconds each step takes, in as many drawings as times and least ask for.
func (p *Picture) Profile(times int, least time.Duration) (all [][]float64) {
	w, h := int(math.Ceil(p.w)), int(math.Ceil(p.h))
	if w < 1 || h < 1 || w*h > mostPixels {
		return [][]float64{}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	// The tools read every number: a small layer drawn for a second gives a million, which
	// they would need half a minute for.
	const enough = 20000
	for start, got := time.Now(), 0; len(all) < times || time.Since(start) < least && got < enough; {
		r := &replay{timed: true, last: time.Now()}
		r.all(painter{s: 1, opacity: 1, dst: dst, view: layout.View{Still: true, Scale: 1}}, p.all)
		// Each was noted when it began.
		r.times = append(r.times[1:], time.Since(r.last).Seconds())
		all = append(all, r.times)
		got += len(r.times)
	}
	return all
}
