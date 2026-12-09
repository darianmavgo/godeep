package main

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildAndLoadSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap3d.sqlite")
	if err := BuildDatabase(dbPath); err != nil {
		t.Fatalf("BuildDatabase: %v", err)
	}
	m, err := LoadFromSQLite(dbPath)
	if err != nil {
		t.Fatalf("LoadFromSQLite: %v", err)
	}
	if len(m.Axes) != 3 {
		t.Fatalf("want 3 axes, got %d", len(m.Axes))
	}
	if len(m.Summaries) != 3 {
		t.Fatalf("want 3 axis summaries, got %d", len(m.Summaries))
	}
	if len(m.Logos) < 30 {
		t.Fatalf("expected >= 30 tech logos in SQLite, got %d", len(m.Logos))
	}

	logoSet := map[string]TechLogo{}
	for _, lg := range m.Logos {
		logoSet[lg.Key] = lg
		if !strings.HasPrefix(lg.DataURI, "data:image/") {
			t.Errorf("logo %s missing data URI", lg.Key)
		}
	}
	if gd, ok := logoSet["godeep"]; !ok || gd.Kind != "png" {
		t.Errorf("expected godeep PNG logo in SQLite tech_logos, got %+v", gd)
	}

	counts := map[string]int{}
	for _, n := range m.Milestones {
		counts[n.Axis]++
		if _, ok := logoSet[n.LogoKey]; !ok {
			t.Errorf("milestone %s references missing logoKey %q", n.ID, n.LogoKey)
		}
		if n.R == 0 && n.G == 0 && n.B == 0 {
			t.Errorf("node %s has zero RGB color from SQLite view", n.ID)
		}
		if n.Axis == "Y" {
			lower := strings.ToLower(n.Name)
			for _, banned := range []string{"telnet", "ftp ", "tftp", "rsh", "smbv1", "wep", "sslv2", "sslv3"} {
				if strings.Contains(lower, banned) && !strings.Contains(lower, "sftp") {
					t.Errorf("insecure protocol %q leaked into positive Y milestone %s", banned, n.ID)
				}
			}
		}
		if n.Axis == "EXCLUDED" && n.Y >= 0 {
			t.Errorf("excluded protocol %s should sit at Y < 0, got %v", n.ID, n.Y)
		}
	}

	if counts["X"] != 17 || counts["Y"] != 17 || counts["Z"] != 17 || counts["XYZ"] != 7 || counts["EXCLUDED"] != 8 {
		t.Fatalf("unexpected axis counts: %+v", counts)
	}
	if len(m.ExcludedProtocols) != 8 {
		t.Fatalf("want 8 excluded protocols, got %d", len(m.ExcludedProtocols))
	}
	for _, ex := range m.ExcludedProtocols {
		if _, ok := logoSet[ex.LogoKey]; !ok {
			t.Errorf("excluded protocol %s references missing logoKey %q", ex.ID, ex.LogoKey)
		}
	}
	if len(m.Edges) < 40 {
		t.Fatalf("expected >= 40 dependency edges, got %d", len(m.Edges))
	}
}

func TestZAxisDependencyOrder(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap3d_dag.sqlite")
	if err := BuildDatabase(dbPath); err != nil {
		t.Fatalf("BuildDatabase: %v", err)
	}
	m, err := LoadFromSQLite(dbPath)
	if err != nil {
		t.Fatalf("LoadFromSQLite: %v", err)
	}

	byID := map[string]Milestone{}
	for _, n := range m.Milestones {
		byID[n.ID] = n
	}

	adj := map[string][]string{}
	zEdgeCount := 0
	for _, e := range m.Edges {
		if e.FromAxis == "Z" && e.ToAxis == "Z" {
			zEdgeCount++
			from := byID[e.FromID]
			to := byID[e.ToID]
			if from.SortOrder >= to.SortOrder {
				t.Errorf("Z dependency %s (%d) -> %s (%d) violates topological sort order",
					from.ID, from.SortOrder, to.ID, to.SortOrder)
			}
			if from.Pct >= to.Pct {
				t.Errorf("Z dependency %s (%.1f%%) -> %s (%.1f%%) does not advance along Z",
					from.ID, from.Pct, to.ID, to.Pct)
			}
			adj[e.FromID] = append(adj[e.FromID], e.ToID)
		}
	}
	if zEdgeCount < 20 {
		t.Fatalf("expected >= 20 Z-axis dependency edges, got %d", zEdgeCount)
	}

	color := map[string]int{}
	var visit func(id string)
	visit = func(id string) {
		color[id] = 1
		for _, nxt := range adj[id] {
			if color[nxt] == 1 {
				t.Fatalf("cycle detected in Z dependency DAG at %s -> %s", id, nxt)
			}
			if color[nxt] == 0 {
				visit(nxt)
			}
		}
		color[id] = 2
	}
	for _, n := range m.Milestones {
		if n.Axis == "Z" && color[n.ID] == 0 {
			visit(n.ID)
		}
	}
}

func TestWebGLAndSVGExport(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap3d_export.sqlite")
	if err := BuildDatabase(dbPath); err != nil {
		t.Fatalf("BuildDatabase: %v", err)
	}
	m, err := LoadFromSQLite(dbPath)
	if err != nil {
		t.Fatalf("LoadFromSQLite: %v", err)
	}

	html, err := RenderWebGLHTML(m)
	if err != nil {
		t.Fatalf("RenderWebGLHTML: %v", err)
	}
	for _, want := range []string{
		"const SQLITE_MODEL =",
		"gl.VERTEX_SHADER",
		"gl.FRAGMENT_SHADER",
		"tailwindcss.min.js",
		"camZoomIn",
		"compassCanvas",
		"flyNodeBtn",
		"zoomToNode",
		"is-hover-node",
		"Zoom 2",
		"tech_logos",
		"z17_replace_m1n1",
		"x17_google_meet",
		"y08_quic_gooutside",
		"gmeet",
		"godeep",
		"Telnet",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("WebGL HTML missing %q", want)
		}
	}

	svg := RenderSVG(m)
	if !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
		t.Fatalf("SVG missing root tags")
	}
	for _, want := range []string{
		"X: 100% MIME (Google Meet)",
		"Y: 100% Secure Protocols",
		"Z: 100% Apple Silicon (m1n1 Replaced + GPU/NPU)",
		"SQLite v_axis_summary",
		"data:image/png;base64,",
		"data:image/svg+xml;base64,",
		"Replace m1n1 100%",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG missing %q", want)
		}
	}
}

func TestMath3DProjection(t *testing.T) {
	proj := mat4Perspective(42, 16.0/9.0, 1, 900)
	center := Vec3{X: 48, Y: 48, Z: 48}
	eye := orbitEye(center, 250, -128, 22)
	view := mat4LookAt(eye, center, Vec3{X: 0, Y: 0, Z: 1})
	mvp := mat4Mul(proj, view)

	for _, pt := range []Vec3{{0, 0, 0}, {50, 50, 50}, {100, 100, 100}} {
		sx, sy, nz, vis := projectPoint(mvp, pt, 1480, 960)
		if !vis || math.IsNaN(sx) || math.IsNaN(sy) || math.IsNaN(nz) {
			t.Fatalf("invalid projection for %+v: sx=%v sy=%v nz=%v vis=%v", pt, sx, sy, nz, vis)
		}
		if sx < 0 || sx > 1480 || sy < 0 || sy > 960 {
			t.Errorf("point %+v projected out of viewport: (%v, %v)", pt, sx, sy)
		}
	}
}
