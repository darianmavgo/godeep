//go:build windows

package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	opengl32 = syscall.NewLazyDLL("opengl32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procUpdateWindow     = user32.NewProc("UpdateWindow")
	procGetDC            = user32.NewProc("GetDC")
	procReleaseDC        = user32.NewProc("ReleaseDC")
	procPeekMessageW     = user32.NewProc("PeekMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")

	procChoosePixelFormat = gdi32.NewProc("ChoosePixelFormat")
	procSetPixelFormat    = gdi32.NewProc("SetPixelFormat")
	procSwapBuffers       = gdi32.NewProc("SwapBuffers")

	procWglCreateContext = opengl32.NewProc("wglCreateContext")
	procWglDeleteContext = opengl32.NewProc("wglDeleteContext")
	procWglMakeCurrent   = opengl32.NewProc("wglMakeCurrent")
	procGlViewport       = opengl32.NewProc("glViewport")
	procGlMatrixMode     = opengl32.NewProc("glMatrixMode")
	procGlLoadIdentity   = opengl32.NewProc("glLoadIdentity")
	procGlLoadMatrixf    = opengl32.NewProc("glLoadMatrixf")
	procGlEnable         = opengl32.NewProc("glEnable")
	procGlDisable        = opengl32.NewProc("glDisable")
	procGlDepthFunc      = opengl32.NewProc("glDepthFunc")
	procGlBlendFunc      = opengl32.NewProc("glBlendFunc")
	procGlClear          = opengl32.NewProc("glClear")
	procGlBegin          = opengl32.NewProc("glBegin")
	procGlEnd            = opengl32.NewProc("glEnd")
	procGlVertex3fv      = opengl32.NewProc("glVertex3fv")
	procGlColor4fv       = opengl32.NewProc("glColor4fv")
)

const (
	glDepthBufferBit = 0x00000100
	glColorBufferBit = 0x00004000
	glLines          = 0x0001
	glTriangles      = 0x0004
	glQuads          = 0x0007
	glDepthTest      = 0x0B71
	glBlend          = 0x0BE2
	glSrcAlpha       = 0x0302
	glOneMinusAlpha  = 0x0303
	glLequal         = 0x0203
	glModelview      = 0x1700
	glProjection     = 0x1701

	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsClipSiblings     = 0x04000000
	wsClipChildren     = 0x02000000
	cwUseDefault       = ^uintptr(0x7fffffff)
	swShow             = 5
	pmRemove           = 1
	idcArrow           = 32512

	wmDestroy     = 0x0002
	wmSize        = 0x0005
	wmKeyDown     = 0x0100
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmMouseMove   = 0x0200
	wmMouseWheel  = 0x020A

	vkEscape  = 0x1B
	vkSpace   = 0x20
	vkLeft    = 0x25
	vkUp      = 0x26
	vkRight   = 0x27
	vkDown    = 0x28
	vkOemPlus = 0xBB
	vkOemMin  = 0xBD

	pfdDrawToWindow  = 0x00000004
	pfdSupportOpenGL = 0x00000020
	pfdDoubleBuffer  = 0x00000001
	pfdTypeRGBA      = 0
	pfdMainPlane     = 0
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x, y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type rect struct {
	left, top, right, bottom int32
}

type pixelFormatDescriptor struct {
	nSize           uint16
	nVersion        uint16
	dwFlags         uint32
	iPixelType      byte
	cColorBits      byte
	cRedBits        byte
	cRedShift       byte
	cGreenBits      byte
	cGreenShift     byte
	cBlueBits       byte
	cBlueShift      byte
	cAlphaBits      byte
	cAlphaShift     byte
	cAccumBits      byte
	cAccumRedBits   byte
	cAccumGreenBits byte
	cAccumBlueBits  byte
	cAccumAlphaBits byte
	cDepthBits      byte
	cStencilBits    byte
	cAuxBuffers     byte
	iLayerType      byte
	bReserved       byte
	dwLayerMask     uint32
	dwVisibleMask   uint32
	dwDamageMask    uint32
}

type glViewerState struct {
	width    int32
	height   int32
	yaw      float64
	pitch    float64
	radius   float64
	target   Vec3
	spinning bool
	dragging bool
	lastX    int32
	lastY    int32
	moved    float64
	model    *ModelData
	lastMVP  Mat4
	quit     bool
}

var activeGLState *glViewerState

func clampPitch(p float64) float64 {
	if p > 86 {
		return 86
	}
	if p < -86 {
		return -86
	}
	return p
}

func clampRadius(r float64) float64 {
	if r < 40 {
		return 40
	}
	if r > 420 {
		return 420
	}
	return r
}

func glWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	st := activeGLState
	switch uMsg {
	case wmDestroy:
		if st != nil {
			st.quit = true
		}
		procPostQuitMessage.Call(0)
		return 0
	case wmSize:
		if st != nil {
			st.width = int32(lParam & 0xffff)
			st.height = int32((lParam >> 16) & 0xffff)
			if st.width < 1 {
				st.width = 1
			}
			if st.height < 1 {
				st.height = 1
			}
		}
		return 0
	case wmLButtonDown:
		if st != nil {
			st.dragging = true
			st.lastX = int32(int16(lParam & 0xffff))
			st.lastY = int32(int16((lParam >> 16) & 0xffff))
			st.moved = 0
		}
		return 0
	case wmLButtonUp:
		if st != nil {
			if st.dragging && st.moved < 5 && st.model != nil && st.width > 0 && st.height > 0 {
				x := float64(int32(int16(lParam & 0xffff)))
				y := float64(int32(int16((lParam >> 16) & 0xffff)))
				var best *Milestone
				bestD := 22.0
				for i := range st.model.Milestones {
					n := &st.model.Milestones[i]
					sx, sy, _, vis := projectPoint(st.lastMVP, Vec3{X: n.X, Y: n.Y, Z: n.Z}, float64(st.width), float64(st.height))
					if !vis {
						continue
					}
					d := math.Hypot(sx-x, sy-y)
					if d < bestD {
						bestD = d
						best = n
					}
				}
				if best != nil {
					st.target = Vec3{X: best.X, Y: best.Y, Z: best.Z}
					st.radius = clampRadius(st.radius * 0.5)
				}
			}
			st.dragging = false
		}
		return 0
	case wmMouseMove:
		if st != nil && st.dragging {
			x := int32(int16(lParam & 0xffff))
			y := int32(int16((lParam >> 16) & 0xffff))
			dx := float64(x - st.lastX)
			dy := float64(y - st.lastY)
			st.moved += math.Abs(dx) + math.Abs(dy)
			st.yaw -= dx * 0.45
			st.pitch = clampPitch(st.pitch + dy*0.45)
			st.lastX = x
			st.lastY = y
		}
		return 0
	case wmMouseWheel:
		if st != nil {
			delta := int16((wParam >> 16) & 0xffff)
			st.radius = clampRadius(st.radius - float64(delta)/12.0)
		}
		return 0
	case wmKeyDown:
		if st != nil {
			switch wParam {
			case vkEscape:
				procDestroyWindow.Call(hwnd)
			case vkSpace:
				st.spinning = !st.spinning
			case vkLeft, 'A':
				st.yaw -= 6
			case vkRight, 'D':
				st.yaw += 6
			case vkUp, 'W':
				st.pitch = clampPitch(st.pitch + 5)
			case vkDown, 'S':
				st.pitch = clampPitch(st.pitch - 5)
			case vkOemPlus:
				st.radius = clampRadius(st.radius - 14)
			case vkOemMin:
				st.radius = clampRadius(st.radius + 14)
			case 'R', '1':
				st.target = Vec3{X: 48, Y: 48, Z: 48}
				st.yaw, st.pitch, st.radius = -128, 22, 250
			case '2':
				st.target = Vec3{X: 48, Y: 48, Z: 48}
				st.yaw, st.pitch, st.radius = -90, 8, 230
			case '3':
				st.target = Vec3{X: 48, Y: 48, Z: 48}
				st.yaw, st.pitch, st.radius = 0, 8, 230
			case '4':
				st.target = Vec3{X: 48, Y: 48, Z: 48}
				st.yaw, st.pitch, st.radius = -90, 86, 230
			case '5':
				st.yaw, st.pitch, st.radius = -132, 20, 175
			}
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

// RunOpenGLViewer opens a hardware OpenGL window on Windows fed directly from the SQLite ModelData.
func RunOpenGLViewer(m *ModelData) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	st := &glViewerState{
		width:    1320,
		height:   840,
		yaw:      -128,
		pitch:    22,
		radius:   250,
		target:   Vec3{X: 48, Y: 48, Z: 48},
		spinning: false,
		model:    m,
	}
	activeGLState = st
	defer func() { activeGLState = nil }()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("GoDeepCap3DOpenGL")
	title, _ := syscall.UTF16PtrFromString("GoDeep 3D Capability Graph (Z-UP OpenGL + SQLite) — Drag/Arrows/WASD: Orbit | Wheel/+/-: Zoom | 1-5: Views | R: Reset | Space: Spin | Esc: Quit")
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		style:         0x0020, // CS_OWNDC
		lpfnWndProc:   syscall.NewCallback(glWndProc),
		hInstance:     hInst,
		hCursor:       cursor,
		lpszClassName: clsName,
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %w", err)
	}

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow|wsVisible|wsClipSiblings|wsClipChildren,
		cwUseDefault, cwUseDefault,
		uintptr(st.width), uintptr(st.height),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}

	hdc, _, _ := procGetDC.Call(hwnd)
	defer procReleaseDC.Call(hwnd, hdc)

	pfd := pixelFormatDescriptor{
		nSize:        uint16(unsafe.Sizeof(pixelFormatDescriptor{})),
		nVersion:     1,
		dwFlags:      pfdDrawToWindow | pfdSupportOpenGL | pfdDoubleBuffer,
		iPixelType:   pfdTypeRGBA,
		cColorBits:   32,
		cAlphaBits:   8,
		cDepthBits:   24,
		cStencilBits: 8,
		iLayerType:   pfdMainPlane,
	}
	pf, _, err := procChoosePixelFormat.Call(hdc, uintptr(unsafe.Pointer(&pfd)))
	if pf == 0 {
		return fmt.Errorf("ChoosePixelFormat: %w", err)
	}
	ok, _, err := procSetPixelFormat.Call(hdc, pf, uintptr(unsafe.Pointer(&pfd)))
	if ok == 0 {
		return fmt.Errorf("SetPixelFormat: %w", err)
	}
	hglrc, _, err := procWglCreateContext.Call(hdc)
	if hglrc == 0 {
		return fmt.Errorf("wglCreateContext: %w", err)
	}
	defer procWglDeleteContext.Call(hglrc)
	procWglMakeCurrent.Call(hdc, hglrc)

	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)

	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	if cr.right > 0 && cr.bottom > 0 {
		st.width = cr.right
		st.height = cr.bottom
	}

	procGlEnable.Call(glDepthTest)
	procGlDepthFunc.Call(glLequal)
	procGlEnable.Call(glBlend)
	procGlBlendFunc.Call(glSrcAlpha, glOneMinusAlpha)

	var winMsg msg
	for !st.quit {
		for {
			has, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&winMsg)), 0, 0, 0, pmRemove)
			if has == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&winMsg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&winMsg)))
		}
		if st.spinning && !st.dragging {
			st.yaw += 0.25
			if st.yaw >= 360 {
				st.yaw -= 360
			}
		}
		renderGLFrame(st, m)
		procSwapBuffers.Call(hdc)
	}
	return nil
}

func glColor(r, g, b, a float32) {
	c := [4]float32{r, g, b, a}
	procGlColor4fv.Call(uintptr(unsafe.Pointer(&c[0])))
}

func glVertex(x, y, z float64) {
	v := [3]float32{float32(x), float32(y), float32(z)}
	procGlVertex3fv.Call(uintptr(unsafe.Pointer(&v[0])))
}

func renderGLFrame(st *glViewerState, m *ModelData) {
	procGlViewport.Call(0, 0, uintptr(st.width), uintptr(st.height))
	procGlClear.Call(glColorBufferBit | glDepthBufferBit)

	procGlDisable.Call(glDepthTest)
	procGlMatrixMode.Call(glProjection)
	procGlLoadIdentity.Call()
	procGlMatrixMode.Call(glModelview)
	procGlLoadIdentity.Call()
	procGlBegin.Call(glQuads)
	glColor(0.05, 0.06, 0.09, 1)
	glVertex(-1, -1, 0)
	glVertex(1, -1, 0)
	glColor(0.09, 0.11, 0.16, 1)
	glVertex(1, 1, 0)
	glVertex(-1, 1, 0)
	procGlEnd.Call()
	procGlEnable.Call(glDepthTest)

	aspect := float64(st.width) / float64(st.height)
	proj := mat4Perspective(42, aspect, 1, 900)
	center := st.target
	eye := orbitEye(center, st.radius, st.yaw, st.pitch)
	view := mat4LookAt(eye, center, Vec3{X: 0, Y: 0, Z: 1})
	st.lastMVP = mat4Mul(proj, view)

	procGlMatrixMode.Call(glProjection)
	procGlLoadMatrixf.Call(uintptr(unsafe.Pointer(&proj[0])))
	procGlMatrixMode.Call(glModelview)
	procGlLoadMatrixf.Call(uintptr(unsafe.Pointer(&view[0])))

	// Z-UP floor grid on X-Y plane (Z = 0) and [0..100]^3 wireframe cube
	procGlBegin.Call(glLines)
	glColor(0.20, 0.24, 0.35, 0.55)
	for i := 0; i <= 100; i += 20 {
		v := float64(i)
		glVertex(v, 0, 0)
		glVertex(v, 100, 0)
		glVertex(0, v, 0)
		glVertex(100, v, 0)
	}
	// Outer cube edges
	glColor(0.28, 0.34, 0.48, 0.65)
	cubeEdges := [][2]Vec3{
		{{0, 0, 100}, {100, 0, 100}}, {{100, 0, 100}, {100, 100, 100}},
		{{100, 100, 100}, {0, 100, 100}}, {{0, 100, 100}, {0, 0, 100}},
		{{100, 0, 0}, {100, 0, 100}}, {{100, 100, 0}, {100, 100, 100}},
		{{0, 100, 0}, {0, 100, 100}},
	}
	for _, e := range cubeEdges {
		glVertex(e[0].X, e[0].Y, e[0].Z)
		glVertex(e[1].X, e[1].Y, e[1].Z)
	}

	// Main X (cyan), Y (violet), Z (emerald) axes
	glColor(0.22, 0.78, 0.96, 1)
	glVertex(0, 0, 0)
	glVertex(105, 0, 0)
	glColor(0.70, 0.48, 0.98, 1)
	glVertex(0, 0, 0)
	glVertex(0, 105, 0)
	glColor(0.24, 0.88, 0.60, 1)
	glVertex(0, 0, 0)
	glVertex(0, 0, 105)

	// Excluded insecure protocol barrier line at Y = -14, Z = 0
	glColor(0.92, 0.28, 0.35, 0.75)
	glVertex(0, -14, 0)
	glVertex(100, -14, 0)
	glVertex(0, 0, 0)
	glVertex(0, -14, 0)

	// Curved 3D Bézier edges from v_opengl_edges
	for _, e := range m.Edges {
		switch e.Relation {
		case "progression":
			glColor(0.98, 0.78, 0.25, 0.95)
		case "enables":
			glColor(0.35, 0.75, 0.95, 0.45)
		default:
			if e.FromAxis == "Z" {
				glColor(0.24, 0.88, 0.60, 0.78)
			} else if e.FromAxis == "Y" {
				glColor(0.70, 0.48, 0.98, 0.78)
			} else {
				glColor(0.22, 0.78, 0.96, 0.78)
			}
		}
		p0 := Vec3{e.X1, e.Y1, e.Z1}
		p1 := edgeControlPoint(e)
		p2 := Vec3{e.X2, e.Y2, e.Z2}
		const segs = 8
		prev := p0
		for i := 1; i <= segs; i++ {
			cur := quadBezier3D(p0, p1, p2, float64(i)/float64(segs))
			glVertex(prev.X, prev.Y, prev.Z)
			glVertex(cur.X, cur.Y, cur.Z)
			prev = cur
		}
	}
	procGlEnd.Call()

	// Translucent Verified Frontier Box
	fx, fy, fz := m.VerifiedFrontier.X, m.VerifiedFrontier.Y, m.VerifiedFrontier.Z
	drawWireBox(fx, fy, fz, 0.24, 0.86, 0.58, 0.85)
	drawSolidBox(fx, fy, fz, 0.24, 0.86, 0.58, 0.12)

	// Nodes from v_opengl_nodes as lit 3D octahedra
	procGlBegin.Call(glTriangles)
	for _, n := range m.Milestones {
		sz := 1.85
		if n.Axis == "XYZ" {
			sz = 2.6
		}
		if n.Status == "excluded_insecure" {
			sz = 2.0
		}
		drawOctahedron(n.X, n.Y, n.Z, sz, n.R, n.G, n.B)
	}
	procGlEnd.Call()
}

func drawWireBox(x, y, z float64, r, g, b, a float32) {
	procGlBegin.Call(glLines)
	glColor(r, g, b, a)
	pts := [8][3]float64{
		{0, 0, 0}, {x, 0, 0}, {x, y, 0}, {0, y, 0},
		{0, 0, z}, {x, 0, z}, {x, y, z}, {0, y, z},
	}
	idx := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	for _, e := range idx {
		glVertex(pts[e[0]][0], pts[e[0]][1], pts[e[0]][2])
		glVertex(pts[e[1]][0], pts[e[1]][1], pts[e[1]][2])
	}
	procGlEnd.Call()
}

func drawSolidBox(x, y, z float64, r, g, b, a float32) {
	procGlBegin.Call(glQuads)
	glColor(r, g, b, a)
	// Top (+Z)
	glVertex(0, 0, z)
	glVertex(x, 0, z)
	glVertex(x, y, z)
	glVertex(0, y, z)
	// Front (-Y)
	glVertex(0, 0, 0)
	glVertex(x, 0, 0)
	glVertex(x, 0, z)
	glVertex(0, 0, z)
	// Right (+X)
	glVertex(x, 0, 0)
	glVertex(x, y, 0)
	glVertex(x, y, z)
	glVertex(x, 0, z)
	// Back (+Y)
	glVertex(0, y, 0)
	glVertex(x, y, 0)
	glVertex(x, y, z)
	glVertex(0, y, z)
	procGlEnd.Call()
}

func drawOctahedron(cx, cy, cz, s float64, r, g, b float32) {
	top := Vec3{cx, cy, cz + s}
	bot := Vec3{cx, cy, cz - s}
	px := Vec3{cx + s, cy, cz}
	nx := Vec3{cx - s, cy, cz}
	py := Vec3{cx, cy + s, cz}
	ny := Vec3{cx, cy - s, cz}

	faces := [8][3]Vec3{
		{top, ny, px}, {top, px, py}, {top, py, nx}, {top, nx, ny},
		{bot, px, ny}, {bot, py, px}, {bot, nx, py}, {bot, ny, nx},
	}
	for i, f := range faces {
		shade := float32(0.75 + 0.25*math.Sin(float64(i)*0.8))
		glColor(r*shade, g*shade, b*shade, 1.0)
		glVertex(f[0].X, f[0].Y, f[0].Z)
		glVertex(f[1].X, f[1].Y, f[1].Z)
		glVertex(f[2].X, f[2].Y, f[2].Z)
	}
}
