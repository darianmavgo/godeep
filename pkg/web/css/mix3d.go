package css

import "math"

// parts4 is a transform in space taken apart (CSS Transforms 2, 16.1): what
// it does is scale, skew, turn, move and perspective, in that order.
type parts4 struct {
	move, scale, skew [3]float64 // skew: xy, xz, yz
	far               [4]float64 // the last row, of perspective
	turn              [4]float64 // a quaternion, w last
}

func (m Matrix4) apart() (p parts4, ok bool) {
	if m[15] == 0 {
		return p, false
	}
	for i := range 15 {
		m[i] /= m[15]
	}
	m[15] = 1
	last := [4]float64{m[12], m[13], m[14], 1}
	flat := m
	flat[12], flat[13], flat[14] = 0, 0, 0
	if p.far, ok = flat.solveRow(last); !ok {
		return p, false
	}
	p.move = [3]float64{m[3], m[7], m[11]}
	var col [3][3]float64
	for c := range 3 {
		col[c] = [3]float64{m[c], m[4+c], m[8+c]}
	}
	dot := func(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	less := func(a, b [3]float64, k float64) [3]float64 {
		return [3]float64{a[0] - k*b[0], a[1] - k*b[1], a[2] - k*b[2]}
	}
	unit := func(i int) bool {
		p.scale[i] = math.Sqrt(dot(col[i], col[i]))
		if p.scale[i] == 0 {
			return false
		}
		col[i] = less([3]float64{}, col[i], -1/p.scale[i])
		return true
	}
	if !unit(0) {
		return p, false
	}
	p.skew[0] = dot(col[0], col[1])
	col[1] = less(col[1], col[0], p.skew[0])
	if !unit(1) {
		return p, false
	}
	p.skew[0] /= p.scale[1]
	p.skew[1] = dot(col[0], col[2])
	col[2] = less(col[2], col[0], p.skew[1])
	p.skew[2] = dot(col[1], col[2])
	col[2] = less(col[2], col[1], p.skew[2])
	if !unit(2) {
		return p, false
	}
	p.skew[1] /= p.scale[2]
	p.skew[2] /= p.scale[2]
	cross := [3]float64{col[1][1]*col[2][2] - col[1][2]*col[2][1], col[1][2]*col[2][0] - col[1][0]*col[2][2], col[1][0]*col[2][1] - col[1][1]*col[2][0]}
	if dot(col[0], cross) < 0 { // mirrored
		for i := range 3 {
			p.scale[i] = -p.scale[i]
			col[i] = less([3]float64{}, col[i], 1)
		}
	}
	// By the largest of its four numbers, as the others may be next to nothing.
	x, y, z := col[0][0], col[1][1], col[2][2]
	yz, zx, xy := col[1][2]+col[2][1], col[2][0]+col[0][2], col[0][1]+col[1][0]
	wx, wy, wz := col[1][2]-col[2][1], col[2][0]-col[0][2], col[0][1]-col[1][0]
	big := 1 + x + y + z
	p.turn = [4]float64{wx, wy, wz, big}
	for i, o := range [...][4]float64{{1 + x - y - z, xy, zx, wx}, {xy, 1 - x + y - z, yz, wy}, {zx, yz, 1 - x - y + z, wz}} {
		if v := o[i]; v > big {
			big, p.turn = v, o
		}
	}
	for i := range p.turn {
		p.turn[i] /= 2 * math.Sqrt(big)
	}
	return p, true
}

// solveRow is the row q for which q times m is p.
func (m Matrix4) solveRow(p [4]float64) (q [4]float64, ok bool) {
	var a [4][5]float64
	for r := range 4 {
		for c := range 4 {
			a[r][c] = m[4*c+r]
		}
		a[r][4] = p[r]
	}
	for i := range 4 {
		best := i
		for r := i + 1; r < 4; r++ {
			if math.Abs(a[r][i]) > math.Abs(a[best][i]) {
				best = r
			}
		}
		if a[i], a[best] = a[best], a[i]; math.Abs(a[i][i]) < 1e-12 {
			return q, false
		}
		for r := range 4 {
			if r != i {
				for k, c := a[r][i]/a[i][i], i; c < 5; c++ {
					a[r][c] -= k * a[i][c]
				}
			}
		}
	}
	for i := range 4 {
		q[i] = a[i][4] / a[i][i]
	}
	return q, true
}

// mixMatrix4 is the transform between a and b. It reports false if one of
// them can't be taken apart.
func mixMatrix4(a, b Matrix4, k float64) (Matrix4, bool) {
	p, ok := a.apart()
	q, fine := b.apart()
	if !ok || !fine {
		return Matrix4{}, false
	}
	for i := range 3 {
		p.move[i] = mixed(p.move[i], q.move[i], k)
		p.scale[i] = mixed(p.scale[i], q.scale[i], k)
		p.skew[i] = mixed(p.skew[i], q.skew[i], k)
	}
	cos := 0.0
	for i := range 4 {
		p.far[i] = mixed(p.far[i], q.far[i], k)
		cos += p.turn[i] * q.turn[i]
	}
	from, to := 1-k, k
	if cos < 0 { // the short way
		cos, from = -cos, k-1
	}
	if cos < 1-1e-9 {
		angle := math.Acos(cos)
		from = math.Copysign(math.Sin((1-k)*angle)/math.Sin(angle), from)
		to = math.Sin(k*angle) / math.Sin(angle)
	}
	for i := range 4 {
		p.turn[i] = p.turn[i]*from + q.turn[i]*to
	}
	x, y, z, w := p.turn[0], p.turn[1], p.turn[2], p.turn[3]
	out := Identity4
	copy(out[12:], p.far[:])
	turn := Matrix4{
		1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w), 0,
		2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w), 0,
		2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y), 0,
		0, 0, 0, 1,
	}
	skew := Matrix4{1, p.skew[0], p.skew[1], 0, 0, 1, p.skew[2], 0, 0, 0, 1, 0, 0, 0, 0, 1}
	scale := Matrix4{p.scale[0], 0, 0, 0, 0, p.scale[1], 0, 0, 0, 0, p.scale[2], 0, 0, 0, 0, 1}
	return out.Mul(Move4(p.move[0], p.move[1], p.move[2])).Mul(turn).Mul(skew).Mul(scale), true
}
