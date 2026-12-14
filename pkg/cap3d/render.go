package cap3d

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
)

// Camera describes the Z-UP 3D orbit camera matching tools/capability3d/webgl.go.
type Camera struct {
	YawDeg   float64
	PitchDeg float64
	Radius   float64
	Target   Vec3
}

// DefaultCamera returns the 3D isometric preset.
func DefaultCamera() Camera {
	return Camera{
		YawDeg:   -128,
		PitchDeg: 22,
		Radius:   245,
		Target:   Vec3{48, 48, 48},
	}
}

// PresetCamera returns one of the 5 named camera views (1..5).
func PresetCamera(n int) (Camera, string) {
	switch n {
	case 2:
		return Camera{YawDeg: -90, PitchDeg: 8, Radius: 225, Target: Vec3{48, 48, 48}}, "Z-X"
	case 3:
		return Camera{YawDeg: 0, PitchDeg: 8, Radius: 225, Target: Vec3{48, 48, 48}}, "Z-Y"
	case 4:
		return Camera{YawDeg: -90, PitchDeg: 84, Radius: 225, Target: Vec3{48, 48, 48}}, "X-Y"
	case 5:
		return Camera{YawDeg: -132, PitchDeg: 20, Radius: 155, Target: Vec3{74, 74, 74}}, "APEX"
	default:
		return DefaultCamera(), "ISO"
	}
}

// Vec3 is a 3D point or vector.
type Vec3 struct{ X, Y, Z float64 }

func (a Vec3) Add(b Vec3) Vec3      { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3      { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec3) Scale(s float64) Vec3 { return Vec3{a.X * s, a.Y * s, a.Z * s} }
func (a Vec3) Dot(b Vec3) float64   { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) Cross(b Vec3) Vec3    { return Vec3{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X} }
func (a Vec3) Len() float64         { return math.Sqrt(a.X*a.X + a.Y*a.Y + a.Z*a.Z) }
func (a Vec3) Norm() Vec3 {
	if l := a.Len(); l > 1e-9 {
		return a.Scale(1 / l)
	}
	return Vec3{}
}

type vec3f struct{ x, y, z float32 }

func (a vec3f) dot(b vec3f) float32 { return a.x*b.x + a.y*b.y + a.z*b.z }

func (a vec3f) norm() vec3f {
	l2 := a.x*a.x + a.y*a.y + a.z*a.z
	if l2 <= 1e-12 {
		return vec3f{}
	}
	inv := float32(1.0 / math.Sqrt(float64(l2)))
	return vec3f{a.x * inv, a.y * inv, a.z * inv}
}

type mat4 [16]float64 // column-major

func mat4Mul(a, b mat4) mat4 {
	var out mat4
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += a[k*4+r] * b[c*4+k]
			}
			out[c*4+r] = s
		}
	}
	return out
}

func mat4Perspective(fovDeg, aspect, near, far float64) mat4 {
	f := 1.0 / math.Tan(fovDeg*math.Pi/360.0)
	nf := 1.0 / (near - far)
	return mat4{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, (far + near) * nf, -1,
		0, 0, 2 * far * near * nf, 0,
	}
}

func mat4LookAt(eye, center, up Vec3) mat4 {
	f := center.Sub(eye).Norm()
	s := f.Cross(up).Norm()
	u := s.Cross(f)
	return mat4{
		s.X, u.X, -f.X, 0,
		s.Y, u.Y, -f.Y, 0,
		s.Z, u.Z, -f.Z, 0,
		-s.Dot(eye), -u.Dot(eye), f.Dot(eye), 1,
	}
}

// HUD holds live telemetry and layout hints displayed over the 3D scene.
type HUD struct {
	Backend      string
	Preset       string
	FPS          float64
	AGXStamp     uint32
	AGXElapsed   float64 // milliseconds
	AGXActive    bool
	AGXStrip     []byte // optional live AGX ShaderSeq32 BGRA8 strip (w * AGXStripRows * 4)
	AGXStripRows int
	TopInset     int // notch-safe top inset in render pixels
	ShowTorus    bool
	AutoOrbit    bool
	NodeCount    int
	EdgeCount    int
	Diag         FrameDiag
}

// Renderer holds reusable Z-buffer, precomputed atmospheric background, and
// smooth-shaded 3D showcase geometry.
type Renderer struct {
	w, h      int
	zbuf      []float32
	zClear    []float32 // prefilled 1e9 slice for single-copy Z-buffer reset
	bgBuf     []byte    // precomputed deep Tokyo Night radial-gradient background
	octa      [][3]Vec3
	knot      []knotTri
	parts     []particleSeed
	pixWrites int
}

type knotTri struct {
	a, b, c    Vec3
	na, nb, nc Vec3
	ua, ub, uc float32
}

type particleSeed struct {
	ang, rad, spd, hue float64
}

// NewRenderer allocates a reusable Z-buffered renderer for W×H frames.
func NewRenderer(w, h int) *Renderer {
	n := w * h
	r := &Renderer{
		w:      w,
		h:      h,
		zbuf:   make([]float32, n),
		zClear: make([]float32, n),
		bgBuf:  make([]byte, n*4),
	}
	for i := range r.zClear {
		r.zClear[i] = 1e9
	}
	r.buildBackground()
	r.buildOctahedron()
	r.buildTorusKnot(84, 16)
	r.buildParticles(640)
	return r
}

// buildBackground precomputes a smooth deep Tokyo Night space backdrop with a
// subtle central radial nebula glow and edge vignette.
func (r *Renderer) buildBackground() {
	cx := float64(r.w) * 0.5
	cy := float64(r.h) * 0.52
	invRx := 1.0 / math.Max(1, float64(r.w)*0.55)
	invRy := 1.0 / math.Max(1, float64(r.h)*0.55)
	for y := 0; y < r.h; y++ {
		dy := (float64(y) - cy) * invRy
		dy2 := dy * dy
		row := r.bgBuf[y*r.w*4 : (y+1)*r.w*4]
		for x := 0; x < r.w; x++ {
			dx := (float64(x) - cx) * invRx
			d2 := dx*dx + dy2
			glow := math.Exp(-d2 * 1.45)
			vig := 1.0 / (1.0 + d2*0.35)
			rr := (8.0 + 18.0*glow) * vig
			gg := (11.0 + 28.0*glow) * vig
			bb := (20.0 + 46.0*glow) * vig
			off := x * 4
			row[off+0] = clampByte(bb)
			row[off+1] = clampByte(gg)
			row[off+2] = clampByte(rr)
			row[off+3] = 0xff
		}
	}
}

func (r *Renderer) buildOctahedron() {
	top, bot := Vec3{0, 0, 1}, Vec3{0, 0, -1}
	px, nx := Vec3{1, 0, 0}, Vec3{-1, 0, 0}
	py, ny := Vec3{0, 1, 0}, Vec3{0, -1, 0}
	r.octa = [][3]Vec3{
		{top, ny, px}, {top, px, py}, {top, py, nx}, {top, nx, ny},
		{bot, px, ny}, {bot, py, px}, {bot, nx, py}, {bot, ny, nx},
	}
}

func (r *Renderer) buildTorusKnot(segU, segV int) {
	const p, q = 3.0, 5.0
	const majorR, minorR, tubeR = 13.0, 4.8, 2.25
	center := func(u float64) Vec3 {
		rr := majorR + minorR*math.Cos(q*u)
		return Vec3{rr * math.Cos(p*u), rr * math.Sin(p*u), minorR * math.Sin(q*u) * 1.35}
	}
	rings := make([][]Vec3, segU+1)
	norms := make([][]Vec3, segU+1)
	for i := 0; i <= segU; i++ {
		u := float64(i) / float64(segU) * math.Pi * 2
		c := center(u)
		t := center(u + 0.002).Sub(c).Norm()
		n := c.Cross(t).Norm()
		b := t.Cross(n).Norm()
		rings[i] = make([]Vec3, segV+1)
		norms[i] = make([]Vec3, segV+1)
		for j := 0; j <= segV; j++ {
			v := float64(j) / float64(segV) * math.Pi * 2
			cv, sv := math.Cos(v), math.Sin(v)
			nv := n.Scale(cv).Add(b.Scale(sv)).Norm()
			rings[i][j] = c.Add(nv.Scale(tubeR))
			norms[i][j] = nv
		}
	}
	r.knot = make([]knotTri, 0, segU*segV*2)
	for i := 0; i < segU; i++ {
		u0 := float32(i) / float32(segU)
		u1 := float32(i+1) / float32(segU)
		for j := 0; j < segV; j++ {
			a, b, c, d := rings[i][j], rings[i+1][j], rings[i+1][j+1], rings[i][j+1]
			na, nb, nc, nd := norms[i][j], norms[i+1][j], norms[i+1][j+1], norms[i][j+1]
			// Winding (a, c, b) and (a, d, c) aligns geometric face normal with +nv (outward).
			r.knot = append(r.knot,
				knotTri{a: a, b: c, c: b, na: na, nb: nc, nc: nb, ua: u0, ub: u1, uc: u1},
				knotTri{a: a, b: d, c: c, na: na, nb: nd, nc: nc, ua: u0, ub: u0, uc: u1},
			)
		}
	}
}

func (r *Renderer) buildParticles(n int) {
	r.parts = make([]particleSeed, n)
	var seed uint32 = 0x13579bdf
	next := func() float64 {
		seed = seed*1664525 + 1013904223
		return float64(seed) / 4294967296.0
	}
	for i := 0; i < n; i++ {
		r.parts[i] = particleSeed{
			ang: next() * math.Pi * 2,
			rad: next(),
			spd: next(),
			hue: next(),
		}
	}
}

// RenderFrame draws the full 3D Capability Graph + AGX Torus-Knot Showcase into
// pix (BGRA8, stride bytes per row). When clearBg is false, the caller has
// already cleared pix.
func (r *Renderer) RenderFrame(pix []byte, stride int, m *Model, cam Camera, tSec float64, hud HUD, face *font.Face, clearBg bool) {
	_ = r.RenderFrameWithStats(pix, stride, m, cam, tSec, hud, face, clearBg)
}

// RenderFrameWithStats renders one frame with per-pixel Phong shading,
// anti-aliased 3D lines, glowing particles, and notch-safe HUD, returning
// exact per-sub-phase timings and primitive counts.
func (r *Renderer) RenderFrameWithStats(pix []byte, stride int, m *Model, cam Camera, tSec float64, hud HUD, face *font.Face, clearBg bool) RenderStats {
	var stats RenderStats
	if len(pix) < r.h*stride {
		return stats
	}
	r.pixWrites = 0
	tFrame := time.Now()
	tPhase := tFrame
	if clearBg {
		if stride == r.w*4 {
			copy(pix[:len(r.bgBuf)], r.bgBuf)
		} else {
			for y := 0; y < r.h; y++ {
				copy(pix[y*stride:y*stride+r.w*4], r.bgBuf[y*r.w*4:(y+1)*r.w*4])
			}
		}
	}
	copy(r.zbuf, r.zClear)
	stats.ClearZMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	yawR := cam.YawDeg * math.Pi / 180.0
	pitchR := cam.PitchDeg * math.Pi / 180.0
	cp := math.Cos(pitchR)
	eye := Vec3{
		X: cam.Target.X + cam.Radius*cp*math.Cos(yawR),
		Y: cam.Target.Y + cam.Radius*cp*math.Sin(yawR),
		Z: cam.Target.Z + cam.Radius*math.Sin(pitchR),
	}
	proj := mat4Perspective(42, float64(r.w)/float64(r.h), 1, 900)
	view := mat4LookAt(eye, cam.Target, Vec3{0, 0, 1})
	vp := mat4Mul(proj, view)

	// 1. Anti-aliased floor grid (Z=0), outer cube, XYZ axes, verified frontier box
	gridCol := color.RGBA{R: 54, G: 72, B: 112, A: 185}
	cubeCol := color.RGBA{R: 78, G: 98, B: 146, A: 205}
	for i := 0; i <= 100; i += 20 {
		fi := float64(i)
		r.drawLineAA3D(pix, stride, vp, Vec3{fi, 0, 0}, Vec3{fi, 100, 0}, gridCol)
		r.drawLineAA3D(pix, stride, vp, Vec3{0, fi, 0}, Vec3{100, fi, 0}, gridCol)
	}
	cube := [][2]Vec3{
		{{0, 0, 100}, {100, 0, 100}}, {{100, 0, 100}, {100, 100, 100}},
		{{100, 100, 100}, {0, 100, 100}}, {{0, 100, 100}, {0, 0, 100}},
		{{100, 0, 0}, {100, 0, 100}}, {{100, 100, 0}, {100, 100, 100}},
		{{0, 100, 0}, {0, 100, 100}},
	}
	for _, seg := range cube {
		r.drawLineAA3D(pix, stride, vp, seg[0], seg[1], cubeCol)
	}
	r.drawLineAA3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{106, 0, 0}, color.RGBA{R: 48, G: 208, B: 255, A: 255})
	r.drawLineAA3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{0, 106, 0}, color.RGBA{R: 186, G: 130, B: 255, A: 255})
	r.drawLineAA3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{0, 0, 106}, color.RGBA{R: 68, G: 235, B: 158, A: 255})
	r.drawLineAA3D(pix, stride, vp, Vec3{0, -14, 0}, Vec3{100, -14, 0}, color.RGBA{R: 250, G: 92, B: 108, A: 240})

	// Verified Frontier wireframe
	if m.FrontierX > 0 && m.FrontierY > 0 && m.FrontierZ > 0 {
		fx, fy, fz := m.FrontierX, m.FrontierY, m.FrontierZ
		fc := color.RGBA{R: 64, G: 228, B: 152, A: 230}
		fbox := [][2]Vec3{
			{{0, 0, 0}, {fx, 0, 0}}, {{fx, 0, 0}, {fx, fy, 0}}, {{fx, fy, 0}, {0, fy, 0}}, {{0, fy, 0}, {0, 0, 0}},
			{{0, 0, fz}, {fx, 0, fz}}, {{fx, 0, fz}, {fx, fy, fz}}, {{fx, fy, fz}, {0, fy, fz}}, {{0, fy, fz}, {0, 0, fz}},
			{{0, 0, 0}, {0, 0, fz}}, {{fx, 0, 0}, {fx, 0, fz}}, {{fx, fy, 0}, {fx, fy, fz}}, {{0, fy, 0}, {0, fy, fz}},
		}
		for _, seg := range fbox {
			r.drawLineAA3D(pix, stride, vp, seg[0], seg[1], fc)
		}
	}

	// 2. Smooth anti-aliased 3D Bézier dependency & progression edges
	for _, e := range m.Edges {
		if e.Relation != "progression" && !(e.FromAxis == "Z" && e.ToAxis == "Z") {
			continue
		}
		c := color.RGBA{R: 64, G: 228, B: 152, A: 235}
		if e.Relation == "progression" {
			c = color.RGBA{R: 255, G: 205, B: 74, A: 255}
		}
		p0 := Vec3{e.X1, e.Y1, e.Z1}
		p2 := Vec3{e.X2, e.Y2, e.Z2}
		mid := p0.Add(p2).Scale(0.5)
		p1 := Vec3{mid.X + 4, mid.Y + 4, mid.Z + 6}
		prev := p0
		const segs = 10
		for i := 1; i <= segs; i++ {
			t := float64(i) / float64(segs)
			u := 1 - t
			cur := p0.Scale(u * u).Add(p1.Scale(2 * u * t)).Add(p2.Scale(t * t))
			r.drawLineAA3D(pix, stride, vp, prev, cur, c)
			stats.LinesDrawn++
			prev = cur
		}
	}
	stats.LinesDrawn += 12 + len(cube) + 4
	if m.FrontierX > 0 && m.FrontierY > 0 && m.FrontierZ > 0 {
		stats.LinesDrawn += 12
	}
	stats.WireframeMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	// 3. Smooth Per-Pixel Phong + Iridescent Fresnel 3D Torus-Knot Core + soft-glow particles
	if hud.ShowTorus {
		center := Vec3{
			X: math.Max(32, m.FrontierX*0.52),
			Y: math.Max(32, m.FrontierY*0.52),
			Z: math.Max(36, m.FrontierZ*0.58),
		}
		rx, ry, rz := tSec*0.65, tSec*0.42, tSec*0.52
		rot := makeRotXYZ(rx, ry, rz)
		l1 := vec3f{0.55, 0.45, 0.85}.norm()
		l2 := vec3f{-0.75, 0.65, 0.25}.norm()
		viewCenter := eye.Sub(center).Norm()
		vDir := vec3f{float32(viewCenter.X), float32(viewCenter.Y), float32(viewCenter.Z)}
		h1 := vec3f{l1.x + vDir.x, l1.y + vDir.y, l1.z + vDir.z}.norm()
		h2 := vec3f{l2.x + vDir.x, l2.y + vDir.y, l2.z + vDir.z}.norm()
		tPhase32 := float32(tSec * 0.85)

		for _, tri := range r.knot {
			stats.TrisSubmitted++
			a := rot.apply(tri.a).Add(center)
			b := rot.apply(tri.b).Add(center)
			c := rot.apply(tri.c).Add(center)
			fn := b.Sub(a).Cross(c.Sub(a))
			if fn.Dot(eye.Sub(a)) < -0.05 {
				continue // backface cull
			}
			stats.TrisDrawn++
			na := rot.applyf(tri.na)
			nb := rot.applyf(tri.nb)
			nc := rot.applyf(tri.nc)
			r.drawTriPhong3D(pix, stride, vp, a, b, c, na, nb, nc, tri.ua, tri.ub, tri.uc, l1, l2, vDir, h1, h2, tPhase32)
		}

		// Orbiting 3D soft-glow particles
		for _, pt := range r.parts {
			ang := pt.ang + tSec*(0.22+pt.spd*0.36)
			rad := 26.0 + pt.rad*50.0 + 5.0*math.Sin(tSec*1.3+pt.ang*3.0)
			elev := 48.0 + 34.0*math.Sin(pt.ang*2.0+tSec*0.5+pt.rad*5.0)
			pos := Vec3{48 + rad*math.Cos(ang), 48 + rad*math.Sin(ang), elev}
			sx, sy, sz, ok := projectPt(vp, pos, r.w, r.h)
			if !ok || sz < 0 || sz > 1 {
				continue
			}
			ix, iy := int(sx), int(sy)
			if ix < 2 || iy < 2 || ix >= r.w-2 || iy >= r.h-2 {
				continue
			}
			fz := float32(sz)
			if fz > r.zbuf[iy*r.w+ix] {
				continue
			}
			col := color.RGBA{R: 58, G: 218, B: 255, A: 255}
			if pt.hue > 0.66 {
				col = color.RGBA{R: 200, G: 140, B: 255, A: 255}
			} else if pt.hue > 0.33 {
				col = color.RGBA{R: 72, G: 242, B: 168, A: 255}
			}
			r.drawGlowParticle(pix, stride, ix, iy, fz, col)
		}
	}
	stats.TorusMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	// 4. Shaded 3D milestone crystal gems from SQLite v_opengl_nodes
	light := Vec3{0.45, 0.55, 0.85}.Norm()
	light2 := Vec3{-0.65, -0.35, 0.45}.Norm()
	for _, n := range m.Nodes {
		sz := 1.85
		if n.Axis == "XYZ" {
			sz = 3.0
		}
		if n.ID == "z15_agx_gpu" {
			sz = 2.8 + 0.4*math.Sin(tSec*4.0)
		}
		orig := Vec3{n.X, n.Y, n.Z}
		viewDir := eye.Sub(orig).Norm()
		halfV := light.Add(viewDir).Norm()
		for _, tri := range r.octa {
			stats.TrisSubmitted++
			a := orig.Add(tri[0].Scale(sz))
			b := orig.Add(tri[1].Scale(sz))
			c := orig.Add(tri[2].Scale(sz))
			nm := b.Sub(a).Cross(c.Sub(a)).Norm()
			if nm.Dot(viewDir) < -0.1 {
				continue
			}
			stats.TrisDrawn++
			diff := math.Max(0, nm.Dot(light))*0.68 + math.Max(0, nm.Dot(light2))*0.20 + 0.28
			sp := math.Max(0, nm.Dot(halfV))
			sp = sp * sp * sp * sp * sp * sp * 0.55
			col := color.RGBA{
				R: clampByte(float64(n.Color.R)*diff + sp*255),
				G: clampByte(float64(n.Color.G)*diff + sp*255),
				B: clampByte(float64(n.Color.B)*diff + sp*255),
				A: 255,
			}
			r.drawTriFast3D(pix, stride, vp, a, b, c, col)
		}
		// Subtle highlight aura around the AGX milestone and XYZ apex
		if n.ID == "z15_agx_gpu" || n.Axis == "XYZ" {
			if sx, sy, szp, ok := projectPt(vp, orig, r.w, r.h); ok && szp >= 0 && szp <= 1 {
				r.drawGlowParticle(pix, stride, int(sx), int(sy), float32(szp), n.Color)
			}
		}
	}
	stats.NodesMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	// 5. Notch-safe glassmorphic HUD overlay & live AGX compute wave strip
	topY := hud.TopInset
	if topY < 0 {
		topY = 0
	}
	if topY > r.h/4 {
		topY = r.h / 4
	}
	stripH := 0
	if len(hud.AGXStrip) > 0 && hud.AGXStripRows > 0 {
		stripH = hud.AGXStripRows
		if topY+stripH > r.h {
			stripH = max(0, r.h-topY)
		}
		for y := 0; y < stripH; y++ {
			srcOff := y * r.w * 4
			if srcOff+r.w*4 > len(hud.AGXStrip) {
				break
			}
			copy(pix[(topY+y)*stride:(topY+y)*stride+r.w*4], hud.AGXStrip[srcOff:srcOff+r.w*4])
		}
	}

	if face != nil {
		bounds := image.Rect(0, 0, r.w, r.h)
		bannerY := topY + stripH
		bannerH := 56
		// Dark notch clearance header if TopInset > 0
		if topY > 0 {
			r.fillRectSolid(pix, stride, 0, 0, r.w, topY, color.RGBA{R: 6, G: 8, B: 14, A: 255})
		}
		// Translucent glass banner at top + 1px cyan accent rule
		r.fillRectAlpha(pix, stride, 0, bannerY, r.w, bannerH, color.RGBA{R: 10, G: 14, B: 24, A: 218})
		r.fillRectSolid(pix, stride, 0, bannerY+bannerH, r.w, 1, color.RGBA{R: 41, G: 199, B: 245, A: 255})
		r.fillRectAlpha(pix, stride, 0, r.h-30, r.w, 30, color.RGBA{R: 10, G: 14, B: 24, A: 224})

		title := fmt.Sprintf("GoDeep 3D Capability Graph (SQLite: %d nodes, %d edges)  |  Cam: %s  |  %.1f FPS",
			hud.NodeCount, hud.EdgeCount, hud.Preset, hud.FPS)
		face.String(pix, stride, bounds, 16, bannerY+8, title, font.Bold, color.RGBA{R: 238, G: 244, B: 255, A: 255})

		var gpuLine string
		gpuCol := color.RGBA{R: 68, G: 235, B: 158, A: 255}
		if hud.AGXActive {
			gpuLine = fmt.Sprintf("AGX G13S live wave strip: %.2f ms (stamp %#x)  |  3D: %s (Phong + AA)",
				hud.AGXElapsed, hud.AGXStamp, hud.Backend)
		} else {
			gpuLine = fmt.Sprintf("Renderer: %s (Per-pixel Phong + Wu AA)  |  Torus Showcase: %v", hud.Backend, hud.ShowTorus)
			gpuCol = color.RGBA{R: 58, G: 214, B: 255, A: 255}
		}
		face.String(pix, stride, bounds, 16, bannerY+32, gpuLine, font.Regular, gpuCol)

		footer := "Controls: [1-5] Cam  [WASD] Orbit  [+/-] Zoom  [Space] Orbit  [G] Torus  [I] Diag  [Q/^C] Quit"
		face.String(pix, stride, bounds, 16, r.h-22, footer, font.Regular, color.RGBA{R: 158, G: 170, B: 204, A: 255})

		if hud.Diag.ShowBar {
			r.drawDiagHUD(pix, stride, bounds, face, hud.Diag, bannerY+bannerH+8)
		}

		// Label the 3 axes + AGX GPU milestone
		labels := []struct {
			p   Vec3
			txt string
			col color.RGBA
		}{
			{Vec3{108, 0, 0}, "X: 100% MIME", color.RGBA{R: 58, G: 214, B: 255, A: 255}},
			{Vec3{0, 108, 0}, "Y: 100% Secure", color.RGBA{R: 186, G: 130, B: 255, A: 255}},
			{Vec3{0, 0, 108}, "Z: 100% Apple Silicon", color.RGBA{R: 68, G: 235, B: 158, A: 255}},
			{Vec3{0, 0, 86}, "AGX 16-Core GPU (86% NATIVE)", color.RGBA{R: 255, G: 205, B: 74, A: 255}},
		}
		minLabelY := bannerY + bannerH + 10
		maxLabelY := r.h - 38
		if hud.Diag.ShowBar {
			maxLabelY = r.h - 86
		}
		for _, lb := range labels {
			if sx, sy, sz, ok := projectPt(vp, lb.p, r.w, r.h); ok && sz >= 0 && sz <= 1 {
				lx := int(sx) + 8
				ly := int(sy) - 6
				if lx > 10 && lx < r.w-220 && ly > minLabelY && ly < maxLabelY {
					face.String(pix, stride, bounds, lx+1, ly+1, lb.txt, font.Bold, color.RGBA{R: 6, G: 8, B: 14, A: 255})
					face.String(pix, stride, bounds, lx, ly, lb.txt, font.Bold, lb.col)
				}
			}
		}
	}
	stats.HUDMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	stats.TotalMs = float64(time.Since(tFrame).Microseconds()) / 1000.0
	stats.PixelsWritten = r.pixWrites
	return stats
}

func (r *Renderer) drawDiagHUD(pix []byte, stride int, bounds image.Rectangle, face *font.Face, d FrameDiag, cardTopY int) {
	sx, sy := d.ScaleFactors()
	bName, bMs, bPct := d.DominantBottleneck()
	gpuPct := 0.0
	if d.FrameTotalMs > 0 {
		gpuPct = d.AGXClearMs / d.FrameTotalMs * 100.0
	}

	barH := 44
	barY := r.h - 30 - barH
	if barY < cardTopY {
		return
	}
	r.fillRectSolid(pix, stride, 0, barY, r.w, barH, color.RGBA{R: 14, G: 16, B: 28, A: 255})
	r.fillRectSolid(pix, stride, 0, barY, r.w, 1, color.RGBA{R: 52, G: 68, B: 102, A: 255})

	statusCol := color.RGBA{R: 68, G: 235, B: 158, A: 255}
	if d.FrameTotalMs > 50 {
		statusCol = color.RGBA{R: 255, G: 199, B: 64, A: 255}
	}
	if d.FrameTotalMs > 150 {
		statusCol = color.RGBA{R: 255, G: 108, B: 108, A: 255}
	}
	line1 := fmt.Sprintf("DIAG Frame %.1fms = AGX %.1fms (%.1f%%) | CPU-3D %.1fms | Blit %.1fms | Present %.1fms  [TOP: %s %.1fms %.0f%%]",
		d.FrameTotalMs, d.AGXClearMs, gpuPct, d.CPURasterMs, d.BlitScaleMs, d.PresentMs, bName, bMs, bPct)
	face.String(pix, stride, bounds, 16, barY+4, line1, font.Bold, statusCol)

	memNote := fmt.Sprintf("pix=%s", d.PixBacking)
	if d.PixReadMBps > 0 {
		memNote = fmt.Sprintf("pix %.0f MB/s", d.PixReadMBps)
		if d.HeapReadMBps > 0 {
			memNote += fmt.Sprintf(" (RAM %.0f MB/s)", d.HeapReadMBps)
		}
	}
	dmaNote := ""
	if d.DMATotalMB > 0 || d.DMALeakKBPerFrame > 0 {
		dmaNote = fmt.Sprintf(" | DMA +%.1fK/f (%.2fM)", d.DMALeakKBPerFrame, d.DMATotalMB)
	}
	line2 := fmt.Sprintf("PIPE: %dx%d->%dx%d (%.2fx, Phong+WuAA+Glow) | %s%s",
		d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, memNote, dmaNote)
	face.String(pix, stride, bounds, 16, barY+24, line2, font.Regular, color.RGBA{R: 205, G: 216, B: 242, A: 255})

	if !d.Verbose {
		return
	}

	cardX, cardY, cardW, cardH := 16, cardTopY, min(r.w-32, 720), 178
	if cardY+cardH >= barY {
		return
	}
	r.fillRectSolid(pix, stride, cardX, cardY, cardW, cardH, color.RGBA{R: 14, G: 18, B: 32, A: 255})
	r.fillRectSolid(pix, stride, cardX, cardY, cardW, 1, color.RGBA{R: 58, G: 214, B: 255, A: 255})
	lines := []struct {
		txt string
		col color.RGBA
	}{
		{"LIVE PIPELINE DIAGNOSTICS ([I] to hide):", color.RGBA{R: 255, G: 205, B: 74, A: 255}},
		{fmt.Sprintf("1. AGX GPU role: ShaderSeq32 wave strip (%.2f ms); Stage 5 3D tiler unbuilt -> 3D on CPU", d.AGXClearMs), color.RGBA{R: 238, G: 244, B: 255, A: 255}},
		{fmt.Sprintf("2. CPU-3D sub-phases: bg+z %.1f | wireAA %.1f | phongTorus %.1f | nodes %.1f | hud %.1f ms (%d tris, %d px)",
			d.LastRender.ClearZMs, d.LastRender.WireframeMs, d.LastRender.TorusMs, d.LastRender.NodesMs, d.LastRender.HUDMs,
			d.LastRender.TrisDrawn, d.LastRender.PixelsWritten), color.RGBA{R: 185, G: 218, B: 255, A: 255}},
		{fmt.Sprintf("3. Blit: %.1f ms (%dx%d -> %dx%d, %.2fx scale, pix=%s)",
			d.BlitScaleMs, d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, d.PixBacking), color.RGBA{R: 68, G: 235, B: 158, A: 255}},
		{fmt.Sprintf("4. Present (%s): %.1f ms (%.1f MB panel upload); Notch clip: %v %v",
			d.DisplayName, d.PresentMs, float64(d.PanelW*d.PanelH*4)/(1024*1024), d.NotchClipHUD, d.NotchRect), color.RGBA{R: 185, G: 218, B: 255, A: 255}},
		{"5. Visuals: Retina HiDPI + Per-pixel Phong iridescence + Wu AA lines + radial glow particles", color.RGBA{R: 255, G: 205, B: 74, A: 255}},
		{fmt.Sprintf("6. AGX DMA: %.2f MiB total (%d VM objs), growth +%.1f KiB/frame (reusable scratch slots)",
			d.DMATotalMB, d.VMObjs, d.DMALeakKBPerFrame), color.RGBA{R: 185, G: 242, B: 195, A: 255}},
	}
	for i, ln := range lines {
		face.String(pix, stride, bounds, cardX+12, cardY+8+i*23, ln.txt, font.Regular, ln.col)
	}
}

type rot3 struct {
	m00, m01, m02 float64
	m10, m11, m12 float64
	m20, m21, m22 float64
}

func makeRotXYZ(rx, ry, rz float64) rot3 {
	cx, sx := math.Cos(rx), math.Sin(rx)
	cy, sy := math.Cos(ry), math.Sin(ry)
	cz, sz := math.Cos(rz), math.Sin(rz)
	// Combine Rz * Ry * Rx once per frame instead of 6 trig calls per vertex.
	return rot3{
		m00: cz * cy,
		m01: cz*sy*sx - sz*cx,
		m02: cz*sy*cx + sz*sx,
		m10: sz * cy,
		m11: sz*sy*sx + cz*cx,
		m12: sz*sy*cx - cz*sx,
		m20: -sy,
		m21: cy * sx,
		m22: cy * cx,
	}
}

func (m rot3) apply(v Vec3) Vec3 {
	return Vec3{
		X: m.m00*v.X + m.m01*v.Y + m.m02*v.Z,
		Y: m.m10*v.X + m.m11*v.Y + m.m12*v.Z,
		Z: m.m20*v.X + m.m21*v.Y + m.m22*v.Z,
	}
}

func (m rot3) applyf(v Vec3) vec3f {
	return vec3f{
		x: float32(m.m00*v.X + m.m01*v.Y + m.m02*v.Z),
		y: float32(m.m10*v.X + m.m11*v.Y + m.m12*v.Z),
		z: float32(m.m20*v.X + m.m21*v.Y + m.m22*v.Z),
	}
}

func projectPt(vp mat4, p Vec3, w, h int) (sx, sy, sz float64, ok bool) {
	cx := vp[0]*p.X + vp[4]*p.Y + vp[8]*p.Z + vp[12]
	cy := vp[1]*p.X + vp[5]*p.Y + vp[9]*p.Z + vp[13]
	cz := vp[2]*p.X + vp[6]*p.Y + vp[10]*p.Z + vp[14]
	cw := vp[3]*p.X + vp[7]*p.Y + vp[11]*p.Z + vp[15]
	if cw <= 0.05 {
		return 0, 0, 0, false
	}
	invW := 1.0 / cw
	nx, ny, nz := cx*invW, cy*invW, cz*invW
	sx = (nx*0.5 + 0.5) * float64(w)
	sy = (0.5 - ny*0.5) * float64(h)
	sz = nz*0.5 + 0.5
	return sx, sy, sz, true
}

func (r *Renderer) blendPixelZ(pix []byte, stride, x, y int, z float32, c color.RGBA, alpha int) {
	if x < 0 || y < 0 || x >= r.w || y >= r.h || alpha <= 0 {
		return
	}
	idx := y*r.w + x
	if z >= r.zbuf[idx] {
		return
	}
	if alpha >= 250 {
		r.zbuf[idx] = z
		r.pixWrites++
		off := y*stride + x*4
		pix[off+0] = c.B
		pix[off+1] = c.G
		pix[off+2] = c.R
		pix[off+3] = 0xff
		return
	}
	if alpha >= 160 {
		r.zbuf[idx] = z
	}
	r.pixWrites++
	inv := 255 - alpha
	off := y*stride + x*4
	pix[off+0] = byte((int(c.B)*alpha + int(pix[off+0])*inv) >> 8)
	pix[off+1] = byte((int(c.G)*alpha + int(pix[off+1])*inv) >> 8)
	pix[off+2] = byte((int(c.R)*alpha + int(pix[off+2])*inv) >> 8)
	pix[off+3] = 0xff
}

// drawGlowParticle draws a soft 3×3 additive-blended radial glow sprite.
func (r *Renderer) drawGlowParticle(pix []byte, stride, cx, cy int, z float32, c color.RGBA) {
	// Bright core (tinted slightly toward white for luminous sparkle).
	coreR := min(255, int(c.R)+80)
	coreG := min(255, int(c.G)+80)
	coreB := min(255, int(c.B)+80)
	addPix := func(x, y, gain int) {
		if x < 0 || y < 0 || x >= r.w || y >= r.h {
			return
		}
		if z > r.zbuf[y*r.w+x] {
			return
		}
		off := y*stride + x*4
		b := int(pix[off+0]) + (int(c.B)*gain)>>8
		g := int(pix[off+1]) + (int(c.G)*gain)>>8
		rr := int(pix[off+2]) + (int(c.R)*gain)>>8
		if b > 255 {
			b = 255
		}
		if g > 255 {
			g = 255
		}
		if rr > 255 {
			rr = 255
		}
		pix[off+0] = byte(b)
		pix[off+1] = byte(g)
		pix[off+2] = byte(rr)
		pix[off+3] = 0xff
		r.pixWrites++
	}
	// Core pixel
	if cx >= 0 && cy >= 0 && cx < r.w && cy < r.h && z <= r.zbuf[cy*r.w+cx] {
		off := cy*stride + cx*4
		pix[off+0] = byte(coreB)
		pix[off+1] = byte(coreG)
		pix[off+2] = byte(coreR)
		pix[off+3] = 0xff
		r.pixWrites++
	}
	// Soft cross + diagonal halo
	addPix(cx-1, cy, 128)
	addPix(cx+1, cy, 128)
	addPix(cx, cy-1, 128)
	addPix(cx, cy+1, 128)
	addPix(cx-1, cy-1, 56)
	addPix(cx+1, cy-1, 56)
	addPix(cx-1, cy+1, 56)
	addPix(cx+1, cy+1, 56)
}

func (r *Renderer) fillRectSolid(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA) {
	x1 := min(r.w, x0+rw)
	y1 := min(r.h, y0+rh)
	x0 = max(0, x0)
	y0 = max(0, y0)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	px := uint32(c.B) | uint32(c.G)<<8 | uint32(c.R)<<16 | 0xff000000
	for y := y0; y < y1; y++ {
		base := y * stride
		for x := x0; x < x1; x++ {
			binary.LittleEndian.PutUint32(pix[base+x*4:], px)
		}
	}
}

func (r *Renderer) fillRectAlpha(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA) {
	a := int(c.A)
	inv := 255 - a
	cB := int(c.B) * a
	cG := int(c.G) * a
	cR := int(c.R) * a
	x1 := min(r.w, x0+rw)
	y1 := min(r.h, y0+rh)
	x0 = max(0, x0)
	y0 = max(0, y0)
	for y := y0; y < y1; y++ {
		base := y * stride
		for x := x0; x < x1; x++ {
			off := base + x*4
			pix[off+0] = byte((cB + int(pix[off+0])*inv) >> 8)
			pix[off+1] = byte((cG + int(pix[off+1])*inv) >> 8)
			pix[off+2] = byte((cR + int(pix[off+2])*inv) >> 8)
			pix[off+3] = 0xff
		}
	}
}

// drawLineAA3D renders an anti-aliased Xiaolin Wu 3D line with Z-testing and
// smooth sub-pixel coverage blending (eliminating 1980s jagged stair-steps).
func (r *Renderer) drawLineAA3D(pix []byte, stride int, vp mat4, a, b Vec3, c color.RGBA) {
	x0, y0, z0, ok0 := projectPt(vp, a, r.w, r.h)
	x1, y1, z1, ok1 := projectPt(vp, b, r.w, r.h)
	if !ok0 || !ok1 {
		return
	}
	// Quick screen reject
	if (x0 < -2 && x1 < -2) || (x0 > float64(r.w+1) && x1 > float64(r.w+1)) ||
		(y0 < -2 && y1 < -2) || (y0 > float64(r.h+1) && y1 > float64(r.h+1)) {
		return
	}
	baseAlpha := int(c.A)
	if baseAlpha == 0 {
		baseAlpha = 255
	}
	steep := math.Abs(y1-y0) > math.Abs(x1-x0)
	if steep {
		x0, y0 = y0, x0
		x1, y1 = y1, x1
	}
	if x0 > x1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		z0, z1 = z1, z0
	}
	dx := x1 - x0
	if dx < 1e-4 {
		if z0 >= 0 && z0 <= 1 {
			if steep {
				r.blendPixelZ(pix, stride, int(y0), int(x0), float32(z0), c, baseAlpha)
			} else {
				r.blendPixelZ(pix, stride, int(x0), int(y0), float32(z0), c, baseAlpha)
			}
		}
		return
	}
	gradY := (y1 - y0) / dx
	gradZ := (z1 - z0) / dx
	ix0 := int(math.Floor(x0 + 0.5))
	ix1 := int(math.Floor(x1 + 0.5))
	maxCoord := r.w - 1
	if steep {
		maxCoord = r.h - 1
	}
	if ix0 < 0 {
		y0 += gradY * float64(-ix0)
		z0 += gradZ * float64(-ix0)
		ix0 = 0
	}
	if ix1 > maxCoord {
		ix1 = maxCoord
	}
	interY := y0 + gradY*(float64(ix0)-x0)
	interZ := z0 + gradZ*(float64(ix0)-x0)
	for x := ix0; x <= ix1; x++ {
		if interZ >= 0 && interZ <= 1 {
			iy := int(math.Floor(interY))
			frac := interY - float64(iy)
			a0 := int((1.0 - frac) * float64(baseAlpha))
			a1 := int(frac * float64(baseAlpha))
			fz := float32(interZ)
			if steep {
				r.blendPixelZ(pix, stride, iy, x, fz, c, a0)
				r.blendPixelZ(pix, stride, iy+1, x, fz, c, a1)
			} else {
				r.blendPixelZ(pix, stride, x, iy, fz, c, a0)
				r.blendPixelZ(pix, stride, x, iy+1, fz, c, a1)
			}
		}
		interY += gradY
		interZ += gradZ
	}
}

// drawTriFast3D rasterizes a flat-shaded triangle using incremental float32
// edge functions (zero per-pixel divisions) and 32-bit pixel stores.
func (r *Renderer) drawTriFast3D(pix []byte, stride int, vp mat4, a, b, c Vec3, col color.RGBA) {
	x0, y0, z0, ok0 := projectPt(vp, a, r.w, r.h)
	x1, y1, z1, ok1 := projectPt(vp, b, r.w, r.h)
	x2, y2, z2, ok2 := projectPt(vp, c, r.w, r.h)
	if !ok0 || !ok1 || !ok2 {
		return
	}
	minX := max(0, int(math.Floor(math.Min(x0, math.Min(x1, x2)))))
	maxX := min(r.w-1, int(math.Ceil(math.Max(x0, math.Max(x1, x2)))))
	minY := max(0, int(math.Floor(math.Min(y0, math.Min(y1, y2)))))
	maxY := min(r.h-1, int(math.Ceil(math.Max(y0, math.Max(y1, y2)))))
	if minX > maxX || minY > maxY {
		return
	}
	area := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
	if math.Abs(area) < 1e-4 {
		return
	}
	invArea := float32(1.0 / area)
	fx0, fy0, fz0 := float32(x0), float32(y0), float32(z0)
	fx1, fy1, fz1 := float32(x1), float32(y1), float32(z1)
	fx2, fy2, fz2 := float32(x2), float32(y2), float32(z2)

	// Edge increments for w0 = edge(v1,v2,p)*invArea, w1 = edge(v2,v0,p)*invArea
	dw0x := (fy1 - fy2) * invArea
	dw0y := (fx2 - fx1) * invArea
	dw1x := (fy2 - fy0) * invArea
	dw1y := (fx0 - fx2) * invArea

	px0 := float32(minX) + 0.5
	py0 := float32(minY) + 0.5
	w0Row := ((fx1-px0)*(fy2-py0) - (fy1-py0)*(fx2-px0)) * invArea
	w1Row := ((fx2-px0)*(fy0-py0) - (fy2-py0)*(fx0-px0)) * invArea

	dz0 := fz0 - fz2
	dz1 := fz1 - fz2
	packed := uint32(col.B) | uint32(col.G)<<8 | uint32(col.R)<<16 | 0xff000000

	for y := minY; y <= maxY; y++ {
		w0, w1 := w0Row, w1Row
		zOff := y * r.w
		pOff := y * stride
		for x := minX; x <= maxX; x++ {
			w2 := 1.0 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				z := fz2 + w0*dz0 + w1*dz1
				if z >= 0 && z <= 1 && z < r.zbuf[zOff+x] {
					r.zbuf[zOff+x] = z
					binary.LittleEndian.PutUint32(pix[pOff+x*4:], packed)
					r.pixWrites++
				}
			}
			w0 += dw0x
			w1 += dw1x
		}
		w0Row += dw0y
		w1Row += dw1y
	}
}

// drawTriPhong3D rasterizes a smooth per-pixel Phong + iridescent Fresnel
// triangle using incremental barycentric stepping and interpolated vertex normals.
func (r *Renderer) drawTriPhong3D(
	pix []byte, stride int, vp mat4,
	a, b, c Vec3,
	na, nb, nc vec3f,
	ua, ub, uc float32,
	l1, l2, vDir, h1, h2 vec3f,
	tPhase float32,
) {
	x0, y0, z0, ok0 := projectPt(vp, a, r.w, r.h)
	x1, y1, z1, ok1 := projectPt(vp, b, r.w, r.h)
	x2, y2, z2, ok2 := projectPt(vp, c, r.w, r.h)
	if !ok0 || !ok1 || !ok2 {
		return
	}
	minX := max(0, int(math.Floor(math.Min(x0, math.Min(x1, x2)))))
	maxX := min(r.w-1, int(math.Ceil(math.Max(x0, math.Max(x1, x2)))))
	minY := max(0, int(math.Floor(math.Min(y0, math.Min(y1, y2)))))
	maxY := min(r.h-1, int(math.Ceil(math.Max(y0, math.Max(y1, y2)))))
	if minX > maxX || minY > maxY {
		return
	}
	area := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
	if math.Abs(area) < 1e-4 {
		return
	}
	invArea := float32(1.0 / area)
	fx0, fy0, fz0 := float32(x0), float32(y0), float32(z0)
	fx1, fy1, fz1 := float32(x1), float32(y1), float32(z1)
	fx2, fy2, fz2 := float32(x2), float32(y2), float32(z2)

	dw0x := (fy1 - fy2) * invArea
	dw0y := (fx2 - fx1) * invArea
	dw1x := (fy2 - fy0) * invArea
	dw1y := (fx0 - fx2) * invArea

	px0 := float32(minX) + 0.5
	py0 := float32(minY) + 0.5
	w0Row := ((fx1-px0)*(fy2-py0) - (fy1-py0)*(fx2-px0)) * invArea
	w1Row := ((fx2-px0)*(fy0-py0) - (fy2-py0)*(fx0-px0)) * invArea

	dz0, dz1 := fz0-fz2, fz1-fz2
	du0, du1 := ua-uc, ub-uc
	dnx0, dnx1 := na.x-nc.x, nb.x-nc.x
	dny0, dny1 := na.y-nc.y, nb.y-nc.y
	dnz0, dnz1 := na.z-nc.z, nb.z-nc.z

	// Deep metallic iridescent palette (cobalt -> cyan/emerald -> violet) so
	// lit curves, shadows, Fresnel rims, and specular highlights pop in 3D.
	uMid := (ua + ub + uc) * (1.0 / 3.0)
	ph := float64(uMid)*math.Pi*2 + float64(tPhase)
	s1 := float32(0.5 + 0.5*math.Sin(ph))
	s2 := float32(0.5 + 0.5*math.Cos(ph*2.0-float64(tPhase)*0.7))
	baseR := 0.06 + 0.14*s1 + 0.42*s2
	baseG := 0.24 + 0.52*s1 + 0.08*(1-s2)
	baseB := 0.62 + 0.28*(1-s1) + 0.10*s2
	_ = du0
	_ = du1

	for y := minY; y <= maxY; y++ {
		w0, w1 := w0Row, w1Row
		zOff := y * r.w
		pOff := y * stride
		for x := minX; x <= maxX; x++ {
			w2 := 1.0 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				z := fz2 + w0*dz0 + w1*dz1
				if z >= 0 && z <= 1 && z < r.zbuf[zOff+x] {
					r.zbuf[zOff+x] = z
					nx := nc.x + w0*dnx0 + w1*dnx1
					ny := nc.y + w0*dny0 + w1*dny1
					nz := nc.z + w0*dnz0 + w1*dnz1
					invL := float32(1.0 / math.Sqrt(float64(nx*nx+ny*ny+nz*nz)+1e-10))
					nx *= invL
					ny *= invL
					nz *= invL

					d1 := nx*l1.x + ny*l1.y + nz*l1.z
					if d1 < 0 {
						d1 = 0
					}
					d2 := nx*l2.x + ny*l2.y + nz*l2.z
					if d2 < 0 {
						d2 = 0
					}
					ndv := nx*vDir.x + ny*vDir.y + nz*vDir.z
					if ndv < 0 {
						ndv = 0
					}
					// Crisp Blinn-Phong key specular (pow32) + cool secondary sheen (pow16)
					nh1 := nx*h1.x + ny*h1.y + nz*h1.z
					var spec1 float32
					if nh1 > 0 {
						p2 := nh1 * nh1
						p4 := p2 * p2
						p8 := p4 * p4
						p16 := p8 * p8
						spec1 = p16 * p16 * 1.15
					}
					nh2 := nx*h2.x + ny*h2.y + nz*h2.z
					var spec2 float32
					if nh2 > 0 {
						p2 := nh2 * nh2
						p4 := p2 * p2
						p8 := p4 * p4
						spec2 = p8 * p8 * 0.40
					}
					// Tight silhouette Fresnel rim glow (1 - ndv)^3.5 -> (1-ndv)^4
					om := 1.0 - ndv
					om2 := om * om
					fres := om2 * om2 * 0.72

					shade := 0.10 + 0.78*d1 + 0.24*d2
					rr := (baseR*shade + spec1*0.95 + spec2*0.35 + fres*0.28) * 255
					gg := (baseG*shade + spec1*0.98 + spec2*0.85 + fres*0.88) * 255
					bb := (baseB*shade + spec1*1.00 + spec2*1.00 + fres*1.00) * 255
					px := uint32(clampByte32(bb)) | uint32(clampByte32(gg))<<8 | uint32(clampByte32(rr))<<16 | 0xff000000
					binary.LittleEndian.PutUint32(pix[pOff+x*4:], px)
					r.pixWrites++
				}
			}
			w0 += dw0x
			w1 += dw1x
		}
		w0Row += dw0y
		w1Row += dw1y
	}
}

// BlitToSurface copies a BGRA8 render buffer onto dst with zero inner-loop
// divisions and a fast 64-bit integer 2× Retina path (e.g. 1728×1117 -> 3456×2234).
func BlitToSurface(dst gpu.Surface, src []byte, srcW, srcH, srcStride int) {
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	dpix := dst.Pix()
	dstride := dst.Stride()
	if dw == srcW && dh == srcH {
		for y := 0; y < dh; y++ {
			copy(dpix[y*dstride:y*dstride+dw*4], src[y*srcStride:y*srcStride+srcW*4])
		}
		return
	}
	// Exact 2× integer Retina upscale: write 2 horizontal pixels per uint64 store
	// and duplicate each scanline with SIMD copy().
	if dw == srcW*2 && dh == srcH*2 {
		rowBytes := dw * 4
		for sy := 0; sy < srcH; sy++ {
			srow := src[sy*srcStride : sy*srcStride+srcW*4]
			d0 := dpix[(sy*2)*dstride : (sy*2)*dstride+rowBytes]
			for sx := 0; sx < srcW; sx++ {
				p := uint64(binary.LittleEndian.Uint32(srow[sx*4:])) | 0xff000000
				binary.LittleEndian.PutUint64(d0[sx*8:], p|(p<<32))
			}
			d1 := dpix[(sy*2+1)*dstride : (sy*2+1)*dstride+rowBytes]
			copy(d1, d0)
		}
		return
	}
	// General arbitrary scale: precompute source X byte offsets once (no division in inner loop).
	xOff := make([]int, dw)
	for x := 0; x < dw; x++ {
		xOff[x] = ((x * srcW) / dw) * 4
	}
	prevSY := -1
	rowBytes := dw * 4
	for y := 0; y < dh; y++ {
		sy := (y * srcH) / dh
		drow := dpix[y*dstride : y*dstride+rowBytes]
		if sy == prevSY {
			copy(drow, dpix[(y-1)*dstride:(y-1)*dstride+rowBytes])
			continue
		}
		prevSY = sy
		srow := src[sy*srcStride:]
		for x, si := range xOff {
			p := binary.LittleEndian.Uint32(srow[si:]) | 0xff000000
			binary.LittleEndian.PutUint32(drow[x*4:], p)
		}
	}
}

func clampByte32(v float32) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}
