package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// RenderWebGLHTML produces a self-contained HTML5 + WebGL (OpenGL ES 2.0)
// interactive 3D capability explorer fed directly from SQLite ModelData.
func RenderWebGLHTML(m *ModelData) (string, error) {
	if m == nil {
		return "", errors.New("nil ModelData")
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("marshal model: %w", err)
	}
	html := strings.Replace(webglHTMLTemplate, "__SQLITE_MODEL_JSON__", string(payload), 1)
	return html, nil
}

// ServeHTTP starts an HTTP server serving the WebGL explorer on "/" and live
// SQLite-queried JSON on "/api/model".
func ServeHTTP(ctx context.Context, addr, dbPath string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		m, err := LoadFromSQLite(dbPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		page, err := RenderWebGLHTML(m)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	})
	mux.HandleFunc("/api/model", func(w http.ResponseWriter, r *http.Request) {
		m, err := LoadFromSQLite(dbPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(m)
	})

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("capability3d WebGL server listening on http://%s (reading SQLite: %s)\n", ln.Addr().String(), dbPath)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

const webglHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>GoDeep 3D Capability Graph (SQLite + WebGL / OpenGL ES)</title>
  <script src="https://www.gstatic.com/antigravity/web/dev/tailwindcss.min.js"></script>
  <style>
    * { box-sizing: border-box; }
    .canvas-wrap { position: relative; width: 100%; height: 640px; min-height: 460px; user-select: none; }
    @media (max-width: 768px) { .canvas-wrap { height: 460px; min-height: 360px; } }
    .canvas-wrap > canvas#glCanvas, .canvas-wrap > canvas#overlayCanvas {
      position: absolute; inset: 0; width: 100%; height: 100%; display: block; border-radius: 0.75rem;
    }
    #glCanvas { cursor: grab; touch-action: none; }
    #glCanvas.is-hover-node { cursor: pointer; }
    #glCanvas.is-grabbing { cursor: grabbing; }
    #overlayCanvas { pointer-events: none; }
    .pill-active { background: var(--primary); color: var(--primary-foreground); border-color: var(--primary); }
    .cam-btn {
      width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center;
      border-radius: 0.45rem; border: 1px solid var(--border); background: var(--background);
      color: var(--foreground); font-size: 12px; font-weight: 600; cursor: pointer;
    }
    .cam-btn:hover { border-color: var(--primary); }
    .cam-btn:active { transform: scale(0.95); }
  </style>
</head>
<body class="bg-[var(--background)] text-[var(--foreground)] antialiased p-3 sm:p-4 m-0">
  <div class="max-w-[1540px] mx-auto space-y-3">
    <!-- Top Header + Axis KPI Cards -->
    <div class="bg-[var(--card)] border border-[var(--border)] rounded-xl p-3 sm:p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <img id="headerLogo" alt="GoDeep" class="w-9 h-9 rounded-lg border border-[var(--border)] bg-[var(--background)] object-contain p-0.5 hidden" />
          <div>
            <div class="flex items-center gap-2 flex-wrap">
              <h1 class="text-base sm:text-lg font-semibold tracking-tight">GoDeep 3D Capability Graph</h1>
              <span id="glBadge" class="text-xs px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--background)] text-[var(--muted-foreground)] font-mono">WebGL ES 2.0</span>
              <span id="agxBadge" class="text-xs px-2 py-0.5 rounded-full border border-[#3ddc94]/50 bg-[#3ddc94]/10 text-[#3ddc94] font-mono">AGX G13S Verified: 1.33ms</span>
              <span id="gpuStatsBadge" class="text-xs px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--background)] text-[var(--muted-foreground)] font-mono tabular-nums">GPU: idle</span>
              <span id="sqliteBadge" class="text-xs px-2 py-0.5 rounded-full border border-[var(--border)] bg-[var(--background)] text-[var(--muted-foreground)] font-mono">SQLite-fed</span>
            </div>
            <p class="text-xs text-[var(--muted-foreground)] mt-0.5">
              <strong>Z (Up):</strong> Apple Silicon Native Depth (Dependency Order &rarr; Replace m1n1 + GPU/NPU) &middot;
              <strong>Y:</strong> Secure Protocols (Zero Insecure) &middot;
              <strong>X:</strong> MIME &amp; Rendering (Plain Text &rarr; Google Meet)
            </p>
          </div>
        </div>
        <div class="flex items-center gap-2 flex-wrap">
          <button id="reloadSqliteBtn" class="hidden text-xs px-2.5 py-1.5 rounded-lg border border-[var(--border)] hover:border-[var(--primary)] transition">Reload SQLite</button>
          <button id="toggleShowcaseBtn" class="text-xs px-2.5 py-1.5 rounded-lg border border-[var(--border)] pill-active transition" title="Toggle WebGL Blinn-Phong Torus-Knot + GPU Particle Field (G)">AGX Showcase: On</button>
          <select id="gpuLoadSelect" class="text-xs px-2 py-1.5 rounded-lg border border-[var(--border)] bg-[var(--background)] text-[var(--foreground)] font-mono" title="GPU Shader Geometry & Particle Load">
            <option value="1">GPU Load: 1&times; (2K pts)</option>
            <option value="4" selected>GPU Load: 4&times; (8K pts)</option>
            <option value="16">GPU Load: 16&times; (16K pts + 16K tris)</option>
          </select>
          <button id="toggleSpinBtn" class="text-xs px-2.5 py-1.5 rounded-lg border border-[var(--border)] hover:border-[var(--primary)] transition">Auto-Orbit: Off</button>
          <button id="resetCamBtn" class="text-xs px-2.5 py-1.5 rounded-lg border border-[var(--border)] hover:border-[var(--primary)] transition">Reset Camera (R)</button>
        </div>
      </div>

      <!-- Axis Summary Strip queried from v_axis_summary -->
      <div id="axisCards" class="grid grid-cols-1 md:grid-cols-3 gap-2.5"></div>
    </div>

    <!-- Main Split: WebGL 3D Viewport + SQLite/Node Inspector -->
    <div class="grid grid-cols-1 lg:grid-cols-[1fr_390px] gap-3 items-start">
      <!-- Left: 3D WebGL Canvas + Controls -->
      <div class="bg-[var(--card)] border border-[var(--border)] rounded-xl p-3 space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[var(--muted-foreground)] mr-1">Camera:</span>
            <button data-preset="iso" class="preset-btn px-2.5 py-1 rounded-md border border-[var(--border)] pill-active">3D Isometric</button>
            <button data-preset="zx" class="preset-btn px-2.5 py-1 rounded-md border border-[var(--border)]">Z-X (Silicon vs MIME)</button>
            <button data-preset="zy" class="preset-btn px-2.5 py-1 rounded-md border border-[var(--border)]">Z-Y (Silicon vs Proto)</button>
            <button data-preset="xy" class="preset-btn px-2.5 py-1 rounded-md border border-[var(--border)]">X-Y (Top Floor)</button>
            <button data-preset="apex" class="preset-btn px-2.5 py-1 rounded-md border border-[var(--border)]">100% Apex</button>
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[var(--muted-foreground)]">Labels:</span>
            <select id="labelDensity" class="px-2 py-1 rounded border border-[var(--border)] bg-[var(--background)] text-[var(--foreground)] text-xs">
              <option value="clean" selected>Clean (Landmarks)</option>
              <option value="all">All Visible</option>
              <option value="icons">Icons Only</option>
            </select>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 text-xs pb-1 border-b border-[var(--border)]">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[var(--muted-foreground)] mr-1">Status:</span>
            <button data-status="all" class="status-btn px-2 py-0.5 rounded border border-[var(--border)] pill-active">All</button>
            <button data-status="native_verified" class="status-btn px-2 py-0.5 rounded border border-[var(--border)]">Native Verified</button>
            <button data-status="implemented" class="status-btn px-2 py-0.5 rounded border border-[var(--border)]">Implemented</button>
            <button data-status="partial" class="status-btn px-2 py-0.5 rounded border border-[var(--border)]">Partial</button>
            <button data-status="planned" class="status-btn px-2 py-0.5 rounded border border-[var(--border)]">Planned</button>
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <label class="inline-flex items-center gap-1 cursor-pointer select-none px-2 py-0.5 rounded border border-[var(--border)]">
              <input id="chkZDeps" type="checkbox" checked class="accent-[var(--primary)]" /> Z Deps
            </label>
            <label class="inline-flex items-center gap-1 cursor-pointer select-none px-2 py-0.5 rounded border border-[var(--border)]">
              <input id="chkXYDeps" type="checkbox" class="accent-[var(--primary)]" /> X/Y Layers
            </label>
            <label class="inline-flex items-center gap-1 cursor-pointer select-none px-2 py-0.5 rounded border border-[var(--border)]">
              <input id="chkCross" type="checkbox" class="accent-[var(--primary)]" /> Cross-Axis
            </label>
            <label class="inline-flex items-center gap-1 cursor-pointer select-none px-2 py-0.5 rounded border border-[var(--border)]">
              <input id="chkExcluded" type="checkbox" checked class="accent-[var(--primary)]" /> Excluded (Y&lt;0)
            </label>
            <label class="inline-flex items-center gap-1 cursor-pointer select-none px-2 py-0.5 rounded border border-[var(--border)]">
              <input id="chkFrontier" type="checkbox" checked class="accent-[var(--primary)]" /> Frontier Box
            </label>
          </div>
        </div>

        <div id="canvasWrap" class="canvas-wrap">
          <canvas id="glCanvas"></canvas>
          <canvas id="overlayCanvas"></canvas>
          <div id="tooltip" class="hidden absolute pointer-events-none z-20 max-w-xs px-2.5 py-2 rounded-lg border border-[var(--border)] bg-[var(--card)] text-xs shadow-lg"></div>

          <!-- Top-right live 3D Axis Compass Gizmo -->
          <div class="absolute top-3 right-3 z-10 flex flex-col items-center gap-1.5 p-2 rounded-xl border border-[var(--border)] bg-[var(--card)]/90 backdrop-blur-sm shadow">
            <canvas id="compassCanvas" width="84" height="84" class="block"></canvas>
            <div class="grid grid-cols-4 gap-1 text-[10px] font-mono">
              <button data-snap="iso" class="compass-snap px-1.5 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)]">3D</button>
              <button data-snap="zx" class="compass-snap px-1.5 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)]">Z-X</button>
              <button data-snap="zy" class="compass-snap px-1.5 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)]">Z-Y</button>
              <button data-snap="xy" class="compass-snap px-1.5 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)]">Top</button>
            </div>
          </div>

          <!-- Bottom-left Tactile Camera Control Pad -->
          <div class="absolute bottom-3 left-3 z-10 p-2.5 rounded-xl border border-[var(--border)] bg-[var(--card)]/90 backdrop-blur-sm shadow space-y-1.5">
            <div class="flex items-center gap-2">
              <div class="grid grid-cols-3 gap-1">
                <span></span>
                <button id="camUp" class="cam-btn" title="Tilt Up (W / Up Arrow)">&#9650;</button>
                <span></span>
                <button id="camLeft" class="cam-btn" title="Orbit Left (A / Left Arrow)">&#9664;</button>
                <button id="camReset" class="cam-btn" title="Reset Camera (R)">&#8982;</button>
                <button id="camRight" class="cam-btn" title="Orbit Right (D / Right Arrow)">&#9654;</button>
                <span></span>
                <button id="camDown" class="cam-btn" title="Tilt Down (S / Down Arrow)">&#9660;</button>
                <span></span>
              </div>
              <div class="flex flex-col gap-1">
                <button id="camZoomIn" class="cam-btn" title="Zoom In (+)">+</button>
                <button id="camZoomOut" class="cam-btn" title="Zoom Out (-)">&minus;</button>
                <button id="camSpin" class="cam-btn" title="Toggle Auto-Orbit (Space)">&#10227;</button>
              </div>
            </div>
            <div class="text-[11px] text-[var(--muted-foreground)] leading-tight">
              Drag: Orbit &middot; Shift/Right-Drag: Pan &middot; Wheel: Zoom &middot; Click Node: 2&times; Zoom &amp; Center &middot; Double-Click: Reset
            </div>
          </div>
        </div>

        <!-- Compact Legend -->
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-[var(--muted-foreground)] pt-1">
          <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full inline-block" style="background:#3ddc94"></span>Native Verified (Mac)</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full inline-block" style="background:#2eb8f5"></span>Implemented (Host/Parallels)</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full inline-block" style="background:#e0ad47"></span>Partial / Untested on Mac</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full inline-block" style="background:#73809e"></span>Planned (Up to 100%)</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-2.5 h-2.5 rounded-full inline-block" style="background:#f05261"></span>Excluded Insecure (Y &lt; 0)</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-3 h-0.5 inline-block" style="background:#fac740"></span>XYZ Progress Trajectory</span>
        </div>
      </div>

      <!-- Right: Inspector / Excluded Protocols / SQLite Source -->
      <div class="bg-[var(--card)] border border-[var(--border)] rounded-xl p-3 space-y-3">
        <div class="flex items-center gap-1 border-b border-[var(--border)] pb-2 text-xs overflow-x-auto whitespace-nowrap">
          <button data-tab="inspector" class="tab-btn px-2.5 py-1 rounded-md border border-[var(--border)] pill-active">Node Inspector</button>
          <button data-tab="excluded" class="tab-btn px-2.5 py-1 rounded-md border border-[var(--border)]">Excluded Protocols (8)</button>
          <button data-tab="sqlite" class="tab-btn px-2.5 py-1 rounded-md border border-[var(--border)]">SQLite Model</button>
        </div>

        <div id="tab-inspector" class="space-y-3 text-xs">
          <div>
            <input id="searchBox" type="text" placeholder="Search milestone, MIME, protocol, driver..." class="w-full px-2.5 py-1.5 rounded-lg border border-[var(--border)] bg-[var(--background)] text-[var(--foreground)] placeholder-[var(--placeholder)] focus:outline-none focus:border-[var(--primary)]" />
          </div>
          <div id="inspectorCard" class="p-3 rounded-lg border border-[var(--border)] bg-[var(--background)] space-y-2"></div>
          <div class="space-y-1">
            <div class="text-[var(--muted-foreground)] font-medium">Milestones (<span id="listCount">0</span>)</div>
            <div id="milestoneList" class="space-y-1 max-h-[300px] overflow-y-auto pr-1"></div>
          </div>
        </div>

        <div id="tab-excluded" class="hidden space-y-2 text-xs">
          <p class="text-[var(--muted-foreground)]">
            These insecure protocols are intentionally banned from GoDeep&apos;s Y-axis and placed in the crimson negative zone (Y = -14, Z = 0) in SQLite <code class="font-mono">v_opengl_nodes</code>.
          </p>
          <div id="excludedList" class="space-y-2 max-h-[530px] overflow-y-auto pr-1"></div>
        </div>

        <div id="tab-sqlite" class="hidden space-y-2.5 text-xs">
          <div id="sqliteMeta" class="p-2.5 rounded-lg border border-[var(--border)] bg-[var(--background)] space-y-1 font-mono"></div>
          <div>
            <div class="font-medium text-[var(--muted-foreground)] mb-1">Nodes SQL View (joins tech_logos + RGB)</div>
            <pre id="sqlNodes" class="p-2 rounded-lg border border-[var(--border)] bg-[var(--background)] font-mono text-[11px] overflow-x-auto whitespace-pre-wrap"></pre>
          </div>
          <div>
            <div class="font-medium text-[var(--muted-foreground)] mb-1">Edges SQL View (feeds 3D Bézier dependency arcs)</div>
            <pre id="sqlEdges" class="p-2 rounded-lg border border-[var(--border)] bg-[var(--background)] font-mono text-[11px] overflow-x-auto whitespace-pre-wrap"></pre>
          </div>
          <div>
            <div class="font-medium text-[var(--muted-foreground)] mb-1">Axis Summary SQL View</div>
            <pre id="sqlSummary" class="p-2 rounded-lg border border-[var(--border)] bg-[var(--background)] font-mono text-[11px] overflow-x-auto whitespace-pre-wrap"></pre>
          </div>
        </div>
      </div>
    </div>
  </div>

<script>
const SQLITE_MODEL = __SQLITE_MODEL_JSON__;

(function () {
  let MODEL = SQLITE_MODEL;
  let gl = null;
  let useWebGL = false;
  let progSolid = null;
  let progLine = null;
  let progShowcase = null;
  let progParticle = null;
  let octaBuffers = null;
  let showcaseBuffers = null;
  let gpuRendererLabel = 'WebGL ES 2.0';
  let frameCounter = 0;
  let fpsLastT = performance.now();
  let lastFps = 0;
  let lastFrameMs = 0;
  const logoMap = {};
  const logoImages = {};

  const glCanvas = document.getElementById('glCanvas');
  const overlay = document.getElementById('overlayCanvas');
  const ctx2d = overlay.getContext('2d');
  const compassCanvas = document.getElementById('compassCanvas');
  const compassCtx = compassCanvas.getContext('2d');
  const tooltip = document.getElementById('tooltip');

  const DEFAULT_CAM = { yaw: -128, pitch: 22, radius: 250, target: { x: 48, y: 48, z: 48 } };
  const state = {
    yaw: DEFAULT_CAM.yaw,
    pitch: DEFAULT_CAM.pitch,
    radius: DEFAULT_CAM.radius,
    target: { x: DEFAULT_CAM.target.x, y: DEFAULT_CAM.target.y, z: DEFAULT_CAM.target.z },
    autoOrbit: false,
    gpuShowcase: true,
    gpuLoad: 4,
    dragging: false,
    panning: false,
    lastX: 0,
    lastY: 0,
    showZDeps: true,
    showXYDeps: false,
    showCross: false,
    showExcluded: true,
    showFrontier: true,
    labelDensity: 'clean',
    statusFilter: 'all',
    selectedId: 'v05_current_frontier',
    hoveredId: null,
    search: '',
    projectedNodes: [],
    lastMVP: null,
    animId: 0,
  };

  function indexLogos() {
    for (const lg of (MODEL.logos || [])) {
      logoMap[lg.key] = lg;
      if (!logoImages[lg.key] && lg.dataUri) {
        const img = new Image();
        img.onload = () => draw();
        img.src = lg.dataUri;
        logoImages[lg.key] = img;
      }
    }
    const hdr = document.getElementById('headerLogo');
    if (logoMap.godeep && logoMap.godeep.dataUri) {
      hdr.src = logoMap.godeep.dataUri;
      hdr.classList.remove('hidden');
    }
  }

  if (window.location && window.location.protocol && window.location.protocol.startsWith('http')) {
    const btn = document.getElementById('reloadSqliteBtn');
    btn.classList.remove('hidden');
    btn.addEventListener('click', async () => {
      try {
        const res = await fetch('/api/model');
        if (!res.ok) throw new Error('HTTP ' + res.status);
        MODEL = await res.json();
        indexLogos();
        initUI();
        draw();
      } catch (err) {
        alert('SQLite reload error: ' + err.message);
      }
    });
  }

  // --- Matrix Math (Column-Major 4x4 matching OpenGL, Z-UP) ---
  function mat4Mul(a, b) {
    const out = new Float32Array(16);
    for (let c = 0; c < 4; c++) {
      for (let r = 0; r < 4; r++) {
        let s = 0;
        for (let k = 0; k < 4; k++) s += a[k * 4 + r] * b[c * 4 + k];
        out[c * 4 + r] = s;
      }
    }
    return out;
  }

  function mat4Perspective(fovyDeg, aspect, near, far) {
    const f = 1 / Math.tan((fovyDeg * Math.PI / 180) / 2);
    const nf = 1 / (near - far);
    return new Float32Array([
      f / Math.max(aspect, 0.01), 0, 0, 0,
      0, f, 0, 0,
      0, 0, (far + near) * nf, -1,
      0, 0, 2 * far * near * nf, 0,
    ]);
  }

  function mat4LookAt(eye, ctr, up) {
    let fx = ctr.x - eye.x, fy = ctr.y - eye.y, fz = ctr.z - eye.z;
    const fl = Math.hypot(fx, fy, fz) || 1;
    fx /= fl; fy /= fl; fz /= fl;
    let sx = fy * up.z - fz * up.y, sy = fz * up.x - fx * up.z, sz = fx * up.y - fy * up.x;
    const sl = Math.hypot(sx, sy, sz) || 1;
    sx /= sl; sy /= sl; sz /= sl;
    const ux = sy * fz - sz * fy, uy = sz * fx - sx * fz, uz = sx * fy - sy * fx;
    return new Float32Array([
      sx, ux, -fx, 0,
      sy, uy, -fy, 0,
      sz, uz, -fz, 0,
      -(sx * eye.x + sy * eye.y + sz * eye.z),
      -(ux * eye.x + uy * eye.y + uz * eye.z),
      (fx * eye.x + fy * eye.y + fz * eye.z),
      1,
    ]);
  }

  function mat4ModelTransform(tx, ty, tz, scale) {
    return new Float32Array([
      scale, 0, 0, 0,
      0, scale, 0, 0,
      0, 0, scale, 0,
      tx, ty, tz, 1,
    ]);
  }

  function project(mvp, p, w, h) {
    const x = mvp[0] * p.x + mvp[4] * p.y + mvp[8] * p.z + mvp[12];
    const y = mvp[1] * p.x + mvp[5] * p.y + mvp[9] * p.z + mvp[13];
    const z = mvp[2] * p.x + mvp[6] * p.y + mvp[10] * p.z + mvp[14];
    const cw = mvp[3] * p.x + mvp[7] * p.y + mvp[11] * p.z + mvp[15];
    if (cw <= 1e-5) return null;
    const nx = x / cw, ny = y / cw, nz = z / cw;
    return {
      sx: (nx * 0.5 + 0.5) * w,
      sy: (1 - (ny * 0.5 + 0.5)) * h,
      nz,
    };
  }

  function edgeControlPoint(e) {
    const mx = (e.x1 + e.x2) * 0.5;
    const my = (e.y1 + e.y2) * 0.5;
    const mz = (e.z1 + e.z2) * 0.5;
    if (e.fromAxis === 'Z' && e.toAxis === 'Z') {
      const arch = Math.max(4.5, Math.abs(e.z2 - e.z1) * 0.30);
      return { x: mx - arch * 0.75, y: my - arch * 0.75, z: mz };
    }
    if (e.fromAxis === 'Y' && e.toAxis === 'Y') {
      const arch = Math.max(4.5, Math.abs(e.y2 - e.y1) * 0.28);
      return { x: mx - arch * 0.55, y: my, z: mz + arch * 0.80 };
    }
    if (e.fromAxis === 'X' && e.toAxis === 'X') {
      const arch = Math.max(4.5, Math.abs(e.x2 - e.x1) * 0.28);
      return { x: mx, y: my - arch * 0.65, z: mz + arch * 0.70 };
    }
    if (e.relation === 'enables') {
      return { x: mx, y: my, z: mz + 10.0 };
    }
    return { x: mx, y: my, z: mz };
  }

  function quadBezier3D(p0, p1, p2, t) {
    const u = 1 - t;
    return {
      x: u * u * p0.x + 2 * u * t * p1.x + t * t * p2.x,
      y: u * u * p0.y + 2 * u * t * p1.y + t * t * p2.y,
      z: u * u * p0.z + 2 * u * t * p1.z + t * t * p2.z,
    };
  }

  // --- Smooth Camera Flight ---
  function flyTo(opts) {
    if (state.animId) cancelAnimationFrame(state.animId);
    const start = {
      yaw: state.yaw,
      pitch: state.pitch,
      radius: state.radius,
      tx: state.target.x,
      ty: state.target.y,
      tz: state.target.z,
    };
    const end = {
      yaw: opts.yaw !== undefined ? opts.yaw : start.yaw,
      pitch: opts.pitch !== undefined ? opts.pitch : start.pitch,
      radius: opts.radius !== undefined ? opts.radius : start.radius,
      tx: opts.target ? opts.target.x : start.tx,
      ty: opts.target ? opts.target.y : start.ty,
      tz: opts.target ? opts.target.z : start.tz,
    };
    // Shortest angular path for yaw
    let dy = ((end.yaw - start.yaw + 540) % 360) - 180;
    const t0 = performance.now();
    const dur = 340;
    function step(now) {
      const k = Math.min(1, (now - t0) / dur);
      const ease = 1 - Math.pow(1 - k, 3);
      state.yaw = start.yaw + dy * ease;
      state.pitch = start.pitch + (end.pitch - start.pitch) * ease;
      state.radius = start.radius + (end.radius - start.radius) * ease;
      state.target.x = start.tx + (end.tx - start.tx) * ease;
      state.target.y = start.ty + (end.ty - start.ty) * ease;
      state.target.z = start.tz + (end.tz - start.tz) * ease;
      draw();
      if (k < 1) state.animId = requestAnimationFrame(step);
      else state.animId = 0;
    }
    state.animId = requestAnimationFrame(step);
  }

  function applyPreset(name) {
    document.querySelectorAll('.preset-btn').forEach(b => {
      b.classList.toggle('pill-active', b.dataset.preset === name);
    });
    switch (name) {
      case 'iso': flyTo(DEFAULT_CAM); break;
      case 'zx': flyTo({ yaw: -90, pitch: 8, radius: 230, target: { x: 48, y: 48, z: 48 } }); break;
      case 'zy': flyTo({ yaw: 0, pitch: 8, radius: 230, target: { x: 48, y: 48, z: 48 } }); break;
      case 'xy': flyTo({ yaw: -90, pitch: 86, radius: 230, target: { x: 48, y: 48, z: 48 } }); break;
      case 'apex': flyTo({ yaw: -132, pitch: 20, radius: 165, target: { x: 74, y: 74, z: 74 } }); break;
    }
  }

  // --- WebGL Setup ---
  function initWebGL() {
    gl = glCanvas.getContext('webgl', { antialias: true, alpha: true }) ||
         glCanvas.getContext('experimental-webgl', { antialias: true, alpha: true });
    const badge = document.getElementById('glBadge');
    if (!gl) {
      badge.textContent = '2D Projected Fallback';
      useWebGL = false;
      return;
    }
    useWebGL = true;
    badge.textContent = 'WebGL (OpenGL ES 2.0)';

    function compile(type, src) {
      const sh = gl.createShader(type);
      gl.shaderSource(sh, src);
      gl.compileShader(sh);
      if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(sh));
      return sh;
    }
    function link(vsSrc, fsSrc) {
      const p = gl.createProgram();
      gl.attachShader(p, compile(gl.VERTEX_SHADER, vsSrc));
      gl.attachShader(p, compile(gl.FRAGMENT_SHADER, fsSrc));
      gl.linkProgram(p);
      if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p));
      return p;
    }

    progSolid = link(
      'attribute vec3 aPos; attribute vec3 aNorm; uniform mat4 uMVP; varying vec3 vNorm; void main(){ vNorm = aNorm; gl_Position = uMVP * vec4(aPos, 1.0); }',
      'precision mediump float; uniform vec4 uColor; varying vec3 vNorm; void main(){ vec3 n = normalize(vNorm); vec3 l = normalize(vec3(0.45, 0.55, 0.85)); float diff = max(dot(n, l), 0.0) * 0.65 + 0.35; gl_FragColor = vec4(uColor.rgb * diff, uColor.a); }'
    );
    progLine = link(
      'attribute vec3 aPos; attribute vec4 aCol; uniform mat4 uMVP; varying vec4 vCol; void main(){ vCol = aCol; gl_Position = uMVP * vec4(aPos, 1.0); }',
      'precision mediump float; varying vec4 vCol; void main(){ gl_FragColor = vCol; }'
    );

    // AGX GPU Showcase Shader 1: Iridescent Blinn-Phong + Fresnel procedural 3D Torus-Knot Core
    progShowcase = link(
      'attribute vec3 aPos; attribute vec3 aNorm; attribute float aParam;' +
      'uniform mat4 uMVP; uniform mat4 uModel; uniform float uTime;' +
      'varying vec3 vWorldPos; varying vec3 vWorldNorm; varying float vParam;' +
      'void main(){' +
      '  float pulse = 1.0 + 0.08 * sin(uTime * 2.4 + aParam * 18.8495);' +
      '  vec3 displaced = aPos + aNorm * (0.45 * sin(uTime * 3.1 + aParam * 31.4159));' +
      '  vec4 wp = uModel * vec4(displaced * pulse, 1.0);' +
      '  vWorldPos = wp.xyz;' +
      '  vWorldNorm = normalize((uModel * vec4(aNorm, 0.0)).xyz);' +
      '  vParam = aParam;' +
      '  gl_Position = uMVP * vec4(displaced * pulse, 1.0);' +
      '}',
      'precision mediump float;' +
      'uniform vec3 uEye; uniform float uTime;' +
      'varying vec3 vWorldPos; varying vec3 vWorldNorm; varying float vParam;' +
      'void main(){' +
      '  vec3 N = normalize(vWorldNorm);' +
      '  vec3 V = normalize(uEye - vWorldPos);' +
      '  vec3 L1 = normalize(vec3(0.55, 0.45, 0.85));' +
      '  vec3 L2 = normalize(vec3(-0.75, 0.65, 0.25));' +
      '  float d1 = max(dot(N, L1), 0.0);' +
      '  float d2 = max(dot(N, L2), 0.0);' +
      '  vec3 H1 = normalize(L1 + V);' +
      '  vec3 H2 = normalize(L2 + V);' +
      '  float spec = pow(max(dot(N, H1), 0.0), 42.0) * 0.95 + pow(max(dot(N, H2), 0.0), 28.0) * 0.55;' +
      '  float fres = pow(1.0 - max(dot(N, V), 0.0), 2.8);' +
      '  float phase = vParam * 6.28318 + uTime * 0.7;' +
      '  vec3 cA = vec3(0.16, 0.82, 0.98);' +
      '  vec3 cB = vec3(0.24, 0.90, 0.60);' +
      '  vec3 cC = vec3(0.68, 0.46, 0.98);' +
      '  vec3 base = mix(cA, cB, 0.5 + 0.5 * sin(phase));' +
      '  base = mix(base, cC, 0.35 + 0.35 * cos(phase * 1.5 - uTime * 0.4));' +
      '  vec3 col = base * (0.28 + 0.68 * d1 + 0.32 * d2) + vec3(0.92, 0.97, 1.0) * spec + vec3(0.35, 0.95, 0.85) * fres * 0.85;' +
      '  gl_FragColor = vec4(col, 0.94);' +
      '}'
    );

    // AGX GPU Showcase Shader 2: GPU-animated harmonic 3D particle galaxy
    progParticle = link(
      'attribute vec3 aSeed; attribute float aHue;' +
      'uniform mat4 uMVP; uniform float uTime; uniform float uPointScale;' +
      'varying float vHue; varying float vGlow;' +
      'void main(){' +
      '  float ang = aSeed.x + uTime * (0.18 + aSeed.z * 0.32);' +
      '  float rad = 28.0 + aSeed.y * 52.0 + 6.0 * sin(uTime * 1.2 + aSeed.x * 3.0);' +
      '  float elev = 48.0 + 34.0 * sin(aSeed.x * 2.0 + uTime * 0.45 + aSeed.y * 5.0);' +
      '  vec3 p = vec3(48.0 + rad * cos(ang), 48.0 + rad * sin(ang), elev);' +
      '  vec4 clip = uMVP * vec4(p, 1.0);' +
      '  gl_Position = clip;' +
      '  gl_PointSize = clamp((uPointScale * (1.2 + aSeed.z * 1.6)) / max(clip.w * 0.012, 0.6), 1.5, 9.0);' +
      '  vHue = aHue;' +
      '  vGlow = 0.45 + 0.55 * sin(uTime * 2.2 + aSeed.x * 7.0);' +
      '}',
      'precision mediump float;' +
      'varying float vHue; varying float vGlow;' +
      'void main(){' +
      '  vec2 uv = gl_PointCoord - vec2(0.5);' +
      '  float d = dot(uv, uv);' +
      '  if (d > 0.25) discard;' +
      '  float falloff = pow(1.0 - d * 4.0, 1.8);' +
      '  vec3 c1 = vec3(0.16, 0.84, 0.98);' +
      '  vec3 c2 = vec3(0.24, 0.92, 0.62);' +
      '  vec3 c3 = vec3(0.76, 0.52, 1.00);' +
      '  vec3 col = vHue < 0.5 ? mix(c1, c2, vHue * 2.0) : mix(c2, c3, (vHue - 0.5) * 2.0);' +
      '  gl_FragColor = vec4(col * (0.8 + 0.5 * vGlow), falloff * 0.68);' +
      '}'
    );

    const dbg = gl.getExtension('WEBGL_debug_renderer_info');
    if (dbg) {
      const r = gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL);
      if (r) gpuRendererLabel = String(r).replace(/^ANGLE \((.*)\)$/, '$1');
    }

    // Z-UP octahedron
    const top = [0, 0, 1], bot = [0, 0, -1], px = [1, 0, 0], nx = [-1, 0, 0], py = [0, 1, 0], ny = [0, -1, 0];
    const tris = [
      [top, ny, px], [top, px, py], [top, py, nx], [top, nx, ny],
      [bot, px, ny], [bot, py, px], [bot, nx, py], [bot, ny, nx],
    ];
    const pos = [], norm = [];
    for (const [a, b, c] of tris) {
      const ux = b[0] - a[0], uy = b[1] - a[1], uz = b[2] - a[2];
      const vx = c[0] - a[0], vy = c[1] - a[1], vz = c[2] - a[2];
      let nxv = uy * vz - uz * vy, nyv = uz * vx - ux * vz, nzv = ux * vy - uy * vx;
      const nl = Math.hypot(nxv, nyv, nzv) || 1;
      nxv /= nl; nyv /= nl; nzv /= nl;
      for (const p of [a, b, c]) {
        pos.push(p[0], p[1], p[2]);
        norm.push(nxv, nyv, nzv);
      }
    }
    const posBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, posBuf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(pos), gl.STATIC_DRAW);

    const normBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, normBuf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(norm), gl.STATIC_DRAW);

    // Translucent unit box [0..1]^3
    const bPos = new Float32Array([
      0,0,1, 1,0,1, 1,1,1,  0,0,1, 1,1,1, 0,1,1,
      1,0,0, 1,1,0, 1,1,1,  1,0,0, 1,1,1, 1,0,1,
      0,1,0, 1,1,0, 1,1,1,  0,1,0, 1,1,1, 0,1,1,
      0,0,0, 1,0,0, 1,0,1,  0,0,0, 1,0,1, 0,0,1,
      0,0,0, 0,0,1, 0,1,1,  0,0,0, 0,1,1, 0,1,0,
    ]);
    const bNorm = new Float32Array([
      0,0,1, 0,0,1, 0,0,1,  0,0,1, 0,0,1, 0,0,1,
      1,0,0, 1,0,0, 1,0,0,  1,0,0, 1,0,0, 1,0,0,
      0,1,0, 0,1,0, 0,1,0,  0,1,0, 0,1,0, 0,1,0,
      0,-1,0,0,-1,0,0,-1,0, 0,-1,0,0,-1,0,0,-1,0,
      -1,0,0,-1,0,0,-1,0,0, -1,0,0,-1,0,0,-1,0,0,
    ]);
    const boxPosBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, boxPosBuf);
    gl.bufferData(gl.ARRAY_BUFFER, bPos, gl.STATIC_DRAW);
    const boxNormBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, boxNormBuf);
    gl.bufferData(gl.ARRAY_BUFFER, bNorm, gl.STATIC_DRAW);

    const lineBuf = gl.createBuffer();
    octaBuffers = { posBuf, normBuf, count: 24, boxPosBuf, boxNormBuf, boxCount: 30, lineBuf };
    rebuildShowcaseBuffers(state.gpuLoad);
  }

  function rebuildShowcaseBuffers(loadMult) {
    if (!gl) return;
    if (showcaseBuffers) {
      gl.deleteBuffer(showcaseBuffers.knotPos);
      gl.deleteBuffer(showcaseBuffers.knotNorm);
      gl.deleteBuffer(showcaseBuffers.knotParam);
      gl.deleteBuffer(showcaseBuffers.partBuf);
    }
    const segU = loadMult >= 16 ? 256 : (loadMult >= 4 ? 144 : 84);
    const segV = loadMult >= 16 ? 32 : (loadMult >= 4 ? 20 : 12);
    const p = 3, q = 5, majorR = 12.5, minorR = 4.6, tubeR = 2.05;
    function knotCenter(u) {
      const r = majorR + minorR * Math.cos(q * u);
      return [r * Math.cos(p * u), r * Math.sin(p * u), minorR * Math.sin(q * u) * 1.35];
    }
    function knotFrame(u) {
      const du = 0.002;
      const c = knotCenter(u), c2 = knotCenter(u + du);
      let tx = c2[0] - c[0], ty = c2[1] - c[1], tz = c2[2] - c[2];
      const tl = Math.hypot(tx, ty, tz) || 1; tx /= tl; ty /= tl; tz /= tl;
      let bx = ty * 0 - tz * 0 + (ty * 1 - tz * 0), by = tz * 0 - tx * 1, bz = tx * 0 - ty * 0;
      // Use radial reference to keep frame twist-free
      bx = c[0]; by = c[1]; bz = c[2];
      let nx = by * tz - bz * ty, ny = bz * tx - bx * tz, nz = bx * ty - by * tx;
      const nl = Math.hypot(nx, ny, nz) || 1; nx /= nl; ny /= nl; nz /= nl;
      let ox = ty * nz - tz * ny, oy = tz * nx - tx * nz, oz = tx * ny - ty * nx;
      const ol = Math.hypot(ox, oy, oz) || 1; ox /= ol; oy /= ol; oz /= ol;
      return { c, n: [nx, ny, nz], b: [ox, oy, oz] };
    }
    const ringPts = [], ringNorms = [];
    for (let i = 0; i <= segU; i++) {
      const u = (i / segU) * Math.PI * 2;
      const f = knotFrame(u);
      const pts = [], nms = [];
      for (let j = 0; j <= segV; j++) {
        const v = (j / segV) * Math.PI * 2;
        const cv = Math.cos(v), sv = Math.sin(v);
        const nx = f.n[0] * cv + f.b[0] * sv;
        const ny = f.n[1] * cv + f.b[1] * sv;
        const nz = f.n[2] * cv + f.b[2] * sv;
        pts.push([f.c[0] + nx * tubeR, f.c[1] + ny * tubeR, f.c[2] + nz * tubeR]);
        nms.push([nx, ny, nz]);
      }
      ringPts.push(pts);
      ringNorms.push(nms);
    }
    const kPos = [], kNorm = [], kParam = [];
    for (let i = 0; i < segU; i++) {
      const u0 = i / segU, u1 = (i + 1) / segU;
      for (let j = 0; j < segV; j++) {
        const a = ringPts[i][j], b = ringPts[i + 1][j], c = ringPts[i + 1][j + 1], d = ringPts[i][j + 1];
        const na = ringNorms[i][j], nb = ringNorms[i + 1][j], nc = ringNorms[i + 1][j + 1], nd = ringNorms[i][j + 1];
        for (const [pt, nm, pr] of [[a,na,u0],[b,nb,u1],[c,nc,u1],[a,na,u0],[c,nc,u1],[d,nd,u0]]) {
          kPos.push(pt[0], pt[1], pt[2]);
          kNorm.push(nm[0], nm[1], nm[2]);
          kParam.push(pr);
        }
      }
    }
    const knotPos = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, knotPos);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(kPos), gl.STATIC_DRAW);
    const knotNorm = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, knotNorm);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(kNorm), gl.STATIC_DRAW);
    const knotParam = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, knotParam);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(kParam), gl.STATIC_DRAW);

    const partCount = loadMult >= 16 ? 16384 : (loadMult >= 4 ? 8192 : 2048);
    const pData = new Float32Array(partCount * 4);
    let seed = 0x13579bdf;
    function rand01() {
      seed = (seed * 1664525 + 1013904223) >>> 0;
      return seed / 4294967296;
    }
    for (let i = 0; i < partCount; i++) {
      pData[i * 4 + 0] = rand01() * Math.PI * 2;
      pData[i * 4 + 1] = rand01();
      pData[i * 4 + 2] = rand01();
      pData[i * 4 + 3] = rand01();
    }
    const partBuf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, partBuf);
    gl.bufferData(gl.ARRAY_BUFFER, pData, gl.STATIC_DRAW);

    showcaseBuffers = {
      knotPos, knotNorm, knotParam,
      knotVerts: kPos.length / 3,
      knotTris: kPos.length / 9,
      partBuf, partCount,
    };
  }

  function mat4RotTranslate(tx, ty, tz, rx, ry, rz) {
    const cx = Math.cos(rx), sx = Math.sin(rx);
    const cy = Math.cos(ry), sy = Math.sin(ry);
    const cz = Math.cos(rz), sz = Math.sin(rz);
    return new Float32Array([
      cy*cz,                 cy*sz,                 -sy,    0,
      sx*sy*cz - cx*sz,      sx*sy*sz + cx*cz,      sx*cy,  0,
      cx*sy*cz + sx*sz,      cx*sy*sz - sx*cz,      cx*cy,  0,
      tx,                    ty,                    tz,     1,
    ]);
  }

  function themeColors() {
    const cs = getComputedStyle(document.documentElement);
    const isLight = document.documentElement.classList.contains('light');
    return {
      isLight,
      bg: isLight ? [0.96, 0.97, 0.99, 1] : [0.06, 0.07, 0.11, 1],
      grid: isLight ? [0.72, 0.76, 0.85, 0.55] : [0.20, 0.25, 0.37, 0.55],
      cube: isLight ? [0.56, 0.62, 0.74, 0.45] : [0.28, 0.34, 0.49, 0.48],
      text: (cs.getPropertyValue('--foreground') || (isLight ? '#111827' : '#eef2ff')).trim(),
      muted: (cs.getPropertyValue('--muted-foreground') || (isLight ? '#4b5563' : '#9aa5c4')).trim(),
      pillBg: isLight ? 'rgba(255,255,255,0.92)' : 'rgba(15,18,28,0.90)',
      pillBorder: isLight ? 'rgba(148,163,184,0.55)' : 'rgba(71,85,105,0.65)',
    };
  }

  function nodeVisible(n) {
    if (n.axis === 'EXCLUDED') return state.showExcluded;
    if (state.statusFilter !== 'all' && n.status !== state.statusFilter) return false;
    return true;
  }

  function isFocusedEdge(e) {
    const focusId = state.hoveredId || state.selectedId;
    return focusId && (e.fromId === focusId || e.toId === focusId);
  }

  function edgeVisible(e) {
    if (e.relation === 'progression') return true;
    if (isFocusedEdge(e)) return true; // always reveal full dependency chain of selected/hovered node
    if (e.relation === 'enables') return state.showCross;
    if (e.fromAxis === 'Z' && e.toAxis === 'Z') return state.showZDeps;
    if ((e.fromAxis === 'X' && e.toAxis === 'X') || (e.fromAxis === 'Y' && e.toAxis === 'Y')) return state.showXYDeps;
    return state.showCross;
  }

  function buildLineData(tc) {
    const verts = [];
    const cols = [];
    function seg(x1, y1, z1, x2, y2, z2, c) {
      verts.push(x1, y1, z1, x2, y2, z2);
      cols.push(c[0], c[1], c[2], c[3], c[0], c[1], c[2], c[3]);
    }
    // Z-UP floor grid on X-Y plane (Z = 0)
    for (let i = 0; i <= 100; i += 20) {
      seg(i, 0, 0, i, 100, 0, tc.grid);
      seg(0, i, 0, 100, i, 0, tc.grid);
    }
    // Outer cube edges
    const cube = [
      [0,0,100, 100,0,100], [100,0,100, 100,100,100], [100,100,100, 0,100,100], [0,100,100, 0,0,100],
      [100,0,0, 100,0,100], [100,100,0, 100,100,100], [0,100,0, 0,100,100],
    ];
    for (const c of cube) seg(c[0], c[1], c[2], c[3], c[4], c[5], tc.cube);

    // Axes X (cyan), Y (violet), Z (emerald)
    seg(0, 0, 0, 106, 0, 0, [0.16, 0.78, 0.96, 1]);
    seg(0, 0, 0, 0, 106, 0, [0.68, 0.46, 0.98, 1]);
    seg(0, 0, 0, 0, 0, 106, [0.24, 0.86, 0.58, 1]);

    // Excluded insecure zone line at Y = -14, Z = 0
    if (state.showExcluded) {
      seg(0, -14, 0, 100, -14, 0, [0.94, 0.32, 0.38, 0.75]);
      seg(0, 0, 0, 0, -14, 0, [0.94, 0.32, 0.38, 0.55]);
    }

    // Verified Frontier wireframe
    if (state.showFrontier && MODEL.verifiedFrontier) {
      const fx = MODEL.verifiedFrontier.x, fy = MODEL.verifiedFrontier.y, fz = MODEL.verifiedFrontier.z;
      const fc = [0.24, 0.86, 0.58, 0.85];
      const fbox = [
        [0,0,0, fx,0,0], [fx,0,0, fx,fy,0], [fx,fy,0, 0,fy,0], [0,fy,0, 0,0,0],
        [0,0,fz, fx,0,fz], [fx,0,fz, fx,fy,fz], [fx,fy,fz, 0,fy,fz], [0,fy,fz, 0,0,fz],
        [0,0,0, 0,0,fz], [fx,0,0, fx,0,fz], [fx,fy,0, fx,fy,fz], [0,fy,0, 0,fy,fz],
      ];
      for (const b of fbox) seg(b[0], b[1], b[2], b[3], b[4], b[5], fc);
    }

    // Curved 3D Bézier edges from SQLite v_opengl_edges
    for (const e of MODEL.edges) {
      if (!edgeVisible(e)) continue;
      let c = [0.35, 0.72, 0.95, 0.40];
      if (e.relation === 'progression') c = [0.98, 0.78, 0.25, 0.98];
      else if (e.fromAxis === 'Z' && e.toAxis === 'Z') c = [0.24, 0.86, 0.58, 0.75];
      else if (e.fromAxis === 'Y' && e.toAxis === 'Y') c = [0.68, 0.46, 0.98, 0.75];
      else if (e.fromAxis === 'X' && e.toAxis === 'X') c = [0.16, 0.78, 0.96, 0.75];
      if (isFocusedEdge(e)) {
        c = [1.0, 0.88, 0.30, 1.0];
      }
      const p0 = { x: e.x1, y: e.y1, z: e.z1 };
      const p1 = edgeControlPoint(e);
      const p2 = { x: e.x2, y: e.y2, z: e.z2 };
      const segs = 10;
      let prev = p0;
      for (let i = 1; i <= segs; i++) {
        const cur = quadBezier3D(p0, p1, p2, i / segs);
        seg(prev.x, prev.y, prev.z, cur.x, cur.y, cur.z, c);
        prev = cur;
      }
    }

    return { verts: new Float32Array(verts), cols: new Float32Array(cols), count: verts.length / 3 };
  }

  function resizeCanvases() {
    const wrap = document.getElementById('canvasWrap');
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const w = Math.max(300, wrap.clientWidth);
    const h = Math.max(340, wrap.clientHeight);
    if (glCanvas.width !== Math.floor(w * dpr) || glCanvas.height !== Math.floor(h * dpr)) {
      glCanvas.width = Math.floor(w * dpr);
      glCanvas.height = Math.floor(h * dpr);
      overlay.width = Math.floor(w * dpr);
      overlay.height = Math.floor(h * dpr);
    }
    return { w, h, dpr };
  }

  function drawCompass(viewMat) {
    const cw = compassCanvas.width, ch = compassCanvas.height;
    const cx = cw / 2, cy = ch / 2;
    const tc = themeColors();
    compassCtx.clearRect(0, 0, cw, ch);

    const axes = [
      { label: 'X', vx: viewMat[0], vy: viewMat[1], vz: viewMat[2], col: '#29c7f5' },
      { label: 'Y', vx: viewMat[4], vy: viewMat[5], vz: viewMat[6], col: '#ae75fa' },
      { label: 'Z', vx: viewMat[8], vy: viewMat[9], vz: viewMat[10], col: '#3ddc94' },
    ];
    axes.sort((a, b) => a.vz - b.vz);
    for (const a of axes) {
      const ex = cx + a.vx * 26;
      const ey = cy - a.vy * 26;
      compassCtx.strokeStyle = a.col;
      compassCtx.lineWidth = 2.4;
      compassCtx.beginPath();
      compassCtx.moveTo(cx, cy);
      compassCtx.lineTo(ex, ey);
      compassCtx.stroke();
      compassCtx.fillStyle = a.col;
      compassCtx.beginPath();
      compassCtx.arc(ex, ey, 8, 0, Math.PI * 2);
      compassCtx.fill();
      compassCtx.fillStyle = tc.isLight ? '#ffffff' : '#0b0e16';
      compassCtx.font = '700 10px ui-sans-serif, system-ui, sans-serif';
      compassCtx.textAlign = 'center';
      compassCtx.textBaseline = 'middle';
      compassCtx.fillText(a.label, ex, ey + 0.5);
    }
    compassCtx.textAlign = 'left';
    compassCtx.textBaseline = 'alphabetic';
  }

  function draw() {
    const { w, h, dpr } = resizeCanvases();
    const tc = themeColors();

    const yawR = state.yaw * Math.PI / 180;
    const pitchR = state.pitch * Math.PI / 180;
    const cp = Math.cos(pitchR);
    const eye = {
      x: state.target.x + state.radius * cp * Math.cos(yawR),
      y: state.target.y + state.radius * cp * Math.sin(yawR),
      z: state.target.z + state.radius * Math.sin(pitchR),
    };
    const proj = mat4Perspective(42, w / h, 1, 900);
    const view = mat4LookAt(eye, state.target, { x: 0, y: 0, z: 1 });
    const vp = mat4Mul(proj, view);
    state.lastMVP = vp;

    drawCompass(view);

    if (useWebGL && gl) {
      gl.viewport(0, 0, glCanvas.width, glCanvas.height);
      gl.clearColor(tc.bg[0], tc.bg[1], tc.bg[2], tc.bg[3]);
      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
      gl.enable(gl.DEPTH_TEST);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);

      // 1. Draw lines (grid, cube, axes, curved Bézier edges)
      const ld = buildLineData(tc);
      gl.useProgram(progLine);
      gl.uniformMatrix4fv(gl.getUniformLocation(progLine, 'uMVP'), false, vp);

      const posLocL = gl.getAttribLocation(progLine, 'aPos');
      const colLocL = gl.getAttribLocation(progLine, 'aCol');
      const interleaved = new Float32Array(ld.count * 7);
      for (let i = 0; i < ld.count; i++) {
        interleaved[i * 7 + 0] = ld.verts[i * 3 + 0];
        interleaved[i * 7 + 1] = ld.verts[i * 3 + 1];
        interleaved[i * 7 + 2] = ld.verts[i * 3 + 2];
        interleaved[i * 7 + 3] = ld.cols[i * 4 + 0];
        interleaved[i * 7 + 4] = ld.cols[i * 4 + 1];
        interleaved[i * 7 + 5] = ld.cols[i * 4 + 2];
        interleaved[i * 7 + 6] = ld.cols[i * 4 + 3];
      }
      gl.bindBuffer(gl.ARRAY_BUFFER, octaBuffers.lineBuf);
      gl.bufferData(gl.ARRAY_BUFFER, interleaved, gl.DYNAMIC_DRAW);
      gl.enableVertexAttribArray(posLocL);
      gl.vertexAttribPointer(posLocL, 3, gl.FLOAT, false, 28, 0);
      gl.enableVertexAttribArray(colLocL);
      gl.vertexAttribPointer(colLocL, 4, gl.FLOAT, false, 28, 12);
      gl.drawArrays(gl.LINES, 0, ld.count);

      // 2. Draw 3D milestone octahedra underneath logo badges
      gl.useProgram(progSolid);
      const posLocS = gl.getAttribLocation(progSolid, 'aPos');
      const normLocS = gl.getAttribLocation(progSolid, 'aNorm');
      const mvpLocS = gl.getUniformLocation(progSolid, 'uMVP');
      const colLocS = gl.getUniformLocation(progSolid, 'uColor');

      gl.bindBuffer(gl.ARRAY_BUFFER, octaBuffers.posBuf);
      gl.enableVertexAttribArray(posLocS);
      gl.vertexAttribPointer(posLocS, 3, gl.FLOAT, false, 0, 0);
      gl.bindBuffer(gl.ARRAY_BUFFER, octaBuffers.normBuf);
      gl.enableVertexAttribArray(normLocS);
      gl.vertexAttribPointer(normLocS, 3, gl.FLOAT, false, 0, 0);

      for (const n of MODEL.milestones) {
        if (!nodeVisible(n)) continue;
        let s = n.axis === 'XYZ' ? 2.4 : 1.5;
        if (n.id === state.selectedId || n.id === state.hoveredId) s *= 1.35;
        const mvp = mat4Mul(vp, mat4ModelTransform(n.x, n.y, n.z, s));
        gl.uniformMatrix4fv(mvpLocS, false, mvp);
        gl.uniform4f(colLocS, n.r, n.g, n.b, 0.85);
        gl.drawArrays(gl.TRIANGLES, 0, octaBuffers.count);
      }

      // 3b. AGX GPU Showcase: Iridescent Blinn-Phong 3D Torus-Knot + GPU Particle Galaxy
      if (state.gpuShowcase && showcaseBuffers && progShowcase && progParticle) {
        const tSec = performance.now() * 0.001;
        const cx = MODEL.verifiedFrontier ? MODEL.verifiedFrontier.x * 0.52 : 44;
        const cy = MODEL.verifiedFrontier ? MODEL.verifiedFrontier.y * 0.52 : 44;
        const cz = MODEL.verifiedFrontier ? MODEL.verifiedFrontier.z * 0.58 : 48;
        const modelM = mat4RotTranslate(cx, cy, cz, tSec * 0.55, tSec * 0.35, tSec * 0.45);
        const mvpK = mat4Mul(vp, modelM);

        gl.useProgram(progShowcase);
        const pLoc = gl.getAttribLocation(progShowcase, 'aPos');
        const nLoc = gl.getAttribLocation(progShowcase, 'aNorm');
        const prLoc = gl.getAttribLocation(progShowcase, 'aParam');
        gl.bindBuffer(gl.ARRAY_BUFFER, showcaseBuffers.knotPos);
        gl.enableVertexAttribArray(pLoc);
        gl.vertexAttribPointer(pLoc, 3, gl.FLOAT, false, 0, 0);
        gl.bindBuffer(gl.ARRAY_BUFFER, showcaseBuffers.knotNorm);
        gl.enableVertexAttribArray(nLoc);
        gl.vertexAttribPointer(nLoc, 3, gl.FLOAT, false, 0, 0);
        gl.bindBuffer(gl.ARRAY_BUFFER, showcaseBuffers.knotParam);
        gl.enableVertexAttribArray(prLoc);
        gl.vertexAttribPointer(prLoc, 1, gl.FLOAT, false, 0, 0);
        gl.uniformMatrix4fv(gl.getUniformLocation(progShowcase, 'uMVP'), false, mvpK);
        gl.uniformMatrix4fv(gl.getUniformLocation(progShowcase, 'uModel'), false, modelM);
        gl.uniform3f(gl.getUniformLocation(progShowcase, 'uEye'), eye.x, eye.y, eye.z);
        gl.uniform1f(gl.getUniformLocation(progShowcase, 'uTime'), tSec);
        gl.drawArrays(gl.TRIANGLES, 0, showcaseBuffers.knotVerts);
        gl.disableVertexAttribArray(prLoc);

        gl.useProgram(progParticle);
        gl.depthMask(false);
        gl.blendFunc(gl.SRC_ALPHA, gl.ONE);
        const sLoc = gl.getAttribLocation(progParticle, 'aSeed');
        const hLoc = gl.getAttribLocation(progParticle, 'aHue');
        gl.bindBuffer(gl.ARRAY_BUFFER, showcaseBuffers.partBuf);
        gl.enableVertexAttribArray(sLoc);
        gl.vertexAttribPointer(sLoc, 3, gl.FLOAT, false, 16, 0);
        gl.enableVertexAttribArray(hLoc);
        gl.vertexAttribPointer(hLoc, 1, gl.FLOAT, false, 16, 12);
        gl.uniformMatrix4fv(gl.getUniformLocation(progParticle, 'uMVP'), false, vp);
        gl.uniform1f(gl.getUniformLocation(progParticle, 'uTime'), tSec);
        gl.uniform1f(gl.getUniformLocation(progParticle, 'uPointScale'), 4.2 * dpr);
        gl.drawArrays(gl.POINTS, 0, showcaseBuffers.partCount);
        gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA);
        gl.depthMask(true);
      }

      // 3. Draw translucent frontier box
      if (state.showFrontier && MODEL.verifiedFrontier) {
        const f = MODEL.verifiedFrontier;
        const boxM = new Float32Array([
          f.x, 0, 0, 0,
          0, f.y, 0, 0,
          0, 0, f.z, 0,
          0, 0, 0, 1,
        ]);
        gl.depthMask(false);
        gl.bindBuffer(gl.ARRAY_BUFFER, octaBuffers.boxPosBuf);
        gl.vertexAttribPointer(posLocS, 3, gl.FLOAT, false, 0, 0);
        gl.bindBuffer(gl.ARRAY_BUFFER, octaBuffers.boxNormBuf);
        gl.vertexAttribPointer(normLocS, 3, gl.FLOAT, false, 0, 0);
        gl.uniformMatrix4fv(mvpLocS, false, mat4Mul(vp, boxM));
        gl.uniform4f(colLocS, 0.24, 0.86, 0.58, 0.11);
        gl.drawArrays(gl.TRIANGLES, 0, octaBuffers.boxCount);
        gl.depthMask(true);
      }
    }

    // 4. 2D Projected Overlay: Arrowheads, Tech Logo Badges & Crisp Pill Labels
    ctx2d.save();
    ctx2d.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx2d.clearRect(0, 0, w, h);

    if (!useWebGL) {
      ctx2d.fillStyle = tc.isLight ? '#f5f7fb' : '#0f121c';
      ctx2d.fillRect(0, 0, w, h);
    }

    // Arrowheads at end of curved Bézier edges
    for (const e of MODEL.edges) {
      if (!edgeVisible(e)) continue;
      if (e.relation !== 'requires' && e.relation !== 'progression') continue;
      const p0 = { x: e.x1, y: e.y1, z: e.z1 };
      const cp1 = edgeControlPoint(e);
      const p2 = { x: e.x2, y: e.y2, z: e.z2 };
      const pNear = quadBezier3D(p0, cp1, p2, 0.85);
      const s1 = project(vp, pNear, w, h);
      const s2 = project(vp, p2, w, h);
      if (!s1 || !s2) continue;
      const dx = s2.sx - s1.sx, dy = s2.sy - s1.sy;
      const len = Math.hypot(dx, dy);
      if (len < 6) continue;
      const ux = dx / len, uy = dy / len;
      const ax = s2.sx - ux * 15, ay = s2.sy - uy * 15;
      ctx2d.fillStyle = isFocusedEdge(e) ? '#ffd644' :
        (e.relation === 'progression' ? '#fac740' :
         (e.fromAxis === 'Z' ? 'rgba(61,220,148,0.88)' :
          e.fromAxis === 'Y' ? 'rgba(174,117,250,0.88)' : 'rgba(41,199,245,0.88)'));
      ctx2d.beginPath();
      ctx2d.moveTo(s2.sx - ux * 10, s2.sy - uy * 10);
      ctx2d.lineTo(ax - uy * 4, ay + ux * 4);
      ctx2d.lineTo(ax + uy * 4, ay - ux * 4);
      ctx2d.closePath();
      ctx2d.fill();
    }

    // Project all visible nodes back-to-front
    const projected = [];
    for (const n of MODEL.milestones) {
      if (!nodeVisible(n)) continue;
      const p = project(vp, { x: n.x, y: n.y, z: n.z }, w, h);
      if (!p) continue;
      projected.push({ n, sx: p.sx, sy: p.sy, nz: p.nz });
    }
    projected.sort((a, b) => b.nz - a.nz);
    state.projectedNodes = projected;

    // Draw circular Tech Logo badges on every 3D node
    for (const item of projected) {
      const { n, sx, sy } = item;
      const isSelected = n.id === state.selectedId;
      const isHovered = n.id === state.hoveredId;
      const r = (n.axis === 'XYZ' || isSelected || isHovered) ? 13 : 10.5;
      const ringCol = isSelected ? '#fac740' : (isHovered ? '#ffffff' : statusBadgeColor(n.status));

      ctx2d.save();
      ctx2d.beginPath();
      ctx2d.arc(sx, sy, r + 1.5, 0, Math.PI * 2);
      ctx2d.fillStyle = tc.isLight ? 'rgba(255,255,255,0.94)' : 'rgba(15,18,28,0.92)';
      ctx2d.fill();
      ctx2d.lineWidth = (isSelected || isHovered) ? 2.5 : 1.8;
      ctx2d.strokeStyle = ringCol;
      ctx2d.stroke();

      const img = logoImages[n.logoKey];
      if (img && img.complete && img.naturalWidth > 0) {
        ctx2d.beginPath();
        ctx2d.arc(sx, sy, r - 1.5, 0, Math.PI * 2);
        ctx2d.clip();
        const sz = (r - 1.5) * 2;
        ctx2d.drawImage(img, sx - sz / 2, sy - sz / 2, sz, sz);
      } else {
        ctx2d.fillStyle = ringCol;
        ctx2d.beginPath();
        ctx2d.arc(sx, sy, r * 0.45, 0, Math.PI * 2);
        ctx2d.fill();
      }
      ctx2d.restore();
    }

    // Subtle percentage ticks along Z, Y, X
    ctx2d.font = '600 10px ui-monospace, monospace';
    ctx2d.fillStyle = tc.muted;
    for (const pct of [20, 40, 60, 80, 100]) {
      const pz = project(vp, { x: -3, y: -3, z: pct }, w, h);
      if (pz) ctx2d.fillText(pct + '%', pz.sx - 24, pz.sy + 3);
    }

    // Axis endpoint banners
    ctx2d.font = '700 12px ui-sans-serif, system-ui, sans-serif';
    const axDefs = [
      { p: { x: 108, y: 0, z: 0 }, label: 'X: 100% MIME (Google Meet)', col: '#29c7f5' },
      { p: { x: 0, y: 108, z: 0 }, label: 'Y: 100% Secure Protocols', col: '#ae75fa' },
      { p: { x: 0, y: 0, z: 108 }, label: 'Z: 100% Apple Silicon (m1n1 Replaced + GPU/NPU)', col: '#3ddc94' },
    ];
    for (const ax of axDefs) {
      const pr = project(vp, ax.p, w, h);
      if (!pr) continue;
      const tw = ctx2d.measureText(ax.label).width;
      const bx = Math.min(Math.max(8, pr.sx + 8), w - tw - 18);
      const by = Math.min(Math.max(22, pr.sy), h - 14);
      drawPill(ctx2d, bx, by, ax.label, tc.pillBg, ax.col, ax.col);
    }

    // Crisp pill labels with collision avoidance
    if (state.labelDensity !== 'icons') {
      ctx2d.font = '600 11.5px ui-sans-serif, system-ui, sans-serif';
      const placed = [];
      const keyIds = new Set([
        'z01_el2_mmu', 'z04_smp_10core', 'z06_dart_sart_rtkit', 'z09_pcie_wifi_bt',
        'z12_dcp_iomfb', 'z15_agx_gpu', 'z16_ane_npu', 'z17_replace_m1n1',
        'y01_arp_ip_icmp', 'y07_ssh_sftp', 'y08_quic_gooutside', 'y09_bluetooth', 'y15_s3_sigv4', 'y17_webrtc',
        'x01_plain_text', 'x04_sqlite3', 'x08_html5_basic', 'x10_pdf', 'x14_wasm_js', 'x17_google_meet',
        'ex_telnet', 'ex_ftp', 'ex_smbv1',
      ]);
      for (let i = projected.length - 1; i >= 0; i--) {
        const item = projected[i];
        const { n, sx, sy } = item;
        const mustShow = n.id === state.selectedId || n.id === state.hoveredId || n.axis === 'XYZ';
        const inRegion = state.radius < 155 && Math.hypot(n.x - state.target.x, n.y - state.target.y, n.z - state.target.z) < 28;
        if (state.labelDensity === 'clean' && !mustShow && !keyIds.has(n.id) && !inRegion) continue;

        const txt = n.shortLabel + (n.axis !== 'EXCLUDED' ? ' ' + Math.round(n.pct) + '%' : '');
        const tw = ctx2d.measureText(txt).width;
        const padX = 6, boxH = 18;
        let lx = sx + 16, ly = sy + 4;
        if (n.axis === 'Z') lx = sx + 16;
        if (lx + tw + padX * 2 > w - 12) lx = sx - tw - padX * 2 - 16;
        if (lx < 6 || ly < 20 || ly > h - 8) continue;

        const rectBox = { x1: lx - 2, y1: ly - 13, x2: lx + tw + padX * 2, y2: ly + 5 };
        let overlap = false;
        if (!mustShow) {
          for (const b of placed) {
            if (rectBox.x1 < b.x2 && rectBox.x2 > b.x1 && rectBox.y1 < b.y2 && rectBox.y2 > b.y1) {
              overlap = true;
              break;
            }
          }
        }
        if (overlap) continue;
        placed.push(rectBox);

        const col = n.axis === 'XYZ' ? '#fac740' : (n.axis === 'EXCLUDED' ? '#f05261' : tc.text);
        const borderCol = (n.id === state.selectedId) ? '#fac740' : tc.pillBorder;
        drawPill(ctx2d, lx, ly, txt, tc.pillBg, borderCol, col, boxH, padX);
      }
    }
    ctx2d.restore();
  }

  function drawPill(ctx, x, y, text, bg, border, fg, h = 19, padX = 7) {
    const tw = ctx.measureText(text).width;
    const rx = x, ry = y - h + 5, rw = tw + padX * 2, rh = h, r = 5;
    ctx.beginPath();
    ctx.moveTo(rx + r, ry);
    ctx.lineTo(rx + rw - r, ry);
    ctx.quadraticCurveTo(rx + rw, ry, rx + rw, ry + r);
    ctx.lineTo(rx + rw, ry + rh - r);
    ctx.quadraticCurveTo(rx + rw, ry + rh, rx + rw - r, ry + rh);
    ctx.lineTo(rx + r, ry + rh);
    ctx.quadraticCurveTo(rx, ry + rh, rx, ry + rh - r);
    ctx.lineTo(rx, ry + r);
    ctx.quadraticCurveTo(rx, ry, rx + r, ry);
    ctx.closePath();
    ctx.fillStyle = bg;
    ctx.fill();
    ctx.lineWidth = 1;
    ctx.strokeStyle = border;
    ctx.stroke();
    ctx.fillStyle = fg;
    ctx.fillText(text, x + padX, y);
  }

  // --- Interaction: Mouse, Touch, Keyboard, On-Screen Pad ---
  function pickNode(clientX, clientY) {
    const rect = glCanvas.getBoundingClientRect();
    const mx = clientX - rect.left, my = clientY - rect.top;
    let best = null, bestD = 22;
    for (const item of state.projectedNodes) {
      const d = Math.hypot(item.sx - mx, item.sy - my);
      if (d < bestD) { bestD = d; best = item.n; }
    }
    return { node: best, mx, my };
  }

  glCanvas.addEventListener('contextmenu', e => e.preventDefault());
  glCanvas.addEventListener('mousedown', e => {
    state.dragging = true;
    state.panning = (e.button === 2 || e.shiftKey);
    state.lastX = e.clientX;
    state.lastY = e.clientY;
    state._moved = 0;
    glCanvas.classList.add('is-grabbing');
  });
  window.addEventListener('mouseup', e => {
    if (state.dragging && state._moved < 5) {
      const { node } = pickNode(e.clientX, e.clientY);
      if (node) selectMilestone(node.id, true);
    }
    state.dragging = false;
    glCanvas.classList.remove('is-grabbing');
  });
  glCanvas.addEventListener('dblclick', e => {
    const { node } = pickNode(e.clientX, e.clientY);
    if (!node) applyPreset('iso');
  });
  glCanvas.addEventListener('mouseleave', () => {
    if (state.hoveredId !== null) {
      state.hoveredId = null;
      draw();
    }
    glCanvas.classList.remove('is-hover-node');
    tooltip.classList.add('hidden');
  });
  window.addEventListener('mousemove', e => {
    if (state.dragging) {
      const dx = e.clientX - state.lastX;
      const dy = e.clientY - state.lastY;
      state._moved += Math.hypot(dx, dy);
      if (state.panning) {
        const yr = state.yaw * Math.PI / 180;
        state.target.x += dx * Math.sin(yr) * 0.20;
        state.target.y -= dx * Math.cos(yr) * 0.20;
        state.target.z += dy * 0.20;
      } else {
        state.yaw -= dx * 0.45;
        state.pitch = Math.max(-86, Math.min(86, state.pitch + dy * 0.45));
      }
      state.lastX = e.clientX;
      state.lastY = e.clientY;
      draw();
      return;
    }
    const rect = glCanvas.getBoundingClientRect();
    if (e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom) {
      const { node, mx, my } = pickNode(e.clientX, e.clientY);
      const prev = state.hoveredId;
      state.hoveredId = node ? node.id : null;
      glCanvas.classList.toggle('is-hover-node', !!node);
      if (node) {
        const lg = logoMap[node.logoKey];
        tooltip.classList.remove('hidden');
        tooltip.style.left = Math.min(mx + 16, rect.width - 260) + 'px';
        tooltip.style.top = Math.min(my + 16, rect.height - 105) + 'px';
        tooltip.innerHTML =
          '<div class="flex items-center gap-2">' +
            (lg && lg.dataUri ? '<img src="' + lg.dataUri + '" class="w-5 h-5 rounded object-contain shrink-0" />' : '') +
            '<div class="font-semibold">' + esc(node.name) + '</div>' +
          '</div>' +
          '<div class="text-[var(--muted-foreground)] mt-0.5">' + esc(node.axis) + ' &middot; (' +
          Math.round(node.x) + '%, ' + Math.round(node.y) + '%, ' + Math.round(node.z) + '%) &middot; ' +
          esc(statusLabel(node.status)) + '</div>' +
          '<div class="mt-1 font-mono text-[11px]">' + esc(node.specOrMime) + '</div>';
      } else {
        tooltip.classList.add('hidden');
      }
      if (prev !== state.hoveredId) draw();
    } else {
      glCanvas.classList.remove('is-hover-node');
      tooltip.classList.add('hidden');
    }
  });
  glCanvas.addEventListener('wheel', e => {
    e.preventDefault();
    state.radius = Math.max(40, Math.min(440, state.radius + e.deltaY * 0.14));
    draw();
  }, { passive: false });

  // Touch drag + pinch zoom
  let touchDist = 0;
  glCanvas.addEventListener('touchstart', e => {
    if (e.touches.length === 1) {
      state.dragging = true;
      state.panning = false;
      state.lastX = e.touches[0].clientX;
      state.lastY = e.touches[0].clientY;
      state._moved = 0;
    } else if (e.touches.length === 2) {
      state.dragging = false;
      touchDist = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
    }
  }, { passive: true });
  glCanvas.addEventListener('touchmove', e => {
    e.preventDefault();
    if (e.touches.length === 1 && state.dragging) {
      const dx = e.touches[0].clientX - state.lastX;
      const dy = e.touches[0].clientY - state.lastY;
      state._moved += Math.hypot(dx, dy);
      state.yaw -= dx * 0.5;
      state.pitch = Math.max(-86, Math.min(86, state.pitch + dy * 0.5));
      state.lastX = e.touches[0].clientX;
      state.lastY = e.touches[0].clientY;
      draw();
    } else if (e.touches.length === 2) {
      const d = Math.hypot(
        e.touches[0].clientX - e.touches[1].clientX,
        e.touches[0].clientY - e.touches[1].clientY
      );
      if (touchDist > 0) {
        state.radius = Math.max(40, Math.min(440, state.radius - (d - touchDist) * 0.45));
        draw();
      }
      touchDist = d;
    }
  }, { passive: false });
  glCanvas.addEventListener('touchend', e => {
    if (e.touches.length === 0 && state.dragging && state._moved < 6 && e.changedTouches.length > 0) {
      const { node } = pickNode(e.changedTouches[0].clientX, e.changedTouches[0].clientY);
      if (node) selectMilestone(node.id, true);
    }
    state.dragging = false;
  });

  // Press-and-hold tactile camera buttons
  function bindHoldButton(id, stepFn) {
    const el = document.getElementById(id);
    let timer = 0;
    const stop = () => { if (timer) { clearInterval(timer); timer = 0; } };
    const start = e => {
      e.preventDefault();
      stepFn();
      draw();
      stop();
      timer = setInterval(() => { stepFn(); draw(); }, 40);
    };
    el.addEventListener('mousedown', start);
    el.addEventListener('touchstart', start, { passive: false });
    window.addEventListener('mouseup', stop);
    window.addEventListener('touchend', stop);
  }
  bindHoldButton('camLeft', () => { state.yaw -= 3.5; });
  bindHoldButton('camRight', () => { state.yaw += 3.5; });
  bindHoldButton('camUp', () => { state.pitch = Math.min(86, state.pitch + 3); });
  bindHoldButton('camDown', () => { state.pitch = Math.max(-86, state.pitch - 3); });
  bindHoldButton('camZoomIn', () => { state.radius = Math.max(40, state.radius - 7); });
  bindHoldButton('camZoomOut', () => { state.radius = Math.min(440, state.radius + 7); });
  document.getElementById('camReset').addEventListener('click', () => applyPreset('iso'));
  document.getElementById('camSpin').addEventListener('click', toggleSpin);

  // Keyboard navigation
  window.addEventListener('keydown', e => {
    const tag = (document.activeElement && document.activeElement.tagName) || '';
    if (tag === 'INPUT' || tag === 'SELECT' || tag === 'TEXTAREA') return;
    let handled = true;
    switch (e.key) {
      case 'ArrowLeft': case 'a': case 'A': state.yaw -= 6; break;
      case 'ArrowRight': case 'd': case 'D': state.yaw += 6; break;
      case 'ArrowUp': case 'w': case 'W': state.pitch = Math.min(86, state.pitch + 5); break;
      case 'ArrowDown': case 's': case 'S': state.pitch = Math.max(-86, state.pitch - 5); break;
      case '+': case '=': state.radius = Math.max(40, state.radius - 14); break;
      case '-': case '_': state.radius = Math.min(440, state.radius + 14); break;
      case 'r': case 'R': applyPreset('iso'); return;
      case ' ': toggleSpin(); break;
      case 'g': case 'G': toggleShowcase(); break;
      default: handled = false;
    }
    if (handled) {
      e.preventDefault();
      draw();
    }
  });

  function statusLabel(s) {
    switch (s) {
      case 'native_verified': return 'Native Verified (Mac)';
      case 'implemented': return 'Implemented (Host/Parallels)';
      case 'partial': return 'Partial / Untested on Mac';
      case 'excluded_insecure': return 'Excluded Insecure Protocol';
      default: return 'Planned Target';
    }
  }
  function statusBadgeColor(s) {
    switch (s) {
      case 'native_verified': return '#3ddc94';
      case 'implemented': return '#2eb8f5';
      case 'partial': return '#e0ad47';
      case 'excluded_insecure': return '#f05261';
      default: return '#73809e';
    }
  }
  function esc(str) {
    return String(str || '').replace(/[&<>"']/g, m => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[m]));
  }

  function zoomToNode(n) {
    if (!n) return;
    const nextRadius = Math.max(40, state.radius * 0.5);
    flyTo({ target: { x: n.x, y: n.y, z: n.z }, radius: nextRadius });
  }

  function selectMilestone(id, shouldZoom = false) {
    state.selectedId = id;
    renderInspector();
    renderMilestoneList();
    if (shouldZoom) {
      const n = MODEL.milestones.find(x => x.id === id);
      if (n) {
        zoomToNode(n);
        return;
      }
    }
    draw();
  }

  function renderAxisCards() {
    const el = document.getElementById('axisCards');
    const axisInfo = {};
    for (const a of MODEL.axes) axisInfo[a.code] = a;
    const colors = { X: '#29c7f5', Y: '#ae75fa', Z: '#3ddc94' };
    el.innerHTML = MODEL.summaries.map(s => {
      const info = axisInfo[s.axis] || { name: s.axis };
      const col = colors[s.axis] || '#9ca3af';
      return (
        '<div class="p-2.5 rounded-lg border border-[var(--border)] bg-[var(--background)] space-y-1.5">' +
          '<div class="flex items-center justify-between gap-2 text-xs font-medium">' +
            '<span style="color:' + col + '">' + esc(s.axis) + '-Axis: ' + esc(info.name) + '</span>' +
            '<span class="font-mono tabular-nums">' + s.verifiedPct + '% native / ' + s.builtPct + '% built</span>' +
          '</div>' +
          '<div class="w-full h-2 rounded-full bg-[var(--card)] overflow-hidden relative">' +
            '<div class="h-full opacity-35" style="width:' + s.builtPct + '%;background:' + col + '"></div>' +
            '<div class="h-full absolute top-0 left-0" style="width:' + s.verifiedPct + '%;background:' + col + '"></div>' +
          '</div>' +
          '<div class="flex justify-between text-[11px] text-[var(--muted-foreground)] gap-2">' +
            '<span>' + s.verifiedCount + ' verified, ' + s.implementedCount + ' impl, ' + s.partialCount + ' partial, ' + s.plannedCount + ' planned</span>' +
            '<span>0%&rarr;100%</span>' +
          '</div>' +
        '</div>'
      );
    }).join('');
  }

  function renderInspector() {
    const card = document.getElementById('inspectorCard');
    const n = MODEL.milestones.find(x => x.id === state.selectedId) || MODEL.milestones[0];
    if (!n) return;
    const lg = logoMap[n.logoKey];
    const incoming = MODEL.edges.filter(e => e.toId === n.id);
    const outgoing = MODEL.edges.filter(e => e.fromId === n.id);
    const col = statusBadgeColor(n.status);
    const linkBtn = (id, prefix) => {
      const m = MODEL.milestones.find(x => x.id === id);
      const mlg = m ? logoMap[m.logoKey] : null;
      return '<button data-jump="' + esc(id) + '" class="jump-btn inline-flex items-center gap-1 text-left px-1.5 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)] font-mono text-[11px]">' +
        (mlg && mlg.dataUri ? '<img src="' + mlg.dataUri + '" class="w-3.5 h-3.5 rounded object-contain" />' : '') +
        '<span>' + prefix + ' ' + esc(m ? m.shortLabel : id) + '</span></button>';
    };
    card.innerHTML =
      '<div class="flex items-start justify-between gap-2">' +
        '<div class="flex items-center gap-2.5 min-w-0">' +
          (lg && lg.dataUri ? '<img src="' + lg.dataUri + '" alt="' + esc(lg.label) + '" class="w-8 h-8 rounded-lg border border-[var(--border)] bg-[var(--card)] p-1 object-contain shrink-0" />' : '') +
          '<div class="font-semibold text-sm leading-snug">' + esc(n.name) + '</div>' +
        '</div>' +
        '<span class="shrink-0 px-2 py-0.5 rounded-full text-[11px] font-medium" style="background:' + col + '22;color:' + col + ';border:1px solid ' + col + '55">' + esc(statusLabel(n.status)) + '</span>' +
      '</div>' +
      '<div class="flex items-center justify-between gap-2 pt-1">' +
        '<span class="font-mono text-[11px] text-[var(--muted-foreground)]">' + esc(n.axis) + ' (' + Math.round(n.x) + '%, ' + Math.round(n.y) + '%, ' + Math.round(n.z) + '%) &middot; ' + esc(n.category) + '</span>' +
        '<button id="flyNodeBtn" class="px-2 py-0.5 rounded border border-[var(--border)] hover:border-[var(--primary)] text-[11px] font-medium">Zoom 2&times; Here</button>' +
      '</div>' +
      '<div class="space-y-1 text-[11px] pt-1">' +
        '<div><span class="text-[var(--muted-foreground)]">MIME / Spec:</span> <span class="font-mono">' + esc(n.specOrMime) + '</span></div>' +
        '<div><span class="text-[var(--muted-foreground)]">GoDeep Code:</span> <span class="font-mono">' + esc(n.package) + '</span></div>' +
        '<div><span class="text-[var(--muted-foreground)]">Evidence:</span> ' + esc(n.evidence) + '</div>' +
      '</div>' +
      '<p class="text-[var(--muted-foreground)] leading-relaxed">' + esc(n.notes) + '</p>' +
      (incoming.length ? '<div class="pt-1"><div class="text-[var(--muted-foreground)] mb-1">Depends on:</div><div class="flex flex-wrap gap-1">' + incoming.map(e => linkBtn(e.fromId, '<-')).join('') + '</div></div>' : '') +
      (outgoing.length ? '<div class="pt-1"><div class="text-[var(--muted-foreground)] mb-1">Unlocks / Feeds:</div><div class="flex flex-wrap gap-1">' + outgoing.map(e => linkBtn(e.toId, '->')).join('') + '</div></div>' : '');

    document.getElementById('flyNodeBtn').addEventListener('click', () => {
      zoomToNode(n);
    });
    card.querySelectorAll('.jump-btn').forEach(b => {
      b.addEventListener('click', () => selectMilestone(b.dataset.jump, true));
    });
  }

  function renderMilestoneList() {
    const q = state.search.trim().toLowerCase();
    const list = MODEL.milestones.filter(n => {
      if (!nodeVisible(n)) return false;
      if (!q) return true;
      return (n.name + ' ' + n.specOrMime + ' ' + n.package + ' ' + n.category + ' ' + n.axis).toLowerCase().includes(q);
    });
    document.getElementById('listCount').textContent = String(list.length);
    const el = document.getElementById('milestoneList');
    el.innerHTML = list.map(n => {
      const active = n.id === state.selectedId;
      const col = statusBadgeColor(n.status);
      const lg = logoMap[n.logoKey];
      return (
        '<button data-id="' + esc(n.id) + '" class="ms-row w-full text-left px-2 py-1.5 rounded-lg border transition flex items-center justify-between gap-2 ' +
        (active ? 'border-[var(--primary)] bg-[var(--card)]' : 'border-[var(--border)] bg-[var(--background)] hover:border-[var(--primary)]') + '">' +
          '<span class="flex items-center gap-2 min-w-0">' +
            (lg && lg.dataUri ? '<img src="' + lg.dataUri + '" class="w-4 h-4 rounded object-contain shrink-0" />' : '<span class="w-2.5 h-2.5 rounded-full shrink-0" style="background:' + col + '"></span>') +
            '<span class="truncate font-medium">' + esc(n.shortLabel) + '</span>' +
          '</span>' +
          '<span class="shrink-0 font-mono text-[11px] flex items-center gap-1.5">' +
            '<span class="w-2 h-2 rounded-full inline-block" style="background:' + col + '"></span>' +
            '<span class="text-[var(--muted-foreground)]">' + esc(n.axis) + ' ' + Math.round(n.pct) + '%</span>' +
          '</span>' +
        '</button>'
      );
    }).join('');
    el.querySelectorAll('.ms-row').forEach(b => {
      b.addEventListener('click', () => selectMilestone(b.dataset.id, true));
    });
  }

  function renderExcludedAndSQLite() {
    document.getElementById('excludedList').innerHTML = MODEL.excludedProtocols.map(ex => {
      const lg = logoMap[ex.logoKey];
      return '<div class="p-2.5 rounded-lg border border-[var(--border)] bg-[var(--background)] space-y-1">' +
        '<div class="flex items-center justify-between gap-2">' +
          '<span class="flex items-center gap-2 font-semibold text-[#f05261]">' +
            (lg && lg.dataUri ? '<img src="' + lg.dataUri + '" class="w-4 h-4 object-contain" />' : '') +
            esc(ex.name) +
          '</span>' +
          '<span class="text-[11px] text-[var(--muted-foreground)]">' + esc(ex.category) + '</span>' +
        '</div>' +
        '<div class="text-[var(--muted-foreground)]">' + esc(ex.risk) + '</div>' +
        '<div><span class="text-[var(--muted-foreground)]">Replaced by:</span> <span class="font-mono text-[#3ddc94]">' + esc(ex.replacement) + '</span></div>' +
      '</div>';
    }).join('');

    document.getElementById('sqliteBadge').textContent =
      'SQLite: ' + MODEL.milestones.length + ' nodes, ' + MODEL.edges.length + ' edges, ' + (MODEL.logos || []).length + ' logos';
    document.getElementById('sqliteMeta').innerHTML =
      '<div>DB File: ' + esc(MODEL.databasePath) + '</div>' +
      '<div>Generated: ' + esc(MODEL.generatedAt) + '</div>' +
      '<div>Tables/Views: ' + MODEL.milestones.length + ' v_opengl_nodes, ' + MODEL.edges.length + ' v_opengl_edges, ' + (MODEL.logos || []).length + ' tech_logos</div>';
    document.getElementById('sqlNodes').textContent = MODEL.sqlSnippets.nodesQuery;
    document.getElementById('sqlEdges').textContent = MODEL.sqlSnippets.edgesQuery;
    document.getElementById('sqlSummary').textContent = MODEL.sqlSnippets.summaryView;
  }

  function initUI() {
    renderAxisCards();
    renderInspector();
    renderMilestoneList();
    renderExcludedAndSQLite();
  }

  document.querySelectorAll('.preset-btn').forEach(btn => {
    btn.addEventListener('click', () => applyPreset(btn.dataset.preset));
  });
  document.querySelectorAll('.compass-snap').forEach(btn => {
    btn.addEventListener('click', () => applyPreset(btn.dataset.snap));
  });

  document.querySelectorAll('.status-btn').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.status-btn').forEach(b => b.classList.remove('pill-active'));
      btn.classList.add('pill-active');
      state.statusFilter = btn.dataset.status;
      renderMilestoneList();
      draw();
    });
  });

  document.querySelectorAll('.tab-btn').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.tab-btn').forEach(b => b.classList.remove('pill-active'));
      btn.classList.add('pill-active');
      ['inspector', 'excluded', 'sqlite'].forEach(t => {
        document.getElementById('tab-' + t).classList.toggle('hidden', t !== btn.dataset.tab);
      });
    });
  });

  [
    ['chkZDeps', 'showZDeps'],
    ['chkXYDeps', 'showXYDeps'],
    ['chkCross', 'showCross'],
    ['chkExcluded', 'showExcluded'],
    ['chkFrontier', 'showFrontier'],
  ].forEach(([id, key]) => {
    document.getElementById(id).addEventListener('change', e => {
      state[key] = e.target.checked;
      renderMilestoneList();
      draw();
    });
  });

  document.getElementById('labelDensity').addEventListener('change', e => {
    state.labelDensity = e.target.value;
    draw();
  });

  document.getElementById('searchBox').addEventListener('input', e => {
    state.search = e.target.value;
    renderMilestoneList();
  });

  document.getElementById('resetCamBtn').addEventListener('click', () => applyPreset('iso'));

  const spinBtn = document.getElementById('toggleSpinBtn');
  const showcaseBtn = document.getElementById('toggleShowcaseBtn');
  const gpuLoadSelect = document.getElementById('gpuLoadSelect');
  const gpuStatsBadge = document.getElementById('gpuStatsBadge');
  let rafLoopRunning = false;

  function ensureAnimLoop() {
    if (rafLoopRunning) return;
    if (!state.autoOrbit && !state.gpuShowcase) return;
    rafLoopRunning = true;
    fpsLastT = performance.now();
    frameCounter = 0;
    requestAnimationFrame(tick);
  }

  function toggleSpin() {
    state.autoOrbit = !state.autoOrbit;
    spinBtn.textContent = 'Auto-Orbit: ' + (state.autoOrbit ? 'On' : 'Off');
    if (state.autoOrbit) ensureAnimLoop();
  }
  spinBtn.addEventListener('click', toggleSpin);

  function toggleShowcase() {
    state.gpuShowcase = !state.gpuShowcase;
    showcaseBtn.textContent = 'AGX Showcase: ' + (state.gpuShowcase ? 'On' : 'Off');
    showcaseBtn.classList.toggle('pill-active', state.gpuShowcase);
    if (state.gpuShowcase) ensureAnimLoop();
    else draw();
  }
  showcaseBtn.addEventListener('click', toggleShowcase);

  gpuLoadSelect.addEventListener('change', e => {
    state.gpuLoad = parseInt(e.target.value, 10) || 4;
    rebuildShowcaseBuffers(state.gpuLoad);
    draw();
  });

  function updateGPUStats(dtMs) {
    lastFrameMs = dtMs;
    frameCounter++;
    const now = performance.now();
    if (now - fpsLastT >= 400) {
      lastFps = Math.round((frameCounter * 1000) / (now - fpsLastT));
      frameCounter = 0;
      fpsLastT = now;
      if (gpuStatsBadge) {
        const tris = (state.gpuShowcase && showcaseBuffers ? showcaseBuffers.knotTris : 0) + MODEL.milestones.length * 8 + 10;
        const pts = (state.gpuShowcase && showcaseBuffers) ? showcaseBuffers.partCount : 0;
        gpuStatsBadge.textContent = lastFps + ' FPS · ' + tris.toLocaleString() + ' tris · ' + pts.toLocaleString() + ' pts';
        gpuStatsBadge.title = gpuRendererLabel + ' (' + lastFrameMs.toFixed(1) + ' ms/frame)';
      }
    }
  }

  function tick() {
    if (!state.autoOrbit && !state.gpuShowcase) {
      rafLoopRunning = false;
      return;
    }
    const t0 = performance.now();
    if (state.autoOrbit && !state.dragging) {
      state.yaw = (state.yaw + 0.30) % 360;
    }
    draw();
    updateGPUStats(performance.now() - t0);
    requestAnimationFrame(tick);
  }

  window.addEventListener('resize', draw);
  window.addEventListener('themechange', draw);

  indexLogos();
  initWebGL();
  initUI();
  draw();
  ensureAnimLoop();
})();
</script>
</body>
</html>`
