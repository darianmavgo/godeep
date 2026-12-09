package main

import "math"

// Vec3 is a 3D point or direction vector (Z-UP: X=MIME, Y=Protocols, Z=Apple Silicon Depth).
type Vec3 struct {
	X, Y, Z float64
}

// Mat4 is a column-major 4x4 float32 matrix suitable for OpenGL glLoadMatrixf
// and WebGL uniformMatrix4fv.
type Mat4 [16]float32

func mat4Identity() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

func mat4Mul(a, b Mat4) Mat4 {
	var out Mat4
	for col := 0; col < 4; col++ {
		for row := 0; row < 4; row++ {
			var sum float32
			for k := 0; k < 4; k++ {
				sum += a[k*4+row] * b[col*4+k]
			}
			out[col*4+row] = sum
		}
	}
	return out
}

func mat4Perspective(fovyDeg, aspect, zNear, zFar float64) Mat4 {
	if aspect <= 0 {
		aspect = 1
	}
	f := 1.0 / math.Tan((fovyDeg*math.Pi/180.0)/2.0)
	nf := 1.0 / (zNear - zFar)
	return Mat4{
		float32(f / aspect), 0, 0, 0,
		0, float32(f), 0, 0,
		0, 0, float32((zFar + zNear) * nf), -1,
		0, 0, float32(2 * zFar * zNear * nf), 0,
	}
}

func mat4LookAt(eye, center, up Vec3) Mat4 {
	fx := center.X - eye.X
	fy := center.Y - eye.Y
	fz := center.Z - eye.Z
	flen := math.Sqrt(fx*fx + fy*fy + fz*fz)
	if flen == 0 {
		return mat4Identity()
	}
	fx /= flen
	fy /= flen
	fz /= flen

	// s = f x up
	sx := fy*up.Z - fz*up.Y
	sy := fz*up.X - fx*up.Z
	sz := fx*up.Y - fy*up.X
	slen := math.Sqrt(sx*sx + sy*sy + sz*sz)
	if slen == 0 {
		return mat4Identity()
	}
	sx /= slen
	sy /= slen
	sz /= slen

	// u = s x f
	ux := sy*fz - sz*fy
	uy := sz*fx - sx*fz
	uz := sx*fy - sy*fx

	return Mat4{
		float32(sx), float32(ux), float32(-fx), 0,
		float32(sy), float32(uy), float32(-fy), 0,
		float32(sz), float32(uz), float32(-fz), 0,
		float32(-(sx*eye.X + sy*eye.Y + sz*eye.Z)),
		float32(-(ux*eye.X + uy*eye.Y + uz*eye.Z)),
		float32(fx*eye.X + fy*eye.Y + fz*eye.Z),
		1,
	}
}

// orbitEye computes a Z-UP spherical orbit position around center.
func orbitEye(center Vec3, radius, yawDeg, pitchDeg float64) Vec3 {
	yaw := yawDeg * math.Pi / 180.0
	pitch := pitchDeg * math.Pi / 180.0
	cp := math.Cos(pitch)
	return Vec3{
		X: center.X + radius*cp*math.Cos(yaw),
		Y: center.Y + radius*cp*math.Sin(yaw),
		Z: center.Z + radius*math.Sin(pitch),
	}
}

// edgeControlPoint returns a curved 3D Bézier control point so axis-aligned
// dependency arrows bow cleanly outward instead of piling on top of each other.
func edgeControlPoint(e Dependency) Vec3 {
	mx := (e.X1 + e.X2) * 0.5
	my := (e.Y1 + e.Y2) * 0.5
	mz := (e.Z1 + e.Z2) * 0.5
	if e.FromAxis == "Z" && e.ToAxis == "Z" {
		arch := math.Max(4.0, math.Abs(e.Z2-e.Z1)*0.30)
		return Vec3{X: mx - arch*0.75, Y: my - arch*0.75, Z: mz}
	}
	if e.FromAxis == "Y" && e.ToAxis == "Y" {
		arch := math.Max(4.0, math.Abs(e.Y2-e.Y1)*0.28)
		return Vec3{X: mx - arch*0.55, Y: my, Z: mz + arch*0.8}
	}
	if e.FromAxis == "X" && e.ToAxis == "X" {
		arch := math.Max(4.0, math.Abs(e.X2-e.X1)*0.28)
		return Vec3{X: mx, Y: my - arch*0.65, Z: mz + arch*0.7}
	}
	if e.Relation == "enables" {
		return Vec3{X: mx, Y: my, Z: mz + 10.0}
	}
	return Vec3{X: mx, Y: my, Z: mz}
}

func quadBezier3D(p0, p1, p2 Vec3, t float64) Vec3 {
	u := 1.0 - t
	return Vec3{
		X: u*u*p0.X + 2*u*t*p1.X + t*t*p2.X,
		Y: u*u*p0.Y + 2*u*t*p1.Y + t*t*p2.Y,
		Z: u*u*p0.Z + 2*u*t*p1.Z + t*t*p2.Z,
	}
}

// projectPoint projects world coordinates p using mvp into NDC [-1, 1] and
// 2D pixel coordinates (sx, sy) for a viewport of width w and height h.
func projectPoint(mvp Mat4, p Vec3, w, h float64) (sx, sy, ndcZ float64, visible bool) {
	x := float64(mvp[0])*p.X + float64(mvp[4])*p.Y + float64(mvp[8])*p.Z + float64(mvp[12])
	y := float64(mvp[1])*p.X + float64(mvp[5])*p.Y + float64(mvp[9])*p.Z + float64(mvp[13])
	z := float64(mvp[2])*p.X + float64(mvp[6])*p.Y + float64(mvp[10])*p.Z + float64(mvp[14])
	cw := float64(mvp[3])*p.X + float64(mvp[7])*p.Y + float64(mvp[11])*p.Z + float64(mvp[15])
	if cw <= 1e-6 {
		return 0, 0, 0, false
	}
	nx := x / cw
	ny := y / cw
	nz := z / cw
	sx = (nx*0.5 + 0.5) * w
	sy = (1.0 - (ny*0.5 + 0.5)) * h
	return sx, sy, nz, nz >= -1.0 && nz <= 1.0
}
