package cap3d

import (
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

func (a Vec3) Add(b Vec3) Vec3       { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3       { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec3) Scale(s float64) Vec3  { return Vec3{a.X * s, a.Y * s, a.Z * s} }
func (a Vec3) Dot(b Vec3) float64    { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) Cross(b Vec3) Vec3     { return Vec3{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X} }
func (a Vec3) Len() float64          { return math.Sqrt(a.X*a.X + a.Y*a.Y + a.Z*a.Z) }
func (a Vec3) Norm() Vec3            { if l := a.Len(); l > 1e-9 { return a.Scale(1 / l) }; return Vec3{} }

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

// HUD holds live telemetry displayed over the 3D scene.
type HUD struct {
	Backend    string
	Preset     string
	FPS        float64
	AGXStamp   uint32
	AGXElapsed float64 // milliseconds
	AGXActive  bool
	ShowTorus  bool
	AutoOrbit  bool
	NodeCount  int
	EdgeCount  int
	Diag       FrameDiag
}

// Renderer holds reusable Z-buffer and precomputed 3D showcase geometry.
type Renderer struct {
	w, h      int
	zbuf      []float32
	octa      [][3]Vec3
	knot      []knotTri
	parts     []particleSeed
	pixWrites int
}

type knotTri struct {
	a, b, c    Vec3
	na, nb, nc Vec3
	u          float64
}

type particleSeed struct {
	ang, rad, spd, hue float64
}

// NewRenderer allocates a reusable Z-buffered renderer for W×H frames.
func NewRenderer(w, h int) *Renderer {
	r := &Renderer{
		w:    w,
		h:    h,
		zbuf: make([]float32, w*h),
	}
	r.buildOctahedron()
	r.buildTorusKnot(72, 12)
	r.buildParticles(640)
	return r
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
	const majorR, minorR, tubeR = 12.5, 4.6, 2.05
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
		u0 := float64(i) / float64(segU)
		for j := 0; j < segV; j++ {
			a, b, c, d := rings[i][j], rings[i+1][j], rings[i+1][j+1], rings[i][j+1]
			na, nb, nc, nd := norms[i][j], norms[i+1][j], norms[i+1][j+1], norms[i][j+1]
			r.knot = append(r.knot,
				knotTri{a: a, b: b, c: c, na: na, nb: nb, nc: nc, u: u0},
				knotTri{a: a, b: c, c: d, na: na, nb: nc, nc: nd, u: u0},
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
// pix (BGRA8, stride bytes per row). When clearBg is false, the caller (e.g.
// Apple AGX ShaderFill32 + ShaderSeq32) has already cleared pix on the GPU.
func (r *Renderer) RenderFrame(pix []byte, stride int, m *Model, cam Camera, tSec float64, hud HUD, face *font.Face, clearBg bool) {
	_ = r.RenderFrameWithStats(pix, stride, m, cam, tSec, hud, face, clearBg)
}

// RenderFrameWithStats renders one frame and returns exact per-sub-phase timings
// and primitive counts for live performance diagnostics.
func (r *Renderer) RenderFrameWithStats(pix []byte, stride int, m *Model, cam Camera, tSec float64, hud HUD, face *font.Face, clearBg bool) RenderStats {
	var stats RenderStats
	if len(pix) < r.h*stride {
		return stats
	}
	r.pixWrites = 0
	tFrame := time.Now()
	tPhase := tFrame
	if clearBg {
		// Deep Tokyo Night background (BGRA: 0x1b, 0x12, 0x0f, 0xff)
		for y := 0; y < r.h; y++ {
			row := pix[y*stride : y*stride+r.w*4]
			for x := 0; x < len(row); x += 4 {
				row[x+0] = 0x1b
				row[x+1] = 0x12
				row[x+2] = 0x0f
				row[x+3] = 0xff
			}
		}
	}
	for i := range r.zbuf {
		r.zbuf[i] = 1e9
	}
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

	// 1. Floor grid (Z=0), outer cube, XYZ axes, verified frontier box
	gridCol := color.RGBA{R: 52, G: 66, B: 96, A: 255}
	cubeCol := color.RGBA{R: 72, G: 88, B: 126, A: 255}
	for i := 0; i <= 100; i += 20 {
		fi := float64(i)
		r.drawLine3D(pix, stride, vp, Vec3{fi, 0, 0}, Vec3{fi, 100, 0}, gridCol)
		r.drawLine3D(pix, stride, vp, Vec3{0, fi, 0}, Vec3{100, fi, 0}, gridCol)
	}
	cube := [][2]Vec3{
		{{0, 0, 100}, {100, 0, 100}}, {{100, 0, 100}, {100, 100, 100}},
		{{100, 100, 100}, {0, 100, 100}}, {{0, 100, 100}, {0, 0, 100}},
		{{100, 0, 0}, {100, 0, 100}}, {{100, 100, 0}, {100, 100, 100}},
		{{0, 100, 0}, {0, 100, 100}},
	}
	for _, seg := range cube {
		r.drawLine3D(pix, stride, vp, seg[0], seg[1], cubeCol)
	}
	r.drawLine3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{106, 0, 0}, color.RGBA{R: 41, G: 199, B: 245, A: 255})
	r.drawLine3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{0, 106, 0}, color.RGBA{R: 174, G: 117, B: 250, A: 255})
	r.drawLine3D(pix, stride, vp, Vec3{0, 0, 0}, Vec3{0, 0, 106}, color.RGBA{R: 61, G: 220, B: 148, A: 255})
	r.drawLine3D(pix, stride, vp, Vec3{0, -14, 0}, Vec3{100, -14, 0}, color.RGBA{R: 240, G: 82, B: 97, A: 255})

	// Verified Frontier wireframe
	if m.FrontierX > 0 && m.FrontierY > 0 && m.FrontierZ > 0 {
		fx, fy, fz := m.FrontierX, m.FrontierY, m.FrontierZ
		fc := color.RGBA{R: 61, G: 220, B: 148, A: 255}
		fbox := [][2]Vec3{
			{{0, 0, 0}, {fx, 0, 0}}, {{fx, 0, 0}, {fx, fy, 0}}, {{fx, fy, 0}, {0, fy, 0}}, {{0, fy, 0}, {0, 0, 0}},
			{{0, 0, fz}, {fx, 0, fz}}, {{fx, 0, fz}, {fx, fy, fz}}, {{fx, fy, fz}, {0, fy, fz}}, {{0, fy, fz}, {0, 0, fz}},
			{{0, 0, 0}, {0, 0, fz}}, {{fx, 0, 0}, {fx, 0, fz}}, {{fx, fy, 0}, {fx, fy, fz}}, {{0, fy, 0}, {0, fy, fz}},
		}
		for _, seg := range fbox {
			r.drawLine3D(pix, stride, vp, seg[0], seg[1], fc)
		}
	}

	// 2. Curved 3D Bézier dependency & progression edges
	for _, e := range m.Edges {
		if e.Relation != "progression" && !(e.FromAxis == "Z" && e.ToAxis == "Z") {
			continue
		}
		c := color.RGBA{R: 61, G: 220, B: 148, A: 255}
		if e.Relation == "progression" {
			c = color.RGBA{R: 250, G: 199, B: 64, A: 255}
		}
		p0 := Vec3{e.X1, e.Y1, e.Z1}
		p2 := Vec3{e.X2, e.Y2, e.Z2}
		mid := p0.Add(p2).Scale(0.5)
		p1 := Vec3{mid.X + 4, mid.Y + 4, mid.Z + 6}
		prev := p0
		const segs = 8
		for i := 1; i <= segs; i++ {
			t := float64(i) / float64(segs)
			u := 1 - t
			cur := p0.Scale(u * u).Add(p1.Scale(2 * u * t)).Add(p2.Scale(t * t))
			r.drawLine3D(pix, stride, vp, prev, cur, c)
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

	// 3. AGX GPU Showcase: rotating Blinn-Phong + Iridescent 3D Torus-Knot Core + orbiting particles
	if hud.ShowTorus {
		center := Vec3{
			X: math.Max(32, m.FrontierX*0.52),
			Y: math.Max(32, m.FrontierY*0.52),
			Z: math.Max(36, m.FrontierZ*0.58),
		}
		rx, ry, rz := tSec*0.65, tSec*0.42, tSec*0.52
		l1 := Vec3{0.55, 0.45, 0.85}.Norm()
		l2 := Vec3{-0.75, 0.65, 0.25}.Norm()
		for _, tri := range r.knot {
			stats.TrisSubmitted++
			a := rotateXYZ(tri.a, rx, ry, rz).Add(center)
			b := rotateXYZ(tri.b, rx, ry, rz).Add(center)
			c := rotateXYZ(tri.c, rx, ry, rz).Add(center)
			n := b.Sub(a).Cross(c.Sub(a)).Norm()
			viewDir := eye.Sub(a).Norm()
			if n.Dot(viewDir) < -0.15 {
				continue // backface cull
			}
			stats.TrisDrawn++
			d1 := math.Max(0, n.Dot(l1))
			d2 := math.Max(0, n.Dot(l2))
			h1 := l1.Add(viewDir).Norm()
			spec := math.Pow(math.Max(0, n.Dot(h1)), 28) * 0.9
			fres := math.Pow(1.0-math.Max(0, n.Dot(viewDir)), 2.5) * 0.65
			ph := tri.u*math.Pi*2 + tSec*0.8
			s1 := 0.5 + 0.5*math.Sin(ph)
			br := 0.16*(1-s1) + 0.24*s1 + 0.35*math.Max(0, math.Cos(ph*1.5-tSec*0.5))
			bg := 0.82*(1-s1) + 0.90*s1
			bb := 0.98*(1-s1) + 0.60*s1 + 0.38*math.Max(0, math.Cos(ph*1.5-tSec*0.5))
			shade := 0.26 + 0.66*d1 + 0.28*d2
			col := color.RGBA{
				R: clampByte((br*shade + spec + fres*0.35) * 255),
				G: clampByte((bg*shade + spec + fres*0.95) * 255),
				B: clampByte((bb*shade + spec + fres*0.85) * 255),
				A: 255,
			}
			r.drawTri3D(pix, stride, vp, a, b, c, col)
		}

		// Orbiting 3D particles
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
			if ix < 1 || iy < 1 || ix >= r.w-1 || iy >= r.h-1 {
				continue
			}
			if float32(sz) > r.zbuf[iy*r.w+ix] {
				continue
			}
			col := color.RGBA{R: 41, G: 212, B: 250, A: 255}
			if pt.hue > 0.66 {
				col = color.RGBA{R: 192, G: 132, B: 252, A: 255}
			} else if pt.hue > 0.33 {
				col = color.RGBA{R: 61, G: 235, B: 158, A: 255}
			}
			r.setPixel(pix, stride, ix, iy, float32(sz), col)
			r.setPixel(pix, stride, ix+1, iy, float32(sz), col)
			r.setPixel(pix, stride, ix, iy+1, float32(sz), col)
		}
	}

	stats.TorusMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	// 4. Shaded 3D milestone octahedra from SQLite v_opengl_nodes
	light := Vec3{0.45, 0.55, 0.85}.Norm()
	for _, n := range m.Nodes {
		sz := 1.7
		if n.Axis == "XYZ" {
			sz = 2.8
		}
		if n.ID == "z15_agx_gpu" {
			sz = 2.6 + 0.35*math.Sin(tSec*4.0)
		}
		orig := Vec3{n.X, n.Y, n.Z}
		for _, tri := range r.octa {
			stats.TrisSubmitted++
			stats.TrisDrawn++
			a := orig.Add(tri[0].Scale(sz))
			b := orig.Add(tri[1].Scale(sz))
			c := orig.Add(tri[2].Scale(sz))
			nm := b.Sub(a).Cross(c.Sub(a)).Norm()
			diff := math.Max(0, nm.Dot(light))*0.65 + 0.35
			col := color.RGBA{
				R: clampByte(float64(n.Color.R) * diff),
				G: clampByte(float64(n.Color.G) * diff),
				B: clampByte(float64(n.Color.B) * diff),
				A: 255,
			}
			r.drawTri3D(pix, stride, vp, a, b, c, col)
		}
	}
	stats.NodesMs = float64(time.Since(tPhase).Microseconds()) / 1000.0
	tPhase = time.Now()

	// 5. Crisp HUD overlay & key landmark labels via kernel/font
	if face != nil {
		bounds := image.Rect(0, 0, r.w, r.h)
		// Translucent dark banner at top (leaving top 6px AGX wave strip visible!)
		r.fillRectAlpha(pix, stride, 0, 6, r.w, 54, color.RGBA{R: 12, G: 16, B: 26, A: 215})
		r.fillRectAlpha(pix, stride, 0, r.h-28, r.w, 28, color.RGBA{R: 12, G: 16, B: 26, A: 215})

		title := fmt.Sprintf("GoDeep 3D Capability Graph (SQLite: %d nodes, %d edges)  |  Cam: %s  |  %.1f FPS",
			hud.NodeCount, hud.EdgeCount, hud.Preset, hud.FPS)
		face.String(pix, stride, bounds, 14, 10, title, font.Bold, color.RGBA{R: 238, G: 242, B: 255, A: 255})

		var gpuLine string
		gpuCol := color.RGBA{R: 61, G: 220, B: 148, A: 255}
		if hud.AGXActive {
			gpuLine = fmt.Sprintf("GPU: %s  |  LIVE COMPUTE stamp %#x  |  frame clear+wave %.2f ms",
				hud.Backend, hud.AGXStamp, hud.AGXElapsed)
		} else {
			gpuLine = fmt.Sprintf("Renderer: %s  |  AGX Showcase Torus-Knot: %v", hud.Backend, hud.ShowTorus)
			gpuCol = color.RGBA{R: 41, G: 199, B: 245, A: 255}
		}
		face.String(pix, stride, bounds, 14, 34, gpuLine, font.Regular, gpuCol)

		footer := "Controls: [1-5] Cam  [WASD] Orbit  [+/-] Zoom  [Space] Orbit  [G] Torus  [I] Diag  [Q/^C] Quit"
		face.String(pix, stride, bounds, 14, r.h-22, footer, font.Regular, color.RGBA{R: 154, G: 165, B: 196, A: 255})

		if hud.Diag.ShowBar {
			r.drawDiagHUD(pix, stride, bounds, face, hud.Diag)
		}

		// Label the 3 axes + AGX GPU milestone
		labels := []struct {
			p   Vec3
			txt string
			col color.RGBA
		}{
			{Vec3{108, 0, 0}, "X: 100% MIME", color.RGBA{R: 41, G: 199, B: 245, A: 255}},
			{Vec3{0, 108, 0}, "Y: 100% Secure", color.RGBA{R: 174, G: 117, B: 250, A: 255}},
			{Vec3{0, 0, 108}, "Z: 100% Apple Silicon", color.RGBA{R: 61, G: 220, B: 148, A: 255}},
			{Vec3{0, 0, 86}, "AGX 16-Core GPU (86% NATIVE)", color.RGBA{R: 250, G: 199, B: 64, A: 255}},
		}
		for _, lb := range labels {
			if sx, sy, sz, ok := projectPt(vp, lb.p, r.w, r.h); ok && sz >= 0 && sz <= 1 {
				lx := int(sx) + 8
				ly := int(sy) - 6
				maxY := r.h - 36
				if hud.Diag.ShowBar {
					maxY = r.h - 86
				}
				if lx > 8 && lx < r.w-180 && ly > 66 && ly < maxY {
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

func (r *Renderer) drawDiagHUD(pix []byte, stride int, bounds image.Rectangle, face *font.Face, d FrameDiag) {
	sx, sy := d.ScaleFactors()
	bName, bMs, bPct := d.DominantBottleneck()
	gpuPct := 0.0
	if d.FrameTotalMs > 0 {
		gpuPct = d.AGXClearMs / d.FrameTotalMs * 100.0
	}

	// Compact 2-line strip right above the footer (solid fill to avoid extra uncached RMW reads).
	barH := 44
	barY := r.h - 28 - barH
	if barY < 64 {
		return
	}
	r.fillRectSolid(pix, stride, 0, barY, r.w, barH, color.RGBA{R: 18, G: 14, B: 26, A: 255})

	warnCol := color.RGBA{R: 250, G: 199, B: 64, A: 255}
	if bPct >= 60 && d.FrameTotalMs > 50 {
		warnCol = color.RGBA{R: 255, G: 108, B: 108, A: 255}
	}
	line1 := fmt.Sprintf("DIAG Frame %.0fms = GPU %.1fms (%.1f%%) | CPU-3D %.1fms | BlitScale %.1fms | Present %.1fms  [TOP: %s %.0fms %.0f%%]",
		d.FrameTotalMs, d.AGXClearMs, gpuPct, d.CPURasterMs, d.BlitScaleMs, d.PresentMs, bName, bMs, bPct)
	face.String(pix, stride, bounds, 14, barY+4, line1, font.Bold, warnCol)

	memNote := fmt.Sprintf("pix=%s", d.PixBacking)
	if d.PixReadMBps > 0 && d.HeapReadMBps > 0 {
		memNote = fmt.Sprintf("pix %.0f vs RAM %.0f MB/s (%.0fx)", d.PixReadMBps, d.HeapReadMBps, d.HeapReadMBps/d.PixReadMBps)
	}
	dmaNote := ""
	if d.DMALeakKBPerFrame > 0 {
		dmaNote = fmt.Sprintf(" | DMA +%.0fK/f (%.1fM)", d.DMALeakKBPerFrame, d.DMATotalMB)
	}
	line2 := fmt.Sprintf("WHY: %dx%d->%dx%d (%.1fx nearest, flat tris, 0x AA, 1-core CPU 3D) | %s%s",
		d.RenderW, d.RenderH, d.PanelW, d.PanelH, (sx+sy)*0.5, memNote, dmaNote)
	face.String(pix, stride, bounds, 14, barY+24, line2, font.Regular, color.RGBA{R: 215, G: 222, B: 245, A: 255})

	if !d.Verbose {
		return
	}

	// Expanded diagnostic card (left side, below top banner).
	cardX, cardY, cardW, cardH := 12, 68, min(r.w-24, 650), 178
	if cardY+cardH >= barY {
		return
	}
	r.fillRectSolid(pix, stride, cardX, cardY, cardW, cardH, color.RGBA{R: 16, G: 20, B: 34, A: 255})
	lines := []struct {
		txt string
		col color.RGBA
	}{
		{"FORENSIC DIAGNOSTICS ([I] to hide):", color.RGBA{R: 250, G: 199, B: 64, A: 255}},
		{fmt.Sprintf("1. AGX GPU role: ONLY clear+6px strip (%.2f ms); Stage 5 3D tiler unbuilt -> 0%% 3D on GPU", d.AGXClearMs), color.RGBA{R: 238, G: 242, B: 255, A: 255}},
		{fmt.Sprintf("2. CPU-3D sub-phases: zbuf %.1f | wire %.1f | torus %.1f | nodes %.1f | hud %.1f ms (%d tris, %d px)",
			d.LastRender.ClearZMs, d.LastRender.WireframeMs, d.LastRender.TorusMs, d.LastRender.NodesMs, d.LastRender.HUDMs,
			d.LastRender.TrisDrawn, d.LastRender.PixelsWritten), color.RGBA{R: 185, G: 215, B: 255, A: 255}},
		{fmt.Sprintf("3. BlitScale: %.1f ms reading %.2fM bytes/f from %s (%dx%d -> %dx%d nearest)",
			d.BlitScaleMs, float64(d.BlitByteReads())/1e6, d.PixBacking, d.RenderW, d.RenderH, d.PanelW, d.PanelH), color.RGBA{R: 255, G: 138, B: 138, A: 255}},
		{fmt.Sprintf("4. Present (%s): %.1f ms (%.1f MB panel copy+swap); Notch clip: %v %v",
			d.DisplayName, d.PresentMs, float64(d.PanelW*d.PanelH*4)/(1024*1024), d.NotchClipHUD, d.NotchRect), color.RGBA{R: 185, G: 215, B: 255, A: 255}},
		{"5. 1980s look: 3.4x nearest blocks + flat face normals (vertex normals unused) + 0x AA + 1px lines", color.RGBA{R: 250, G: 199, B: 64, A: 255}},
		{fmt.Sprintf("6. DMA growth: %.2f MiB total (%d VM objs), +%.0f KiB/frame (SubmitCompute bump-allocs 7 pages/job)",
			d.DMATotalMB, d.VMObjs, d.DMALeakKBPerFrame), color.RGBA{R: 255, G: 165, B: 110, A: 255}},
	}
	for i, ln := range lines {
		face.String(pix, stride, bounds, cardX+10, cardY+8+i*23, ln.txt, font.Regular, ln.col)
	}
}

func rotateXYZ(v Vec3, rx, ry, rz float64) Vec3 {
	cx, sx := math.Cos(rx), math.Sin(rx)
	cy, sy := math.Cos(ry), math.Sin(ry)
	cz, sz := math.Cos(rz), math.Sin(rz)
	// Rotate X
	y1 := v.Y*cx - v.Z*sx
	z1 := v.Y*sx + v.Z*cx
	x1 := v.X
	// Rotate Y
	x2 := x1*cy + z1*sy
	z2 := -x1*sy + z1*cy
	y2 := y1
	// Rotate Z
	return Vec3{
		X: x2*cz - y2*sz,
		Y: x2*sz + y2*cz,
		Z: z2,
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
	nx, ny, nz := cx/cw, cy/cw, cz/cw
	sx = (nx*0.5 + 0.5) * float64(w)
	sy = (0.5 - ny*0.5) * float64(h)
	sz = nz*0.5 + 0.5
	return sx, sy, sz, true
}

func (r *Renderer) setPixel(pix []byte, stride, x, y int, z float32, c color.RGBA) {
	if x < 0 || y < 0 || x >= r.w || y >= r.h {
		return
	}
	idx := y*r.w + x
	if z >= r.zbuf[idx] {
		return
	}
	r.zbuf[idx] = z
	r.pixWrites++
	off := y*stride + x*4
	pix[off+0] = c.B
	pix[off+1] = c.G
	pix[off+2] = c.R
	pix[off+3] = 0xff
}

func (r *Renderer) fillRectSolid(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA) {
	x1 := min(r.w, x0+rw)
	y1 := min(r.h, y0+rh)
	x0 = max(0, x0)
	y0 = max(0, y0)
	for y := y0; y < y1; y++ {
		base := y * stride
		for x := x0; x < x1; x++ {
			off := base + x*4
			pix[off+0] = c.B
			pix[off+1] = c.G
			pix[off+2] = c.R
			pix[off+3] = 0xff
		}
	}
}

func (r *Renderer) fillRectAlpha(pix []byte, stride, x0, y0, rw, rh int, c color.RGBA) {
	a := int(c.A)
	inv := 255 - a
	x1 := min(r.w, x0+rw)
	y1 := min(r.h, y0+rh)
	x0 = max(0, x0)
	y0 = max(0, y0)
	for y := y0; y < y1; y++ {
		base := y * stride
		for x := x0; x < x1; x++ {
			off := base + x*4
			pix[off+0] = byte((int(c.B)*a + int(pix[off+0])*inv) / 255)
			pix[off+1] = byte((int(c.G)*a + int(pix[off+1])*inv) / 255)
			pix[off+2] = byte((int(c.R)*a + int(pix[off+2])*inv) / 255)
			pix[off+3] = 0xff
		}
	}
}

func (r *Renderer) drawLine3D(pix []byte, stride int, vp mat4, a, b Vec3, c color.RGBA) {
	x0, y0, z0, ok0 := projectPt(vp, a, r.w, r.h)
	x1, y1, z1, ok1 := projectPt(vp, b, r.w, r.h)
	if !ok0 || !ok1 {
		return
	}
	dx, dy := x1-x0, y1-y0
	steps := int(math.Max(math.Abs(dx), math.Abs(dy)))
	if steps == 0 {
		if z0 >= 0 && z0 <= 1 {
			r.setPixel(pix, stride, int(x0), int(y0), float32(z0), c)
		}
		return
	}
	if steps > r.w+r.h {
		steps = r.w + r.h
	}
	inv := 1.0 / float64(steps)
	for i := 0; i <= steps; i++ {
		t := float64(i) * inv
		z := z0 + (z1-z0)*t
		if z < 0 || z > 1 {
			continue
		}
		x := int(x0 + dx*t + 0.5)
		y := int(y0 + dy*t + 0.5)
		r.setPixel(pix, stride, x, y, float32(z), c)
	}
}

func (r *Renderer) drawTri3D(pix []byte, stride int, vp mat4, a, b, c Vec3, col color.RGBA) {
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
	invArea := 1.0 / area
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			w0 := ((x1-px)*(y2-py) - (y1-py)*(x2-px)) * invArea
			w1 := ((x2-px)*(y0-py) - (y2-py)*(x0-px)) * invArea
			w2 := 1.0 - w0 - w1
			if w0 < 0 || w1 < 0 || w2 < 0 {
				continue
			}
			z := w0*z0 + w1*z1 + w2*z2
			if z < 0 || z > 1 {
				continue
			}
			r.setPixel(pix, stride, x, y, float32(z), col)
		}
	}
}

// BlitToSurface copies a BGRA8 render buffer onto dst, scaling up cleanly to
// fill the display surface (e.g. 1024×640 -> 3456×2234 Retina display).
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
	for y := 0; y < dh; y++ {
		sy := (y * srcH) / dh
		srow := src[sy*srcStride:]
		drow := dpix[y*dstride:]
		for x := 0; x < dw; x++ {
			sx := (x * srcW) / dw
			si := sx * 4
			di := x * 4
			drow[di+0] = srow[si+0]
			drow[di+1] = srow[si+1]
			drow[di+2] = srow[si+2]
			drow[di+3] = 0xff
		}
	}
}

