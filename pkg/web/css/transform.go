package css

import (
	"math"
	"strconv"
	"strings"
)

// Matrix takes the point x, y to A*x+C*y+E, B*x+D*y+F.
type Matrix struct{ A, B, C, D, E, F float64 }

// Mul is the matrix that does n and then m.
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		m.A*n.A + m.C*n.B, m.B*n.A + m.D*n.B,
		m.A*n.C + m.C*n.D, m.B*n.C + m.D*n.D,
		m.A*n.E + m.C*n.F + m.E, m.B*n.E + m.D*n.F + m.F,
	}
}

// Straight reports whether m only moves things.
func (m Matrix) Straight() bool {
	const near = 1e-9
	return math.Abs(m.A-1) < near && math.Abs(m.D-1) < near && math.Abs(m.B) < near && math.Abs(m.C) < near
}

// String is m as getComputedStyle writes it.
func (m Matrix) String() string {
	var b strings.Builder
	b.WriteString("matrix(")
	for i, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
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

// TransformMatrix is what the translate, rotate, scale and transform
// properties do to a w by h box, about its origin. What they do in depth is
// seen from the front. ok is false if they do nothing.
func (st *Style) TransformMatrix(w, h float64) (m Matrix, ok bool) {
	m = Matrix{A: 1, D: 1}
	for rest := st.Transform; ; {
		var name string
		var args []string
		if name, args, rest = nextFunc(rest); name == "" {
			return m, ok
		}
		if f, fine := transformFunc(name, args, st.FontSize, w, h); fine {
			m, ok = m.Mul(f), true
		}
	}
}

// Origin is the point of a w by h box that a transform leaves where it is.
func (st *Style) Origin(w, h float64) (x, y float64) {
	x, y = w/2, h/2
	at := topFields(st.TransformOrigin)
	if len(at) == 0 {
		return x, y
	}
	if len(at) > 1 && (at[0] == "top" || at[0] == "bottom" || at[1] == "left" || at[1] == "right") {
		at[0], at[1] = at[1], at[0]
	} else if len(at) == 1 && (at[0] == "top" || at[0] == "bottom") {
		at = []string{"center", at[0]}
	}
	along := func(s string, size float64) float64 {
		switch s {
		case "left", "top":
			return 0
		case "right", "bottom":
			return size
		}
		if l, ok := parseLen(s); ok {
			if v, ok := Resolve(l, st.FontSize, size); ok {
				return v
			}
		}
		return size / 2
	}
	x = along(at[0], w)
	if len(at) > 1 {
		y = along(at[1], h)
	}
	return x, y
}

// topFields splits s at the spaces that aren't in brackets.
func topFields(s string) (out []string) {
	depth, from := 0, -1
	for i := 0; i <= len(s); i++ {
		if i == len(s) || depth == 0 && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			if from >= 0 {
				out = append(out, strings.ToLower(s[from:i]))
			}
			from = -1
			continue
		}
		if from < 0 {
			from = i
		}
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	return out
}

// nextFunc is the first function of s, and what comes after it.
func nextFunc(s string) (name string, args []string, rest string) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return "", nil, ""
	}
	name = strings.ToLower(strings.TrimSpace(s[:open]))
	depth, from := 0, open+1
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ',':
			if depth == 1 {
				args = append(args, strings.TrimSpace(s[from:i]))
				from = i + 1
			}
		case ')':
			if depth--; depth == 0 {
				return name, append(args, strings.TrimSpace(s[from:i])), s[i+1:]
			}
		}
	}
	return "", nil, ""
}

func transformFunc(name string, args []string, font, w, h float64) (Matrix, bool) {
	ok := true
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	num := func(i int, otherwise float64) float64 {
		s := arg(i)
		if s == "" {
			return otherwise
		}
		part := 1.0
		if v, pc := strings.CutSuffix(s, "%"); pc {
			s, part = v, 0.01
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			if v, ok = evalMathFuncVP(strings.ToLower(s), font, 1, DefaultViewportW, DefaultViewportH); !ok {
				return otherwise
			}
		}
		return v * part
	}
	length := func(i int, of float64) float64 {
		s := arg(i)
		if s == "" {
			return 0
		}
		l, fine := parseLen(s)
		v := 0.0
		if fine {
			v, fine = Resolve(l, font, of)
		}
		ok = ok && fine
		return v
	}
	turn := func(i int) float64 {
		a, fine := parseAngle(arg(i))
		ok = ok && fine
		return a
	}
	m := Matrix{A: 1, D: 1}
	switch name {
	case "matrix":
		m = Matrix{num(0, 1), num(1, 0), num(2, 0), num(3, 1), num(4, 0), num(5, 0)}
	case "matrix3d":
		m = Matrix{num(0, 1), num(1, 0), num(4, 0), num(5, 1), num(12, 0), num(13, 0)}
	case "translate", "translate3d":
		m.E, m.F = length(0, w), length(1, h)
	case "translatex":
		m.E = length(0, w)
	case "translatey":
		m.F = length(0, h)
	case "scale", "scale3d":
		m.A = num(0, 1)
		m.D = num(1, m.A)
	case "scalex":
		m.A = num(0, 1)
	case "scaley":
		m.D = num(0, 1)
	case "rotate", "rotatez", "rotate3d":
		i := 0
		if name == "rotate3d" {
			if i = 3; num(2, 0) == 0 {
				return m, false
			}
		}
		sin, cos := math.Sincos(turn(i))
		m.A, m.B, m.C, m.D = cos, sin, -sin, cos
	case "rotatex":
		m.D = math.Cos(turn(0))
	case "rotatey":
		m.A = math.Cos(turn(0))
	case "skew":
		m.C = math.Tan(turn(0))
		if len(args) > 1 {
			m.B = math.Tan(turn(1))
		}
	case "skewx":
		m.C = math.Tan(turn(0))
	case "skewy":
		m.B = math.Tan(turn(0))
	default:
		return m, false
	}
	return m, ok
}

// parseAngle is an angle in radians.
func parseAngle(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "0" {
		return 0, true
	}
	part := 1.0
	if in, ok := strings.CutPrefix(s, "calc("); ok { // calc(180deg * -1)
		in, _ = strings.CutSuffix(in, ")")
		a, b, times := strings.Cut(in, "*")
		if !times {
			return parseAngle(in)
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(b), 64); err == nil {
			s, part = strings.TrimSpace(a), v
		} else if v, err := strconv.ParseFloat(strings.TrimSpace(a), 64); err == nil {
			s, part = strings.TrimSpace(b), v
		}
	}
	for _, u := range [4]struct {
		name string
		is   float64
	}{{"grad", math.Pi / 200}, {"deg", math.Pi / 180}, {"rad", 1}, {"turn", 2 * math.Pi}} {
		if n, ok := strings.CutSuffix(s, u.name); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			return v * u.is * part, err == nil
		}
	}
	return 0, false
}

// ownTransforms writes the translate, rotate and scale properties as the
// functions that do the same before a transform.
func ownTransforms(translate, rotate, scale string) string {
	var out strings.Builder
	add := func(name, val string) {
		f := topFields(val)
		if len(f) == 0 || f[0] == "none" {
			return
		}
		if name == "rotate" && len(f) > 1 { // about an axis
			switch f[0] {
			case "x", "y", "z":
				name, f = "rotate"+f[0], f[1:]
			default:
				name = "rotate3d"
			}
		}
		out.WriteString(name + "(" + strings.Join(f, ",") + ") ")
	}
	add("translate", translate)
	add("rotate", rotate)
	add("scale", scale)
	return out.String()
}
