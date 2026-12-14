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

// fastInvSqrt32 computes 1/sqrt(x) in float32 using one Newton-Raphson step.
// For nearly-unit interpolated normals (x in [0.5, 1.5]), relative error is
// < 0.0017 (< 0.4/255 in 8-bit RGB), avoiding float64 FSQRTD/FDIVD stalls.
func fastInvSqrt32(x float32) float32 {
	xhalf := 0.5 * x
	i := math.Float32bits(x)
	i = 0x5f375a86 - (i >> 1)
	y := math.Float32frombits(i)
	return y * (1.5 - xhalf*y*y)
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

const maxRenderStrips = 32

type screenLine struct {
	steep     bool
	ix0, ix1  int
	yStart    float32
	zStart    float32
	gradY     float32
	gradZ     float32
	r, g, b   int
	baseAlpha int
}

type screenPhongTri struct {
	minX, maxX int
	minY, maxY int
	w0Row      float32
	w1Row      float32
	dw0x, dw0y float32
	dw1x, dw1y float32
	zRow       float32
	dzdx, dzdy float32
	nxRow      float32
	dnxx, dnxy float32
	nyRow      float32
	dnyx, dnyy float32
	nzRow      float32
	dnzx, dnzy float32
	baseR      float32
	baseG      float32
	baseB      float32
}

type screenFlatTri struct {
	minX, maxX int
	minY, maxY int
	w0Row      float32
	w1Row      float32
	dw0x, dw0y float32
	dw1x, dw1y float32
	zRow       float32
	dzdx, dzdy float32
	packed     uint32
}

type screenGlow struct {
	cx, cy  int
	z       float32
	r, g, b int
}

// Renderer holds reusable Z-buffer, precomputed atmospheric background,
// smooth-shaded 3D showcase geometry, and per-strip tile bins so all CPU cores
// rasterize disjoint horizontal strips in L2 cache with zero per-frame heap
// allocations.
type Renderer struct {
	w, h      int
	zbuf      []float32
	zClear    []float32 // prefilled 1e9 slice for single-copy Z-buffer reset
	bgBuf     []byte    // precomputed deep Tokyo Night radial-gradient background
	octa      [][3]Vec3
	knot      []knotTri
	parts     []particleSeed
	pixWrites int

	// Strip binning layout (disjoint horizontal bands [stripY0[s], stripY1[s])).
	numStrips int
	stripY0   [maxRenderStrips]int
	stripY1   [maxRenderStrips]int

	// Reusable per-frame projected primitive lists and strip bins.
	lines     []screenLine
	phongTris []screenPhongTri
	flatTris  []screenFlatTri
	glows     []screenGlow
	lineBins  [maxRenderStrips][]uint32
	phongBins [maxRenderStrips][]uint32
	flatBins  [maxRenderStrips][]uint32
	glowBins  [maxRenderStrips][]uint32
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
	ns := min(maxRenderStrips, max(1, h))
	r := &Renderer{
		w:         w,
		h:         h,
		zbuf:      make([]float32, n),
		zClear:    make([]float32, n),
		bgBuf:     make([]byte, n*4),
		numStrips: ns,
		lines:     make([]screenLine, 0, 512),
		phongTris: make([]screenPhongTri, 0, 2048),
		flatTris:  make([]screenFlatTri, 0, 512),
		glows:     make([]screenGlow, 0, 700),
	}
	for s := 0; s < ns; s++ {
		r.stripY0[s] = s * h / ns
		r.stripY1[s] = (s + 1) * h / ns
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

func (r *Renderer) stripRange(yMin, yMax int) (int, int) {
	if yMin < 0 {
		yMin = 0
	}
	if yMax >= r.h {
		yMax = r.h - 1
	}
	if yMin > yMax {
		return 1, 0
	}
	ns := r.numStrips
	s0 := (yMin * ns) / r.h
	for s0 > 0 && yMin < r.stripY0[s0] {
		s0--
	}
	for s0+1 < ns && yMin >= r.stripY1[s0] {
		s0++
	}
	s1 := (yMax * ns) / r.h
	for s1 > s0 && yMax < r.stripY0[s1] {
		s1--
	}
	for s1+1 < ns && yMax >= r.stripY1[s1] {
		s1++
	}
	return s0, s1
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
// anti-aliased 3D lines, glowing particles, and notch-safe HUD across all CPU
// cores via L2-cache-hot binned horizontal strips, returning exact
// per-sub-phase timings and primitive counts.
func (r *Renderer) RenderFrameWithStats(pix []byte, stride int, m *Model, cam Camera, tSec float64, hud HUD, face *font.Face, clearBg bool) RenderStats {
	var stats RenderStats
	if len(pix) < r.h*stride {
		return stats
	}
	tFrame := time.Now()

	// Reset reusable per-frame primitive buffers and strip bins (zero allocs).
	r.lines = r.lines[:0]
	r.phongTris = r.phongTris[:0]
	r.flatTris = r.flatTris[:0]
	r.glows = r.glows[:0]
	for s := 0; s < r.numStrips; s++ {
		r.lineBins[s] = r.lineBins[s][:0]
		r.phongBins[s] = r.phongBins[s][:0]
		r.flatBins[s] = r.flatBins[s][:0]
		r.glowBins[s] = r.glowBins[s][:0]
	}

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

	// --- Stage A: Project, cull, and bin all 3D primitives into 32 horizontal strips ---
	// 1. Floor grid (Z=0), outer cube, XYZ axes, verified frontier box, Bézier edges.
	gridCol := color.RGBA{R: 54, G: 72, B: 112, A: 185}
	cubeCol := color.RGBA{R: 78, G: 98, B: 146, A: 205}
	for i := 0; i <= 100; i += 20 {
		fi := float64(i)
		r.binLineAA3D(vp, Vec3{fi, 0, 0}, Vec3{fi, 100, 0}, gridCol)
		r.binLineAA3D(vp, Vec3{0, fi, 0}, Vec3{100, fi, 0}, gridCol)
	}
	cube := [][2]Vec3{
		{{0, 0, 100}, {100, 0, 100}}, {{100, 0, 100}, {100, 100, 100}},
		{{100, 100, 100}, {0, 100, 100}}, {{0, 100, 100}, {0, 0, 100}},
		{{100, 0, 0}, {100, 0, 100}}, {{100, 100, 0}, {100, 100, 100}},
		{{0, 100, 0}, {0, 100, 100}},
	}
	for _, seg := range cube {
		r.binLineAA3D(vp, seg[0], seg[1], cubeCol)
	}
	r.binLineAA3D(vp, Vec3{0, 0, 0}, Vec3{106, 0, 0}, color.RGBA{R: 48, G: 208, B: 255, A: 255})
	r.binLineAA3D(vp, Vec3{0, 0, 0}, Vec3{0, 106, 0}, color.RGBA{R: 186, G: 130, B: 255, A: 255})
	r.binLineAA3D(vp, Vec3{0, 0, 0}, Vec3{0, 0, 106}, color.RGBA{R: 68, G: 235, B: 158, A: 255})
	r.binLineAA3D(vp, Vec3{0, -14, 0}, Vec3{100, -14, 0}, color.RGBA{R: 250, G: 92, B: 108, A: 240})

	if m.FrontierX > 0 && m.FrontierY > 0 && m.FrontierZ > 0 {
		fx, fy, fz := m.FrontierX, m.FrontierY, m.FrontierZ
		fc := color.RGBA{R: 64, G: 228, B: 152, A: 230}
		fbox := [][2]Vec3{
			{{0, 0, 0}, {fx, 0, 0}}, {{fx, 0, 0}, {fx, fy, 0}}, {{fx, fy, 0}, {0, fy, 0}}, {{0, fy, 0}, {0, 0, 0}},
			{{0, 0, fz}, {fx, 0, fz}}, {{fx, 0, fz}, {fx, fy, fz}}, {{fx, fy, fz}, {0, fy, fz}}, {{0, fy, fz}, {0, 0, fz}},
			{{0, 0, 0}, {0, 0, fz}}, {{fx, 0, 0}, {fx, 0, fz}}, {{fx, fy, 0}, {fx, fy, fz}}, {{0, fy, 0}, {0, fy, fz}},
		}
		for _, seg := range fbox {
			r.binLineAA3D(vp, seg[0], seg[1], fc)
		}
	}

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
			r.binLineAA3D(vp, prev, cur, c)
			stats.LinesDrawn++
			prev = cur
		}
	}
	stats.LinesDrawn += 12 + len(cube) + 4
	if m.FrontierX > 0 && m.FrontierY > 0 && m.FrontierZ > 0 {
		stats.LinesDrawn += 12
	}

	// 2. Per-Pixel Phong + Iridescent Fresnel 3D Torus-Knot + 640 soft-glow particles.
	l1 := vec3f{0.55, 0.45, 0.85}.norm()
	l2 := vec3f{-0.75, 0.65, 0.25}.norm()
	var vDir, h1, h2 vec3f
	if hud.ShowTorus {
		center := Vec3{
			X: math.Max(32, m.FrontierX*0.52),
			Y: math.Max(32, m.FrontierY*0.52),
			Z: math.Max(36, m.FrontierZ*0.58),
		}
		rx, ry, rz := tSec*0.65, tSec*0.42, tSec*0.52
		rot := makeRotXYZ(rx, ry, rz)
		viewCenter := eye.Sub(center).Norm()
		vDir = vec3f{float32(viewCenter.X), float32(viewCenter.Y), float32(viewCenter.Z)}
		h1 = vec3f{l1.x + vDir.x, l1.y + vDir.y, l1.z + vDir.z}.norm()
		h2 = vec3f{l2.x + vDir.x, l2.y + vDir.y, l2.z + vDir.z}.norm()
		tPhase32 := float32(tSec * 0.85)

		for i := range r.knot {
			tri := &r.knot[i]
			stats.TrisSubmitted++
			a := rot.apply(tri.a).Add(center)
			b := rot.apply(tri.b).Add(center)
			c := rot.apply(tri.c).Add(center)
			fn := b.Sub(a).Cross(c.Sub(a))
			if fn.Dot(eye.Sub(a)) < -0.05 {
				continue
			}
			stats.TrisDrawn++
			na := rot.applyf(tri.na)
			nb := rot.applyf(tri.nb)
			nc := rot.applyf(tri.nc)
			r.binTriPhong3D(vp, a, b, c, na, nb, nc, tri.ua, tri.ub, tri.uc, tPhase32)
		}

		for i := range r.parts {
			pt := &r.parts[i]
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
			col := color.RGBA{R: 58, G: 218, B: 255, A: 255}
			if pt.hue > 0.66 {
				col = color.RGBA{R: 200, G: 140, B: 255, A: 255}
			} else if pt.hue > 0.33 {
				col = color.RGBA{R: 72, G: 242, B: 168, A: 255}
			}
			r.binGlowParticle(ix, iy, float32(sz), col)
		}
	}

	// 3. Shaded 3D milestone crystal gems from SQLite v_opengl_nodes.
	light := Vec3{0.45, 0.55, 0.85}.Norm()
	light2 := Vec3{-0.65, -0.35, 0.45}.Norm()
	for i := range m.Nodes {
		n := &m.Nodes[i]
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
			r.binTriFast3D(vp, a, b, c, col)
		}
		if n.ID == "z15_agx_gpu" || n.Axis == "XYZ" {
			if sx, sy, szp, ok := projectPt(vp, orig, r.w, r.h); ok && szp >= 0 && szp <= 1 {
				r.binGlowParticle(int(sx), int(sy), float32(szp), n.Color)
			}
		}
	}

	// Precompute HUD vertical geometry so Stage B strip workers can composite
	// HUD background rectangles and the live AGX strip while rows stay hot in L2.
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
	}
	bannerY := topY + stripH
	const bannerH = 56
	const diagBarH = 44
	diagBarY := r.h - 30 - diagBarH
	diagCardTopY := bannerY + bannerH + 8
	diagCardW := min(r.w-32, 720)
	const diagCardH = 178

	// --- Stage B: Single-pass L2-cache-hot parallel strip rasterization ---
	// Each worker claims disjoint horizontal strips via atomic counter and runs:
	// Clear+Z -> Wu AA lines -> Phong Torus -> Milestone Gems -> Glow Particles
	// completely in L2 cache with zero locks and zero cross-strip races.
	type workerStats struct {
		nsClear, nsWire, nsTorus, nsNodes int64
		writes                            int
		_                                 [24]byte // pad to 64-byte cache line
	}
	var wstats [maxPoolWorkers]workerStats
	globalPool.run(r.numStrips, func(wid, s int) {
		sy0, sy1 := r.stripY0[s], r.stripY1[s]
		ws := &wstats[wid]
		localWrites := 0

		t0 := time.Now()
		if clearBg {
			if stride == r.w*4 {
				copy(pix[sy0*stride:sy1*stride], r.bgBuf[sy0*stride:sy1*stride])
			} else {
				rowB := r.w * 4
				for y := sy0; y < sy1; y++ {
					copy(pix[y*stride:y*stride+rowB], r.bgBuf[y*rowB:(y+1)*rowB])
				}
			}
		}
		copy(r.zbuf[sy0*r.w:sy1*r.w], r.zClear[sy0*r.w:sy1*r.w])
		t1 := time.Now()

		for _, idx := range r.lineBins[s] {
			localWrites += r.rasterLineStrip(pix, stride, &r.lines[idx], sy0, sy1)
		}
		t2 := time.Now()

		for _, idx := range r.phongBins[s] {
			localWrites += r.rasterPhongStrip(pix, stride, &r.phongTris[idx], sy0, sy1, l1, l2, vDir, h1, h2)
		}
		t3 := time.Now()

		for _, idx := range r.flatBins[s] {
			localWrites += r.rasterFlatStrip(pix, stride, &r.flatTris[idx], sy0, sy1)
		}
		for _, idx := range r.glowBins[s] {
			localWrites += r.rasterGlowStrip(pix, stride, &r.glows[idx], sy0, sy1)
		}
		t4 := time.Now()

		// Composite strip-clipped HUD background bands & live AGX strip while
		// this strip's rows are still hot in L2 cache.
		if stripH > 0 {
			r.copyAGXStripBand(pix, stride, hud.AGXStrip, topY, stripH, sy0, sy1)
		}
		if face != nil {
			if topY > 0 {
				r.fillRectSolidBand(pix, stride, 0, 0, r.w, topY, color.RGBA{R: 6, G: 8, B: 14, A: 255}, sy0, sy1)
			}
			r.fillRectAlphaBand(pix, stride, 0, bannerY, r.w, bannerH, color.RGBA{R: 10, G: 14, B: 24, A: 218}, sy0, sy1)
			r.fillRectSolidBand(pix, stride, 0, bannerY+bannerH, r.w, 1, color.RGBA{R: 41, G: 199, B: 245, A: 255}, sy0, sy1)
			r.fillRectAlphaBand(pix, stride, 0, r.h-30, r.w, 30, color.RGBA{R: 10, G: 14, B: 24, A: 224}, sy0, sy1)
			if hud.Diag.ShowBar && diagBarY >= diagCardTopY {
				r.fillRectSolidBand(pix, stride, 0, diagBarY, r.w, diagBarH, color.RGBA{R: 14, G: 16, B: 28, A: 255}, sy0, sy1)
				r.fillRectSolidBand(pix, stride, 0, diagBarY, r.w, 1, color.RGBA{R: 52, G: 68, B: 102, A: 255}, sy0, sy1)
				if hud.Diag.Verbose && diagCardTopY+diagCardH < diagBarY {
					r.fillRectSolidBand(pix, stride, 16, diagCardTopY, diagCardW, diagCardH, color.RGBA{R: 14, G: 18, B: 32, A: 255}, sy0, sy1)
					r.fillRectSolidBand(pix, stride, 16, diagCardTopY, diagCardW, 1, color.RGBA{R: 58, G: 214, B: 255, A: 255}, sy0, sy1)
				}
			}
		}

		ws.nsClear += t1.Sub(t0).Nanoseconds()
		ws.nsWire += t2.Sub(t1).Nanoseconds()
		ws.nsTorus += t3.Sub(t2).Nanoseconds()
		ws.nsNodes += t4.Sub(t3).Nanoseconds()
		ws.writes += localWrites
	})

	sceneWallMs := float64(time.Since(tFrame).Microseconds()) / 1000.0
	var cNs, wNs, tNs, nNs float64
	totalWrites := 0
	for i := range wstats {
		cNs += float64(wstats[i].nsClear)
		wNs += float64(wstats[i].nsWire)
		tNs += float64(wstats[i].nsTorus)
		nNs += float64(wstats[i].nsNodes)
		totalWrites += wstats[i].writes
	}
	sumNs := cNs + wNs + tNs + nNs
	if sumNs > 0 {
		stats.ClearZMs = sceneWallMs * (cNs / sumNs)
		stats.WireframeMs = sceneWallMs * (wNs / sumNs)
		stats.TorusMs = sceneWallMs * (tNs / sumNs)
		stats.NodesMs = sceneWallMs * (nNs / sumNs)
	}
	r.pixWrites = totalWrites

	// --- Stage C: HUD typography & 3D axis labels ---
	tHUD := time.Now()
	if face != nil {
		bounds := image.Rect(0, 0, r.w, r.h)

		title := fmt.Sprintf("GoDeep 3D Capability Graph (SQLite: %d nodes, %d edges)  |  Cam: %s  |  %.1f FPS",
			hud.NodeCount, hud.EdgeCount, hud.Preset, hud.FPS)
		face.String(pix, stride, bounds, 16, bannerY+8, title, font.Bold, color.RGBA{R: 238, G: 244, B: 255, A: 255})

		var gpuLine string
		gpuCol := color.RGBA{R: 68, G: 235, B: 158, A: 255}
		if hud.AGXActive {
			gpuLine = fmt.Sprintf("AGX G13S async wave strip: %.2f ms (stamp %#x)  |  3D: %s (Phong + AA)",
				hud.AGXElapsed, hud.AGXStamp, hud.Backend)
		} else {
			gpuLine = fmt.Sprintf("Renderer: %s (Per-pixel Phong + Wu AA)  |  Torus Showcase: %v", hud.Backend, hud.ShowTorus)
			gpuCol = color.RGBA{R: 58, G: 214, B: 255, A: 255}
		}
		face.String(pix, stride, bounds, 16, bannerY+32, gpuLine, font.Regular, gpuCol)

		footer := "Controls: [1-5] Cam  [WASD] Orbit  [+/-] Zoom  [Space] Orbit  [G] Torus  [I] Diag  [Q/^C] Quit"
		face.String(pix, stride, bounds, 16, r.h-22, footer, font.Regular, color.RGBA{R: 158, G: 170, B: 204, A: 255})

		if hud.Diag.ShowBar {
			r.drawDiagHUDText(pix, stride, bounds, face, hud.Diag, diagCardTopY)
		}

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
	stats.HUDMs = float64(time.Since(tHUD).Microseconds()) / 1000.0
	stats.TotalMs = float64(time.Since(tFrame).Microseconds()) / 1000.0
	stats.PixelsWritten = r.pixWrites
	return stats
}

func (r *Renderer) drawDiagHUDText(pix []byte, stride int, bounds image.Rectangle, face *font.Face, d FrameDiag, cardTopY int) {
	sx, sy := d.ScaleFactors()
	bName, bMs, bPct := d.DominantBottleneck()
	gpuPct := 0.0
	if d.FrameTotalMs > 0 {
		gpuPct = d.AGXClearMs / d.FrameTotalMs * 100.0
	}

	const barH = 44
	barY := r.h - 30 - barH
	if barY < cardTopY {
		return
	}

	statusCol := color.RGBA{R: 68, G: 235, B: 158, A: 255}
	if d.FrameTotalMs > 16.7 {
		statusCol = color.RGBA{R: 255, G: 199, B: 64, A: 255}
	}
	if d.FrameTotalMs > 50 {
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
	line2 := fmt.Sprintf("PIPE: %dx%d->%dx%d (%.2fx, Multi-Core Phong+WuAA+Glow) | %s%s",
		d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, memNote, dmaNote)
	face.String(pix, stride, bounds, 16, barY+24, line2, font.Regular, color.RGBA{R: 205, G: 216, B: 242, A: 255})

	if !d.Verbose {
		return
	}

	const cardX, cardH = 16, 178
	cardY := cardTopY
	if cardY+cardH >= barY {
		return
	}
	lines := []struct {
		txt string
		col color.RGBA
	}{
		{"LIVE PIPELINE DIAGNOSTICS ([I] to hide):", color.RGBA{R: 255, G: 205, B: 74, A: 255}},
		{fmt.Sprintf("1. AGX GPU role: async ShaderSeq32 wave strip (%.2f ms wait); Stage 5 3D tiler next", d.AGXClearMs), color.RGBA{R: 238, G: 244, B: 255, A: 255}},
		{fmt.Sprintf("2. CPU-3D sub-phases: bg+z %.2f | wireAA %.2f | phongTorus %.2f | nodes %.2f | hud %.2f ms (%d tris, %d px)",
			d.LastRender.ClearZMs, d.LastRender.WireframeMs, d.LastRender.TorusMs, d.LastRender.NodesMs, d.LastRender.HUDMs,
			d.LastRender.TrisDrawn, d.LastRender.PixelsWritten), color.RGBA{R: 185, G: 218, B: 255, A: 255}},
		{fmt.Sprintf("3. Blit: %.2f ms (%dx%d -> %dx%d, %.2fx scale, pix=%s)",
			d.BlitScaleMs, d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, d.PixBacking), color.RGBA{R: 68, G: 235, B: 158, A: 255}},
		{fmt.Sprintf("4. Present (%s): %.2f ms (120Hz ProMotion + HW scale/async); Notch clip: %v %v",
			d.DisplayName, d.PresentMs, d.NotchClipHUD, d.NotchRect), color.RGBA{R: 185, G: 218, B: 255, A: 255}},
		{"5. Visuals: Retina HiDPI + Multi-Core Phong iridescence + Wu AA + radial glow particles", color.RGBA{R: 255, G: 205, B: 74, A: 255}},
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

func (r *Renderer) binLineAA3D(vp mat4, a, b Vec3, c color.RGBA) {
	x0, y0, z0, ok0 := projectPt(vp, a, r.w, r.h)
	x1, y1, z1, ok1 := projectPt(vp, b, r.w, r.h)
	if !ok0 || !ok1 {
		return
	}
	if (x0 < -2 && x1 < -2) || (x0 > float64(r.w+1) && x1 > float64(r.w+1)) ||
		(y0 < -2 && y1 < -2) || (y0 > float64(r.h+1) && y1 > float64(r.h+1)) {
		return
	}
	baseAlpha := int(c.A)
	if baseAlpha == 0 {
		baseAlpha = 255
	}
	yMin := int(math.Floor(math.Min(y0, y1))) - 1
	yMax := int(math.Ceil(math.Max(y0, y1))) + 1
	s0, s1 := r.stripRange(yMin, yMax)
	if s0 > s1 {
		return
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
	var sl screenLine
	sl.steep = steep
	sl.r, sl.g, sl.b = int(c.R), int(c.G), int(c.B)
	sl.baseAlpha = baseAlpha
	if dx < 1e-4 {
		ix := int(x0)
		sl.ix0, sl.ix1 = ix, ix
		sl.yStart = float32(y0)
		sl.zStart = float32(z0)
	} else {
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
		if ix0 > ix1 {
			return
		}
		sl.ix0, sl.ix1 = ix0, ix1
		sl.yStart = float32(y0 + gradY*(float64(ix0)-x0))
		sl.zStart = float32(z0 + gradZ*(float64(ix0)-x0))
		sl.gradY = float32(gradY)
		sl.gradZ = float32(gradZ)
	}
	idx := uint32(len(r.lines))
	r.lines = append(r.lines, sl)
	for s := s0; s <= s1; s++ {
		r.lineBins[s] = append(r.lineBins[s], idx)
	}
}

func (r *Renderer) binTriFast3D(vp mat4, a, b, c Vec3, col color.RGBA) {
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
	s0, s1 := r.stripRange(minY, maxY)
	if s0 > s1 {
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

	dz0 := fz0 - fz2
	dz1 := fz1 - fz2
	ft := screenFlatTri{
		minX:   minX,
		maxX:   maxX,
		minY:   minY,
		maxY:   maxY,
		w0Row:  w0Row,
		w1Row:  w1Row,
		dw0x:   dw0x,
		dw0y:   dw0y,
		dw1x:   dw1x,
		dw1y:   dw1y,
		zRow:   fz2 + w0Row*dz0 + w1Row*dz1,
		dzdx:   dw0x*dz0 + dw1x*dz1,
		dzdy:   dw0y*dz0 + dw1y*dz1,
		packed: uint32(col.B) | uint32(col.G)<<8 | uint32(col.R)<<16 | 0xff000000,
	}
	idx := uint32(len(r.flatTris))
	r.flatTris = append(r.flatTris, ft)
	for s := s0; s <= s1; s++ {
		r.flatBins[s] = append(r.flatBins[s], idx)
	}
}

func (r *Renderer) binTriPhong3D(
	vp mat4,
	a, b, c Vec3,
	na, nb, nc vec3f,
	ua, ub, uc float32,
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
	s0, s1 := r.stripRange(minY, maxY)
	if s0 > s1 {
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
	dnx0, dnx1 := na.x-nc.x, nb.x-nc.x
	dny0, dny1 := na.y-nc.y, nb.y-nc.y
	dnz0, dnz1 := na.z-nc.z, nb.z-nc.z

	uMid := (ua + ub + uc) * (1.0 / 3.0)
	ph := float64(uMid)*math.Pi*2 + float64(tPhase)
	s1v := float32(0.5 + 0.5*math.Sin(ph))
	s2v := float32(0.5 + 0.5*math.Cos(ph*2.0-float64(tPhase)*0.7))

	pt := screenPhongTri{
		minX:  minX,
		maxX:  maxX,
		minY:  minY,
		maxY:  maxY,
		w0Row: w0Row,
		w1Row: w1Row,
		dw0x:  dw0x,
		dw0y:  dw0y,
		dw1x:  dw1x,
		dw1y:  dw1y,
		zRow:  fz2 + w0Row*dz0 + w1Row*dz1,
		dzdx:  dw0x*dz0 + dw1x*dz1,
		dzdy:  dw0y*dz0 + dw1y*dz1,
		nxRow: nc.x + w0Row*dnx0 + w1Row*dnx1,
		dnxx:  dw0x*dnx0 + dw1x*dnx1,
		dnxy:  dw0y*dnx0 + dw1y*dnx1,
		nyRow: nc.y + w0Row*dny0 + w1Row*dny1,
		dnyx:  dw0x*dny0 + dw1x*dny1,
		dnyy:  dw0y*dny0 + dw1y*dny1,
		nzRow: nc.z + w0Row*dnz0 + w1Row*dnz1,
		dnzx:  dw0x*dnz0 + dw1x*dnz1,
		dnzy:  dw0y*dnz0 + dw1y*dnz1,
		baseR: 0.06 + 0.14*s1v + 0.42*s2v,
		baseG: 0.24 + 0.52*s1v + 0.08*(1-s2v),
		baseB: 0.62 + 0.28*(1-s1v) + 0.10*s2v,
	}
	idx := uint32(len(r.phongTris))
	r.phongTris = append(r.phongTris, pt)
	for s := s0; s <= s1; s++ {
		r.phongBins[s] = append(r.phongBins[s], idx)
	}
}

func (r *Renderer) binGlowParticle(cx, cy int, z float32, c color.RGBA) {
	s0, s1 := r.stripRange(cy-1, cy+1)
	if s0 > s1 {
		return
	}
	idx := uint32(len(r.glows))
	r.glows = append(r.glows, screenGlow{
		cx: cx, cy: cy, z: z,
		r: int(c.R), g: int(c.G), b: int(c.B),
	})
	for s := s0; s <= s1; s++ {
		r.glowBins[s] = append(r.glowBins[s], idx)
	}
}

func (r *Renderer) blendPixelStrip(pix []byte, stride, x, y, sy0, sy1 int, z float32, cr, cg, cb, alpha int) int {
	if x < 0 || x >= r.w || y < sy0 || y >= sy1 || alpha <= 0 {
		return 0
	}
	idx := y*r.w + x
	if z >= r.zbuf[idx] {
		return 0
	}
	off := y*stride + x*4
	if alpha >= 250 {
		r.zbuf[idx] = z
		binary.LittleEndian.PutUint32(pix[off:], uint32(cb)|uint32(cg)<<8|uint32(cr)<<16|0xff000000)
		return 1
	}
	if alpha >= 160 {
		r.zbuf[idx] = z
	}
	inv := 255 - alpha
	pix[off+0] = byte((cb*alpha + int(pix[off+0])*inv) >> 8)
	pix[off+1] = byte((cg*alpha + int(pix[off+1])*inv) >> 8)
	pix[off+2] = byte((cr*alpha + int(pix[off+2])*inv) >> 8)
	pix[off+3] = 0xff
	return 1
}

// rasterLineStrip renders a pre-projected Xiaolin Wu anti-aliased 3D line
// clipped strictly to horizontal strip [sy0, sy1).
func (r *Renderer) rasterLineStrip(pix []byte, stride int, ln *screenLine, sy0, sy1 int) int {
	writes := 0
	if ln.ix0 == ln.ix1 && ln.gradY == 0 && ln.gradZ == 0 {
		if ln.zStart >= 0 && ln.zStart <= 1 {
			if ln.steep {
				writes += r.blendPixelStrip(pix, stride, int(ln.yStart), ln.ix0, sy0, sy1, ln.zStart, ln.r, ln.g, ln.b, ln.baseAlpha)
			} else {
				writes += r.blendPixelStrip(pix, stride, ln.ix0, int(ln.yStart), sy0, sy1, ln.zStart, ln.r, ln.g, ln.b, ln.baseAlpha)
			}
		}
		return writes
	}

	xStart, xEnd := ln.ix0, ln.ix1
	interY := ln.yStart
	interZ := ln.zStart
	if ln.steep {
		// For steep lines, the stepping coordinate x IS screen Y! Clamp directly to [sy0, sy1-1].
		if xStart < sy0 {
			skip := float32(sy0 - xStart)
			interY += ln.gradY * skip
			interZ += ln.gradZ * skip
			xStart = sy0
		}
		if xEnd >= sy1 {
			xEnd = sy1 - 1
		}
		if xStart > xEnd {
			return 0
		}
		fAlpha := float32(ln.baseAlpha)
		for y := xStart; y <= xEnd; y++ {
			if interZ >= 0 && interZ <= 1 {
				iy := int(interY)
				if interY < float32(iy) {
					iy--
				}
				frac := interY - float32(iy)
				a0 := int((1.0 - frac) * fAlpha)
				a1 := int(frac * fAlpha)
				writes += r.blendPixelStrip(pix, stride, iy, y, sy0, sy1, interZ, ln.r, ln.g, ln.b, a0)
				writes += r.blendPixelStrip(pix, stride, iy+1, y, sy0, sy1, interZ, ln.r, ln.g, ln.b, a1)
			}
			interY += ln.gradY
			interZ += ln.gradZ
		}
		return writes
	}

	// Non-steep line: screen Y is interY (and interY+1).
	fAlpha := float32(ln.baseAlpha)
	for x := xStart; x <= xEnd; x++ {
		if interZ >= 0 && interZ <= 1 {
			iy := int(interY)
			if interY < float32(iy) {
				iy--
			}
			if iy+1 >= sy0 && iy < sy1 {
				frac := interY - float32(iy)
				a0 := int((1.0 - frac) * fAlpha)
				a1 := int(frac * fAlpha)
				writes += r.blendPixelStrip(pix, stride, x, iy, sy0, sy1, interZ, ln.r, ln.g, ln.b, a0)
				writes += r.blendPixelStrip(pix, stride, x, iy+1, sy0, sy1, interZ, ln.r, ln.g, ln.b, a1)
			}
		}
		interY += ln.gradY
		interZ += ln.gradZ
	}
	return writes
}

// rasterFlatStrip renders a flat-shaded milestone gem triangle clipped to [sy0, sy1).
func (r *Renderer) rasterFlatStrip(pix []byte, stride int, t *screenFlatTri, sy0, sy1 int) int {
	yStart := max(t.minY, sy0)
	yEnd := min(t.maxY, sy1-1)
	if yStart > yEnd {
		return 0
	}
	w0Row, w1Row, zRow := t.w0Row, t.w1Row, t.zRow
	if dy := float32(yStart - t.minY); dy > 0 {
		w0Row += dy * t.dw0y
		w1Row += dy * t.dw1y
		zRow += dy * t.dzdy
	}
	dw0x, dw1x, dzdx := t.dw0x, t.dw1x, t.dzdx
	minX, maxX := t.minX, t.maxX
	packed := t.packed
	writes := 0

	for y := yStart; y <= yEnd; y++ {
		w0, w1, z := w0Row, w1Row, zRow
		zSlice := r.zbuf[y*r.w : y*r.w+r.w]
		pRow := pix[y*stride : y*stride+r.w*4]
		_ = zSlice[maxX]
		_ = pRow[maxX*4+3]
		entered := false
		for x := minX; x <= maxX; x++ {
			if w0 >= 0 && w1 >= 0 && (w0+w1) <= 1.0 {
				entered = true
				if z >= 0 && z <= 1 && z < zSlice[x] {
					zSlice[x] = z
					binary.LittleEndian.PutUint32(pRow[x*4:], packed)
					writes++
				}
			} else if entered {
				break
			}
			w0 += dw0x
			w1 += dw1x
			z += dzdx
		}
		w0Row += t.dw0y
		w1Row += t.dw1y
		zRow += t.dzdy
	}
	return writes
}

// rasterPhongStrip renders a smooth per-pixel Blinn-Phong + iridescent Fresnel
// triangle clipped strictly to horizontal strip [sy0, sy1) using incremental
// stepping, early scanline exit, early-Z rejection, and float32 fast invSqrt.
func (r *Renderer) rasterPhongStrip(
	pix []byte, stride int, t *screenPhongTri, sy0, sy1 int,
	l1, l2, vDir, h1, h2 vec3f,
) int {
	yStart := max(t.minY, sy0)
	yEnd := min(t.maxY, sy1-1)
	if yStart > yEnd {
		return 0
	}
	w0Row, w1Row, zRow := t.w0Row, t.w1Row, t.zRow
	nxRow, nyRow, nzRow := t.nxRow, t.nyRow, t.nzRow
	if dy := float32(yStart - t.minY); dy > 0 {
		w0Row += dy * t.dw0y
		w1Row += dy * t.dw1y
		zRow += dy * t.dzdy
		nxRow += dy * t.dnxy
		nyRow += dy * t.dnyy
		nzRow += dy * t.dnzy
	}
	dw0x, dw1x, dzdx := t.dw0x, t.dw1x, t.dzdx
	dnxx, dnyx, dnzx := t.dnxx, t.dnyx, t.dnzx
	minX, maxX := t.minX, t.maxX
	baseR255, baseG255, baseB255 := t.baseR*255, t.baseG*255, t.baseB*255
	writes := 0

	for y := yStart; y <= yEnd; y++ {
		w0, w1, z := w0Row, w1Row, zRow
		nx, ny, nz := nxRow, nyRow, nzRow
		zSlice := r.zbuf[y*r.w : y*r.w+r.w]
		pRow := pix[y*stride : y*stride+r.w*4]
		_ = zSlice[maxX]
		_ = pRow[maxX*4+3]
		entered := false
		for x := minX; x <= maxX; x++ {
			if w0 >= 0 && w1 >= 0 && (w0+w1) <= 1.0 {
				entered = true
				if z >= 0 && z <= 1 && z < zSlice[x] {
					zSlice[x] = z
					invL := fastInvSqrt32(nx*nx + ny*ny + nz*nz + 1e-10)
					nnx := nx * invL
					nny := ny * invL
					nnz := nz * invL

					d1 := nnx*l1.x + nny*l1.y + nnz*l1.z
					if d1 < 0 {
						d1 = 0
					}
					d2 := nnx*l2.x + nny*l2.y + nnz*l2.z
					if d2 < 0 {
						d2 = 0
					}
					ndv := nnx*vDir.x + nny*vDir.y + nnz*vDir.z
					if ndv < 0 {
						ndv = 0
					}
					nh1 := nnx*h1.x + nny*h1.y + nnz*h1.z
					var spec1 float32
					if nh1 > 0.72 {
						p2 := nh1 * nh1
						p4 := p2 * p2
						p8 := p4 * p4
						p16 := p8 * p8
						spec1 = p16 * p16 * (1.15 * 255.0)
					}
					nh2 := nnx*h2.x + nny*h2.y + nnz*h2.z
					var spec2 float32
					if nh2 > 0.58 {
						p2 := nh2 * nh2
						p4 := p2 * p2
						p8 := p4 * p4
						spec2 = p8 * p8 * (0.40 * 255.0)
					}
					om := 1.0 - ndv
					om2 := om * om
					fres := om2 * om2 * (0.72 * 255.0)

					shade := 0.10 + 0.78*d1 + 0.24*d2
					rr := baseR255*shade + spec1*0.95 + spec2*0.35 + fres*0.28
					gg := baseG255*shade + spec1*0.98 + spec2*0.85 + fres*0.88
					bb := baseB255*shade + spec1 + spec2 + fres
					px := clampPosByte32(bb) | clampPosByte32(gg)<<8 | clampPosByte32(rr)<<16 | 0xff000000
					binary.LittleEndian.PutUint32(pRow[x*4:], px)
					writes++
				}
			} else if entered {
				break
			}
			w0 += dw0x
			w1 += dw1x
			z += dzdx
			nx += dnxx
			ny += dnyx
			nz += dnzx
		}
		w0Row += t.dw0y
		w1Row += t.dw1y
		zRow += t.dzdy
		nxRow += t.dnxy
		nyRow += t.dnyy
		nzRow += t.dnzy
	}
	return writes
}

// rasterGlowStrip draws a soft 3×3 additive-blended radial glow sprite clipped
// strictly to horizontal strip [sy0, sy1).
func (r *Renderer) rasterGlowStrip(pix []byte, stride int, g *screenGlow, sy0, sy1 int) int {
	cx, cy, z := g.cx, g.cy, g.z
	cr, cg, cb := g.r, g.g, g.b
	writes := 0

	addPix := func(x, y, gain int) {
		if x < 0 || x >= r.w || y < sy0 || y >= sy1 {
			return
		}
		if z > r.zbuf[y*r.w+x] {
			return
		}
		off := y*stride + x*4
		b := int(pix[off+0]) + (cb*gain)>>8
		gg := int(pix[off+1]) + (cg*gain)>>8
		rr := int(pix[off+2]) + (cr*gain)>>8
		if b > 255 {
			b = 255
		}
		if gg > 255 {
			gg = 255
		}
		if rr > 255 {
			rr = 255
		}
		pix[off+0] = byte(b)
		pix[off+1] = byte(gg)
		pix[off+2] = byte(rr)
		pix[off+3] = 0xff
		writes++
	}

	if cx >= 0 && cx < r.w && cy >= sy0 && cy < sy1 && z <= r.zbuf[cy*r.w+cx] {
		off := cy*stride + cx*4
		coreR := min(255, cr+80)
		coreG := min(255, cg+80)
		coreB := min(255, cb+80)
		binary.LittleEndian.PutUint32(pix[off:], uint32(coreB)|uint32(coreG)<<8|uint32(coreR)<<16|0xff000000)
		writes++
	}
	addPix(cx-1, cy, 128)
	addPix(cx+1, cy, 128)
	addPix(cx, cy-1, 128)
	addPix(cx, cy+1, 128)
	addPix(cx-1, cy-1, 56)
	addPix(cx+1, cy-1, 56)
	addPix(cx-1, cy+1, 56)
	addPix(cx+1, cy+1, 56)
	return writes
}

func (r *Renderer) copyAGXStripBand(pix []byte, stride int, agxStrip []byte, topY, stripH, sy0, sy1 int) {
	yStart := max(topY, sy0)
	yEnd := min(topY+stripH, sy1)
	rowB := r.w * 4
	for y := yStart; y < yEnd; y++ {
		srcOff := (y - topY) * rowB
		if srcOff+rowB > len(agxStrip) {
			break
		}
		copy(pix[y*stride:y*stride+rowB], agxStrip[srcOff:srcOff+rowB])
	}
}

func (r *Renderer) fillRectSolidBand(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA, sy0, sy1 int) {
	x1 := min(r.w, x0+rw)
	y1 := min(min(r.h, y0+rh), sy1)
	x0 = max(0, x0)
	y0 = max(max(0, y0), sy0)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	px := uint32(c.B) | uint32(c.G)<<8 | uint32(c.R)<<16 | 0xff000000
	px64 := uint64(px) | (uint64(px) << 32)
	firstRow := pix[y0*stride+x0*4 : y0*stride+x1*4]
	n := x1 - x0
	x := 0
	for ; x+1 < n; x += 2 {
		binary.LittleEndian.PutUint64(firstRow[x*4:], px64)
	}
	if x < n {
		binary.LittleEndian.PutUint32(firstRow[x*4:], px)
	}
	for y := y0 + 1; y < y1; y++ {
		copy(pix[y*stride+x0*4:y*stride+x1*4], firstRow)
	}
}

func (r *Renderer) fillRectAlphaBand(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA, sy0, sy1 int) {
	x1 := min(r.w, x0+rw)
	y1 := min(min(r.h, y0+rh), sy1)
	x0 = max(0, x0)
	y0 = max(max(0, y0), sy0)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	a := uint32(c.A)
	inv := 255 - a
	cRB := ((uint32(c.R) * a) << 16) | (uint32(c.B) * a)
	cG8 := (uint32(c.G) * a) << 8
	n := x1 - x0
	for y := y0; y < y1; y++ {
		row := pix[y*stride+x0*4 : y*stride+x1*4]
		_ = row[n*4-1]
		for x := 0; x < n; x++ {
			off := x * 4
			dst := binary.LittleEndian.Uint32(row[off:])
			rb := ((cRB + (dst&0x00ff00ff)*inv) >> 8) & 0x00ff00ff
			g := ((cG8 + (dst&0x0000ff00)*inv) >> 8) & 0x0000ff00
			binary.LittleEndian.PutUint32(row[off:], rb|g|0xff000000)
		}
	}
}

// BlitToSurface copies a BGRA8 render buffer onto dst across all CPU cores
// with zero inner-loop divisions and a fast 64-bit integer 2× Retina path
// (e.g. 1728×1117 -> 3456×2234).
func BlitToSurface(dst gpu.Surface, src []byte, srcW, srcH, srcStride int) {
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	dpix := dst.Pix()
	dstride := dst.Stride()
	if dw == srcW && dh == srcH {
		ParallelCopyRect(dpix, dstride, src, srcStride, dw*4, dh)
		return
	}
	if dw == srcW*2 && dh == srcH*2 {
		ParallelBlit2x(dpix, dstride, src, srcW, srcH, srcStride)
		return
	}
	xOff := make([]int, dw)
	for x := 0; x < dw; x++ {
		xOff[x] = ((x * srcW) / dw) * 4
	}
	rowBytes := dw * 4
	numStrips := min(32, max(1, dh))
	globalPool.run(numStrips, func(_, s int) {
		y0 := s * dh / numStrips
		y1 := (s + 1) * dh / numStrips
		prevSY := -1
		for y := y0; y < y1; y++ {
			sy := (y * srcH) / dh
			drow := dpix[y*dstride : y*dstride+rowBytes]
			if sy == prevSY && y > y0 {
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
	})
}

func clampPosByte32(v float32) uint32 {
	if v >= 255 {
		return 255
	}
	return uint32(v)
}
