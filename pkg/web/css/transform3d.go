package css

import (
	"math"
	"strconv"
	"strings"
)

// Matrix4 is a transform in space, row by row: the point x, y, z goes to what
// the first three rows make of x, y, z, 1, through what the last one makes.
type Matrix4 [16]float64

// Identity4 moves nothing.
var Identity4 = Matrix4{0: 1, 5: 1, 10: 1, 15: 1}

// Mul is the matrix that does n and then m.
func (m Matrix4) Mul(n Matrix4) (out Matrix4) {
	for r := range 4 {
		for c := range 4 {
			for k := range 4 {
				out[4*r+c] += m[4*r+k] * n[4*k+c]
			}
		}
	}
	return out
}

// Move4 moves by x, y, z.
func Move4(x, y, z float64) Matrix4 {
	m := Identity4
	m[3], m[7], m[11] = x, y, z
	return m
}

// Perspective4 is what an eye sees that is d in front of the page.
func Perspective4(d float64) Matrix4 {
	m := Identity4
	m[14] = -1 / max(1, d)
	return m
}

func matrix4(m Matrix) Matrix4 {
	return Matrix4{0: m.A, 1: m.C, 3: m.E, 4: m.B, 5: m.D, 7: m.F, 10: 1, 15: 1}
}

// Flat reports whether m does nothing in depth.
func (m Matrix4) Flat() bool {
	const near = 1e-9
	for _, i := range [8]int{2, 6, 8, 9, 11, 12, 13, 14} {
		if math.Abs(m[i]) > near {
			return false
		}
	}
	return math.Abs(m[10]-1) < near && math.Abs(m[15]-1) < near
}

// Away reports whether m shows the back of a page.
func (m Matrix4) Away() bool {
	minor := func(rows, cols [3]int) float64 {
		at := func(r, c int) float64 { return m[4*rows[r]+cols[c]] }
		return at(0, 0)*(at(1, 1)*at(2, 2)-at(1, 2)*at(2, 1)) - at(0, 1)*(at(1, 0)*at(2, 2)-at(1, 2)*at(2, 0)) + at(0, 2)*(at(1, 0)*at(2, 1)-at(1, 1)*at(2, 0))
	}
	rest := [4][3]int{{1, 2, 3}, {0, 2, 3}, {0, 1, 3}, {0, 1, 2}}
	det, sign := 0.0, 1.0
	for c := range 4 {
		det += sign * m[c] * minor(rest[0], rest[c])
		sign = -sign
	}
	return minor(rest[2], rest[2])*det < 0
}

// String is m as getComputedStyle writes it, column by column.
func (m Matrix4) String() string {
	var b strings.Builder
	b.WriteString("matrix3d(")
	for i := range 16 {
		v := m[4*(i%4)+i/4]
		if i > 0 {
			b.WriteString(", ")
		}
		if math.Abs(v) < 1e-10 {
			v = 0
		}
		b.WriteString(strconv.FormatFloat(v, 'g', 6, 64))
	}
	b.WriteString(")")
	return b.String()
}

// Transform4 is TransformMatrix in space.
func (st *Style) Transform4(w, h float64) (m Matrix4, ok bool) {
	m = Identity4
	for rest := st.Transform; ; {
		var name string
		var args []string
		if name, args, rest = nextFunc(rest); name == "" {
			return m, ok
		}
		if f, fine := transformFunc4(name, args, st.FontSize, w, h); fine {
			m, ok = m.Mul(f), true
		}
	}
}

func transformFunc4(name string, args []string, font, w, h float64) (Matrix4, bool) {
	length := func(i int) (float64, bool) {
		if i >= len(args) {
			return 0, false
		}
		l, ok := parseLen(args[i])
		if !ok {
			return 0, false
		}
		return Resolve(l, font, 0)
	}
	num := func(i int) (float64, bool) {
		if i >= len(args) {
			return 0, false
		}
		return plainNumber(args[i])
	}
	m := Identity4
	switch name {
	case "perspective":
		if d, ok := length(0); ok {
			return Perspective4(d), true
		}
		return m, len(args) == 1 && args[0] == "none"
	case "translatez":
		z, ok := length(0)
		return Move4(0, 0, z), ok
	case "scalez":
		z, ok := num(0)
		m[10] = z
		return m, ok
	case "rotatex", "rotatey":
		if len(args) != 1 {
			return m, false
		}
		a, ok := parseAngle(args[0])
		if name == "rotatex" {
			return rotation(1, 0, 0, a), ok
		}
		return rotation(0, 1, 0, a), ok
	case "rotate3d":
		x, ok0 := num(0)
		y, ok1 := num(1)
		z, ok2 := num(2)
		if !ok0 || !ok1 || !ok2 || len(args) != 4 {
			return m, false
		}
		a, ok := parseAngle(args[3])
		return rotation(x, y, z, a), ok
	case "matrix3d":
		if len(args) != 16 {
			return m, false
		}
		for i := range 16 {
			v, ok := num(i)
			if !ok {
				return m, false
			}
			m[4*(i%4)+i/4] = v
		}
		return m, true
	}
	flat, ok := transformFunc(name, args, font, w, h)
	if !ok {
		return m, false
	}
	m = matrix4(flat)
	switch name {
	case "translate3d":
		m[11], ok = length(2)
	case "scale3d":
		m[10], ok = num(2)
	}
	return m, ok
}

// rotation turns by an angle about the axis x, y, z.
func rotation(x, y, z, angle float64) Matrix4 {
	long := math.Sqrt(x*x + y*y + z*z)
	if long == 0 {
		return Identity4
	}
	x, y, z = x/long, y/long, z/long
	sin, cos := math.Sincos(angle)
	if math.Abs(cos) < 1e-12 {
		cos = 0
	}
	if math.Abs(sin) < 1e-12 {
		sin = 0
	}
	v := 1 - cos
	return Matrix4{
		x*x*v + cos, x*y*v - z*sin, x*z*v + y*sin, 0,
		y*x*v + z*sin, y*y*v + cos, y*z*v - x*sin, 0,
		z*x*v - y*sin, z*y*v + x*sin, z*z*v + cos, 0,
		0, 0, 0, 1,
	}
}

// Space is how an element holds what is in it in space, if it isn't flat.
type Space struct {
	Eye        float64 // how far the eye is from what is in the element, 0 if it sees it flat
	EyeAt      string  // perspective-origin
	Deep       bool    // what is in it isn't put on the page of it: transform-style: preserve-3d
	BackHidden bool    // backface-visibility
}

// EyeOver is the point of a w by h box that the eye is over.
func (s *Space) EyeOver(w, h float64) (x, y float64) { return positionIn(s.EyeAt, w, h) }

func sameSpace(a, b *Space) bool { return a == b || a != nil && b != nil && *a == *b }
