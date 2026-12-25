package css

import (
	"math"
	"strconv"
	"strings"
)

// moveNames are the properties that move a box before its transform, in the
// order they do. A Style has them in one with it, and on their own in own.
var moveNames = [3]string{"translate", "rotate", "scale"}

// ownMove is the property moveNames[i] as it is written, "none" without any.
func (st *Style) ownMove(i int) string {
	if st.own == nil || st.own[i] == "" {
		return "none"
	}
	return st.own[i]
}

// setMove gives st another moveNames[i].
func (st *Style) setMove(i int, v string) {
	own := [3]string{}
	if st.own != nil {
		own = *st.own
	}
	own[i] = v
	st.setMoves(&own, st.onlyTransform())
}

// setMoves puts together what moves st.
func (st *Style) setMoves(own *[3]string, transform string) {
	first := ownTransforms(own[0], own[1], own[2])
	if first != "" && transform == "none" {
		transform = ""
	}
	st.own, st.Transform, st.moves = own, first+transform, len(first)
}

// onlyTransform is the property transform.
func (st *Style) onlyTransform() string {
	if st.moves <= len(st.Transform) {
		return st.Transform[st.moves:]
	}
	return st.Transform
}

// setTransform gives st another transform.
func (st *Style) setTransform(v string) {
	if st.moves == 0 {
		st.Transform = v
		return
	}
	st.setMoves(st.own, v)
}

// unmoved is st with nothing but its transform.
func (st *Style) unmoved() *Style {
	if st.moves == 0 {
		return st
	}
	c := *st
	c.Transform, c.moves, c.own = st.onlyTransform(), 0, nil
	return &c
}

// mixMove is moveNames[i] at the part k of the way from a to b.
func (st *Style) mixMove(i int, a, b string, k float64) string {
	if a == "none" && b == "none" {
		return a
	}
	switch i {
	case 0:
		x, y := st.wayOf(a), st.wayOf(b)
		for j := range x {
			x[j] = mixLength(x[j], y[j], k)
		}
		return wayText(x)
	case 1:
		x, ok := turnOf(a)
		y, fine := turnOf(b)
		if !ok || !fine {
			break
		}
		return x.toward(y, k).String()
	case 2:
		x, ok := scalesOf(a)
		y, fine := scalesOf(b)
		if !ok || !fine {
			break
		}
		for j := range x {
			x[j] = mixed(x[j], y[j], k)
		}
		return scalesText(x)
	}
	if k < 0.5 {
		return a
	}
	return b
}

// addMove is moveNames[i] of a and then of b.
func (st *Style) addMove(i int, a, b string) string {
	switch i {
	case 0:
		x, y := st.wayOf(a), st.wayOf(b)
		for j := range x {
			x[j] = addLength(x[j], y[j])
		}
		return wayText(x)
	case 1:
		x, ok := turnOf(a)
		y, fine := turnOf(b)
		if ok && fine {
			return x.then(y).String()
		}
	case 2:
		x, ok := scalesOf(a)
		y, fine := scalesOf(b)
		if ok && fine {
			for j := range x {
				x[j] *= y[j]
			}
			return scalesText(x)
		}
	}
	return b
}

// wayOf is a translate as three lengths.
func (st *Style) wayOf(v string) (out [3]Length) {
	for i, w := range topFields(v) {
		if l, ok := parseLen(w); ok && i < 3 && w != "none" {
			if out[i] = st.fixed(l); out[i].Unit == UnitNumber {
				out[i].Unit = UnitPx
			}
		}
	}
	for i := range out {
		if out[i] == (Length{}) {
			out[i] = Length{Unit: UnitPx}
		}
	}
	return out
}

func wayText(l [3]Length) string {
	var out [3]string
	for i := range l {
		if out[i] = l[i].expr(); l[i].Unit == UnitCalc {
			if !strings.HasPrefix(out[i], "calc(") {
				out[i] = "calc(" + out[i] + ")"
			}
			if sum, ok := sumOf(Length{Unit: UnitCalc, Expr: out[i]}); ok {
				out[i] = sum.text()
			}
		}
	}
	if out[2] == "0px" {
		return out[0] + " " + out[1]
	}
	return strings.Join(out[:], " ")
}

func scalesOf(v string) (out [3]float64, ok bool) {
	out = [3]float64{1, 1, 1}
	at := topFields(v)
	if len(at) == 1 && at[0] == "none" {
		return out, true
	}
	for i, w := range at {
		part := 1.0
		if p, ok := strings.CutSuffix(w, "%"); ok {
			w, part = p, 100
		}
		n, err := strconv.ParseFloat(w, 64)
		if err != nil || i > 2 {
			return out, false
		}
		out[i] = n / part
	}
	if len(at) == 1 {
		out[1] = out[0]
	}
	return out, len(at) > 0
}

func scalesText(v [3]float64) string {
	x, y, z := cssNumber(v[0]), cssNumber(v[1]), cssNumber(v[2])
	switch {
	case z != "1":
		return x + " " + y + " " + z
	case x != y:
		return x + " " + y
	}
	return x
}

// axisTurn is a rotate: degrees about an axis.
type axisTurn struct {
	axis [3]float64
	by   float64
}

// turnOf reads a rotate. None is one about no axis.
func turnOf(v string) (t axisTurn, ok bool) {
	at := topFields(v)
	if len(at) == 1 && at[0] == "none" {
		return t, true
	}
	var nums []float64
	angle, named := false, false
	for _, w := range at {
		n, err := strconv.ParseFloat(w, 64)
		switch {
		case (w == "x" || w == "y" || w == "z") && !named:
			t.axis[w[0]-'x'], named = 1, true
		case err == nil:
			nums = append(nums, n)
		default:
			r, fine := parseAngle(w)
			if !fine || angle {
				return t, false
			}
			t.by, angle = math.Round(r*180/math.Pi*1e10)/1e10, true
		}
	}
	switch {
	case !angle || named && nums != nil:
		return t, false
	case len(nums) == 3:
		t.axis = [3]float64(nums)
	case nums != nil:
		return t, false
	case !named:
		t.axis[2] = 1
	}
	return t, true
}

// String is t as Chromium writes it.
func (t axisTurn) String() string {
	x, y, z := t.axis[0], t.axis[1], t.axis[2]
	by := cssNumber(t.by) + "deg"
	switch {
	case x > 0 && y == 0 && z == 0:
		return "x " + by
	case y > 0 && x == 0 && z == 0:
		return "y " + by
	case z > 0 && x == 0 && y == 0:
		return by
	}
	return cssNumber(x) + " " + cssNumber(y) + " " + cssNumber(z) + " " + by
}

func (t axisTurn) unit() [3]float64 {
	n := math.Sqrt(t.axis[0]*t.axis[0] + t.axis[1]*t.axis[1] + t.axis[2]*t.axis[2])
	if n == 0 {
		return [3]float64{0, 0, 1}
	}
	return [3]float64{t.axis[0] / n, t.axis[1] / n, t.axis[2] / n}
}

// sameAxis is the axis that a and b turn about, and how far each does.
func sameAxis(a, b axisTurn) (axis [3]float64, x, y float64, ok bool) {
	const near = 1e-4
	none := [3]float64{}
	stillA, stillB := a.axis == none, b.axis == none
	if !stillA && !stillB {
		stillA, stillB = math.Abs(a.by) < near, math.Abs(b.by) < near
	}
	switch {
	case stillA && stillB:
		return [3]float64{0, 0, 1}, 0, 0, true
	case stillA:
		return b.unit(), 0, b.by, true
	case stillB:
		return a.unit(), a.by, 0, true
	}
	p, q := a.unit(), b.unit()
	dot := p[0]*q[0] + p[1]*q[1] + p[2]*q[2]
	return p, a.by, b.by, dot >= 0 && math.Abs(1-dot*dot) <= near
}

// spin is a turn as a quaternion: x, y, z and w.
type spin [4]float64

func (t axisTurn) spin() spin {
	u := t.unit()
	s, c := math.Sincos(t.by * math.Pi / 360)
	return spin{u[0] * s, u[1] * s, u[2] * s, c}
}

func (q spin) turn() axisTurn {
	t := axisTurn{axis: [3]float64{q[0], q[1], q[2]}, by: 2 * math.Acos(max(-1, min(1, q[3]))) * 180 / math.Pi}
	t.axis = t.unit()
	return t
}

func (t axisTurn) toward(to axisTurn, k float64) axisTurn {
	if axis, x, y, ok := sameAxis(t, to); ok {
		return axisTurn{axis, mixed(x, y, k)}
	}
	a, b := t.spin(), to.spin()
	near := a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3]
	if near < 0 { // the short way
		a, near = spin{-a[0], -a[1], -a[2], -a[3]}, -near
	}
	near = min(near, 1)
	far := math.Sqrt(1 - near*near)
	if far < 1e-5 {
		return t.spin().turn()
	}
	half := math.Acos(near)
	p, q := math.Sin((1-k)*half)/far, math.Sin(k*half)/far
	return spin{p*a[0] + q*b[0], p*a[1] + q*b[1], p*a[2] + q*b[2], p*a[3] + q*b[3]}.turn()
}

// then is t and next one after the other.
func (t axisTurn) then(next axisTurn) axisTurn {
	if axis, x, y, ok := sameAxis(t, next); ok {
		return axisTurn{axis, x + y}
	}
	a, b := t.spin(), next.spin()
	q := spin{
		a[3]*b[0] + a[0]*b[3] + a[1]*b[2] - a[2]*b[1],
		a[3]*b[1] - a[0]*b[2] + a[1]*b[3] + a[2]*b[0],
		a[3]*b[2] + a[0]*b[1] - a[1]*b[0] + a[2]*b[3],
		a[3]*b[3] - a[0]*b[0] - a[1]*b[1] - a[2]*b[2],
	}
	if q[3] < 0 {
		q = spin{-q[0], -q[1], -q[2], -q[3]}
	}
	return q.turn()
}

// RotateText writes a rotate as Chromium does, in a computed value in degrees.
func RotateText(v string, computed bool) string {
	t, ok := turnOf(v)
	if !ok || v == "none" {
		return v
	}
	if computed {
		return t.String()
	}
	for _, w := range topFields(v) {
		if _, ok := parseAngle(w); ok && w != "0" {
			if _, err := strconv.ParseFloat(w, 64); err == nil {
				continue
			}
			s := t.String()
			return s[:strings.LastIndexByte(s, ' ')+1] + w
		}
	}
	return v
}
