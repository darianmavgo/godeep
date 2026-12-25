package webaudio

import "math"

type vec [3]float32

func (a vec) minus(b vec) vec { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func (a vec) dot(b vec) float32 {
	return float32(a[0]*b[0]) + float32(a[1]*b[1]) + float32(a[2]*b[2])
}

func (a vec) squared() float64 {
	x, y, z := float64(a[0]), float64(a[1]), float64(a[2])
	return x*x + y*y + z*z
}

func (a vec) length() float32 { return float32(math.Sqrt(a.squared())) }

func (a vec) cross(b vec) vec {
	x, y, z := float64(a[0]), float64(a[1]), float64(a[2])
	u, v, w := float64(b[0]), float64(b[1]), float64(b[2])
	return vec{float32(y*w - z*v), float32(z*u - x*w), float32(x*v - y*u)}
}

func (a vec) unit() (vec, bool) {
	s := a.squared()
	if s < 1e-8*1e-8 {
		return a, false
	}
	l := float32(math.Sqrt(s))
	return vec{a[0] / l, a[1] / l, a[2] / l}, true
}

func (a vec) angle(b vec) float64 {
	c := a.dot(b) / a.length() / b.length()
	if c != c {
		c = 1 // as C's fmin
	}
	return float64(float32(math.Acos(float64(clamp32(c, -1, 1))) * 180 / math.Pi))
}

// Listener is an AudioListener.
type Listener struct {
	Position, Forward, Up [3]*Param

	last  [3]vec
	moved bool
	at    int
	all   [9][quantum]float32
	db    *hrtfs
}

func newListener(g *Graph) *Listener {
	l := &Listener{at: -1}
	for i := range 3 {
		v := [3]float32{0, 0, 0}
		if i == 2 {
			v[1] = -1
		}
		if i == 1 {
			v[2] = 1
		}
		l.Position[i] = g.param(v[0], -farthest, farthest)
		l.Forward[i] = g.param(v[1], -farthest, farthest)
		l.Up[i] = g.param(v[2], -farthest, farthest)
	}
	l.last = l.now()
	return l
}

func vecOf(p [3]*Param) (v vec) {
	for i, p := range p {
		if p.coarse {
			v[i] = p.Value()
		} else {
			v[i] = p.final()
		}
	}
	return v
}

func (l *Listener) now() [3]vec { return [3]vec{vecOf(l.Position), vecOf(l.Forward), vecOf(l.Up)} }

func (l *Listener) update() {
	v := l.now()
	l.moved = v != l.last
	l.last = v
}

func each(ps ...[3]*Param) (accurate, fine bool) {
	for _, v := range ps {
		for _, p := range v {
			accurate = p.accurate() || accurate
			fine = fine || !p.coarse
		}
	}
	return
}

// The distance models of a PannerNode.
const (
	Linear = iota
	Inverse
	Exponential
)

// Panner is a PannerNode.
type Panner struct {
	Position, Direction     [3]*Param
	Model                   int
	Ref, Far, Rolloff       float64
	Inner, Outer, OuterGain float64
	azimuth, elevation      float64
	gain                    float32
	last                    [2]vec
	seen, moved, turned     bool
	hrtf                    *hrtf
	left, right             float64
	panned                  float64
	from                    int
	all                     [6][quantum]float32
}

func (g *Graph) Panner() (*Node, *Panner) {
	k := &Panner{Model: Inverse, Ref: 1, Far: 10000, Rolloff: 1, Inner: 360, Outer: 360, moved: true, turned: true, gain: 1}
	for i := range 3 {
		x := float32(0)
		if i == 0 {
			x = 1
		}
		k.Position[i] = g.param(0, -farthest, farthest)
		k.Direction[i] = g.param(x, -farthest, farthest)
	}
	n := g.node(k, 1, 2)
	n.mode = ClampedMax
	n.params = append(k.Position[:], k.Direction[:]...)
	return n, k
}

// SetHead chooses between equal power and a head's impulse responses.
func (k *Panner) SetHead(n *Node, head bool) {
	if head != (k.hrtf != nil) {
		k.hrtf = nil
		if head {
			l := n.g.Listen
			if l.db == nil {
				l.db = hrtfsFor(n.g.rate)
			}
			k.hrtf = newHRTF(l.db)
		} else {
			k.from = 0
		}
	}
}

// Moved tells that a distance or an angle has changed.
func (k *Panner) Moved() { k.turned = true }

func (k *Panner) tail() (float64, float64) {
	if k.hrtf == nil {
		return 0, 0
	}
	late := float64(k.hrtf.db.size/2) / k.hrtf.db.rate
	return 0.002 + late, late
}

func (k *Panner) look(at, me, forward, up vec) (azimuth, elevation float64, ok bool) {
	src, ok := at.minus(me).unit()
	if !ok {
		return 0, 0, false
	}
	right, _ := forward.cross(up).unit()
	front, _ := forward.unit()
	above := right.cross(front)
	p := src.dot(above)
	flat, _ := src.minus(vec{above[0] * p, above[1] * p, above[2] * p}).unit()
	azimuth = math.Acos(float64(clamp32(flat.dot(right), -1, 1))) * 180 / math.Pi
	if azimuth != azimuth {
		azimuth = 0
	}
	if flat.dot(front) < 0 {
		azimuth = 360 - azimuth
	}
	if azimuth >= 0 && azimuth <= 270 {
		azimuth = 90 - azimuth
	} else {
		azimuth = 450 - azimuth
	}
	elevation = 90 - src.angle(above)
	if elevation != elevation {
		elevation = 0
	}
	if elevation > 90 {
		elevation = 180 - elevation
	} else if elevation < -90 {
		elevation = -180 - elevation
	}
	return azimuth, elevation, true
}

func (k *Panner) loudness(at, facing, me vec) float32 {
	return float32(k.distance(float64(at.minus(me).length())) * k.cone(at, facing, me))
}

func (k *Panner) distance(d float64) float64 {
	if k.Model == Linear {
		near, far := min(k.Ref, k.Far), max(k.Ref, k.Far)
		if near == far {
			return 1 - k.Rolloff
		}
		return 1 - min(max(k.Rolloff, 0), 1)*(min(max(d, near), far)-near)/(far-near)
	}
	if k.Ref == 0 {
		return 0
	}
	d = max(d, k.Ref)
	if k.Model == Inverse {
		return k.Ref / (k.Ref + max(k.Rolloff, 0)*(d-k.Ref))
	}
	return math.Pow(d/k.Ref, -max(k.Rolloff, 0))
}

func (k *Panner) cone(at, facing, me vec) float64 {
	if facing == (vec{}) || k.Inner == 360 && k.Outer == 360 {
		return 1
	}
	a := math.Abs(me.minus(at).angle(facing))
	in, out := math.Abs(k.Inner)/2, math.Abs(k.Outer)/2
	switch {
	case a <= in:
		return 1
	case a >= out:
		return k.OuterGain
	}
	x := (a - in) / (out - in)
	return 1 - x + k.OuterGain*x
}

func (k *Panner) process(n *Node) {
	in, out, l := n.in[0].signal(), n.out[0].bus, n.g.Listen
	a1, f1 := each(k.Position, k.Direction)
	a2, f2 := each(l.Position, l.Forward, l.Up)
	if (a1 || a2) && (f1 || f2) {
		k.accurate(n, in, out, l)
		return
	}
	at, facing := vecOf(k.Position), vecOf(k.Direction)
	if at != k.last[0] || facing != k.last[1] || !k.seen {
		k.last, k.seen, k.moved, k.turned = [2]vec{at, facing}, true, true, true
	}
	if k.moved || l.moved {
		if a, e, ok := k.look(at, l.last[0], l.last[1], l.last[2]); ok {
			k.azimuth, k.elevation = a, e
		}
		k.moved = false
	}
	if k.hrtf != nil {
		k.hrtf.pan(out, in, k.azimuth, k.elevation)
	} else {
		k.equal(out, in, func(int) float64 { return k.azimuth })
	}
	if k.turned || l.moved {
		k.gain = k.loudness(at, facing, l.last[0])
		k.turned = false
	}
	if k.gain != 1 {
		for _, c := range out.ch {
			scaled(c, c, k.gain)
		}
	}
}

func (k *Panner) accurate(n *Node, in, out *bus, l *Listener) {
	for i, p := range n.params {
		copy(k.all[i][:], p.values())
	}
	if l.at != n.g.frame {
		l.at = n.g.frame
		for i, ps := range [][3]*Param{l.Position, l.Forward, l.Up} {
			for j, p := range ps {
				copy(l.all[3*i+j][:], p.values())
			}
		}
	}
	var az, el [quantum]float64
	var gain [quantum]float32
	get := func(b [][quantum]float32, i int) vec { return vec{b[0][i], b[1][i], b[2][i]} }
	for i := range quantum {
		at, me := get(k.all[:3], i), get(l.all[:3], i)
		if k.hrtf == nil || i == 0 || i == quantum-1 {
			if a, e, ok := k.look(at, me, get(l.all[3:6], i), get(l.all[6:], i)); ok {
				az[i], el[i] = a, e
			}
		}
		gain[i] = k.loudness(at, get(k.all[3:], i), me)
	}
	k.azimuth, k.elevation, k.gain = az[quantum-1], el[quantum-1], gain[quantum-1]
	if k.hrtf != nil {
		k.hrtf.pan(out, in, az[0], el[0])
	} else {
		k.equal(out, in, func(i int) float64 { return az[i] })
	}
	for _, c := range out.ch {
		for i := range c {
			c[i] *= gain[i]
		}
	}
}

func (k *Panner) gains(azimuth float64, channels int) float64 {
	a := min(max(azimuth, -180), 180)
	if a < -90 {
		a = -180 - a
	} else if a > 90 {
		a = 180 - a
	}
	if k.from != channels || k.panned != a {
		k.from, k.panned = channels, a
		p := (a + 90) / 180
		if channels > 1 {
			if p = a / 90; a <= 0 {
				p = (a + 90) / 90
			}
		}
		k.right, k.left = math.Sincos(math.Pi / 2 * p)
	}
	return a
}

func (k *Panner) equal(out, in *bus, azimuth func(int) float64) {
	l, r, a := out.ch[0], out.ch[1], in.ch[0]
	if len(in.ch) == 1 {
		for i, x := range a {
			k.gains(azimuth(i), 1)
			l[i], r[i] = float32(float64(x)*k.left), float32(float64(x)*k.right)
		}
		return
	}
	for i, y := range in.ch[1] {
		x := a[i]
		if k.gains(azimuth(i), 2) <= 0 {
			l[i], r[i] = float32(float64(x)+float64(y)*k.left), float32(float64(y)*k.right)
		} else {
			l[i], r[i] = float32(float64(x)*k.left), float32(float64(y)+float64(x)*k.right)
		}
	}
}
