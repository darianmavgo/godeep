package main

import (
	"fmt"
	"html"
	"sort"
	"strings"
)

// RenderSVG produces a self-contained Z-UP 3D isometric-projected SVG diagram
// fed directly from the SQLite ModelData (including embedded tech logos).
func RenderSVG(m *ModelData) string {
	const (
		width  = 1480.0
		height = 960.0
	)
	proj := mat4Perspective(38, width/height, 1, 900)
	center := Vec3{X: 48, Y: 48, Z: 48}
	eye := orbitEye(center, 258, -128, 22)
	view := mat4LookAt(eye, center, Vec3{X: 0, Y: 0, Z: 1})
	mvp := mat4Mul(proj, view)

	pt := func(x, y, z float64) (float64, float64, float64, bool) {
		return projectPoint(mvp, Vec3{X: x, Y: y, Z: z}, width, height)
	}

	logoByKey := make(map[string]TechLogo, len(m.Logos))
	for _, lg := range m.Logos {
		logoByKey[lg.Key] = lg
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f" font-family="ui-sans-serif, system-ui, -apple-system, sans-serif">`, width, height, width, height))
	b.WriteString(`
  <defs>
    <linearGradient id="bgGrad" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#0d1019"/>
      <stop offset="100%" stop-color="#161b2a"/>
    </linearGradient>
    <marker id="arrZ" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto"><polygon points="0 0, 7 3.5, 0 7" fill="#3ddc94"/></marker>
    <marker id="arrY" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto"><polygon points="0 0, 7 3.5, 0 7" fill="#ae75fa"/></marker>
    <marker id="arrX" markerWidth="7" markerHeight="7" refX="6" refY="3.5" orient="auto"><polygon points="0 0, 7 3.5, 0 7" fill="#29c7f5"/></marker>
    <marker id="arrP" markerWidth="8" markerHeight="8" refX="6" refY="4" orient="auto"><polygon points="0 0, 8 4, 0 8" fill="#fac740"/></marker>
    <clipPath id="badgeClip10"><circle cx="0" cy="0" r="9.5"/></clipPath>
    <clipPath id="badgeClip13"><circle cx="0" cy="0" r="12"/></clipPath>
  </defs>
  <rect width="1480" height="960" fill="url(#bgGrad)"/>
`)

	// Header with real GoDeep logo from SQLite tech_logos
	if gd, ok := logoByKey["godeep"]; ok && gd.DataURI != "" {
		b.WriteString(fmt.Sprintf(`  <image href="%s" x="28" y="20" width="42" height="42"/>`+"\n", html.EscapeString(gd.DataURI)))
	}
	b.WriteString(fmt.Sprintf(`
  <text x="82" y="40" fill="#eef2ff" font-size="22" font-weight="700">GoDeep 3D Capability Graph (SQLite-Backed Z-UP 3D Projection)</text>
  <text x="82" y="62" fill="#9aa5c4" font-size="13">Source: %s | %d nodes | %d dependency arcs | %d tech logos | %d excluded insecure protocols</text>
`, html.EscapeString(m.DatabasePath), len(m.Milestones), len(m.Edges), len(m.Logos), len(m.ExcludedProtocols)))

	// Z-UP floor grid on X-Y plane (Z = 0)
	b.WriteString(`  <g stroke="#283149" stroke-width="1" opacity="0.65">` + "\n")
	for i := 0; i <= 100; i += 20 {
		v := float64(i)
		if x1, y1, _, ok1 := pt(v, 0, 0); ok1 {
			if x2, y2, _, ok2 := pt(v, 100, 0); ok2 {
				b.WriteString(fmt.Sprintf(`    <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`+"\n", x1, y1, x2, y2))
			}
		}
		if x1, y1, _, ok1 := pt(0, v, 0); ok1 {
			if x2, y2, _, ok2 := pt(100, v, 0); ok2 {
				b.WriteString(fmt.Sprintf(`    <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`+"\n", x1, y1, x2, y2))
			}
		}
	}
	b.WriteString("  </g>\n")

	// Outer target cube [0..100]^3
	cubeEdges := [][2]Vec3{
		{{0, 0, 100}, {100, 0, 100}}, {{100, 0, 100}, {100, 100, 100}},
		{{100, 100, 100}, {0, 100, 100}}, {{0, 100, 100}, {0, 0, 100}},
		{{100, 0, 0}, {100, 0, 100}}, {{100, 100, 0}, {100, 100, 100}},
		{{0, 100, 0}, {0, 100, 100}},
	}
	b.WriteString(`  <g stroke="#3a4563" stroke-width="1.2" stroke-dasharray="5 5">` + "\n")
	for _, ce := range cubeEdges {
		x1, y1, _, ok1 := pt(ce[0].X, ce[0].Y, ce[0].Z)
		x2, y2, _, ok2 := pt(ce[1].X, ce[1].Y, ce[1].Z)
		if ok1 && ok2 {
			b.WriteString(fmt.Sprintf(`    <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`+"\n", x1, y1, x2, y2))
		}
	}
	b.WriteString("  </g>\n")

	// Verified Frontier translucent box
	fx, fy, fz := m.VerifiedFrontier.X, m.VerifiedFrontier.Y, m.VerifiedFrontier.Z
	drawFace := func(pts []Vec3, fill string) {
		var coords []string
		for _, p := range pts {
			sx, sy, _, ok := pt(p.X, p.Y, p.Z)
			if !ok {
				return
			}
			coords = append(coords, fmt.Sprintf("%.1f,%.1f", sx, sy))
		}
		b.WriteString(fmt.Sprintf(`  <polygon points="%s" fill="%s" stroke="#3ddc94" stroke-opacity="0.50" stroke-width="1.2"/>`+"\n",
			strings.Join(coords, " "), fill))
	}
	drawFace([]Vec3{{0, 0, fz}, {fx, 0, fz}, {fx, fy, fz}, {0, fy, fz}}, "rgba(61,220,148,0.13)")
	drawFace([]Vec3{{fx, 0, 0}, {fx, fy, 0}, {fx, fy, fz}, {fx, 0, fz}}, "rgba(61,220,148,0.09)")
	drawFace([]Vec3{{0, fy, 0}, {fx, fy, 0}, {fx, fy, fz}, {0, fy, fz}}, "rgba(61,220,148,0.09)")

	// Primary X, Y, Z axes + Excluded negative strip
	drawAxis := func(x1, y1, z1, x2, y2, z2 float64, col, label string) {
		sx1, sy1, _, ok1 := pt(x1, y1, z1)
		sx2, sy2, _, ok2 := pt(x2, y2, z2)
		if !ok1 || !ok2 {
			return
		}
		b.WriteString(fmt.Sprintf(`  <line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="3"/>`+"\n", sx1, sy1, sx2, sy2, col))
		if label != "" {
			drawSVGPill(&b, sx2+8, sy2+4, label, col, "#0f121c", col, 12.5)
		}
	}
	drawAxis(0, 0, 0, 106, 0, 0, "#29c7f5", "X: 100% MIME (Google Meet)")
	drawAxis(0, 0, 0, 0, 106, 0, "#ae75fa", "Y: 100% Secure Protocols")
	drawAxis(0, 0, 0, 0, 0, 106, "#3ddc94", "Z: 100% Apple Silicon (m1n1 Replaced + GPU/NPU)")
	drawAxis(0, 0, 0, 0, -14, 0, "#f05261", "")
	drawAxis(0, -14, 0, 100, -14, 0, "#f05261", "Excluded Insecure (Y < 0)")

	// Curved Bézier dependency arcs from SQLite v_opengl_edges
	for _, e := range m.Edges {
		x1, y1, _, ok1 := pt(e.X1, e.Y1, e.Z1)
		cp := edgeControlPoint(e)
		cx, cy, _, okC := pt(cp.X, cp.Y, cp.Z)
		x2, y2, _, ok2 := pt(e.X2, e.Y2, e.Z2)
		if !ok1 || !okC || !ok2 {
			continue
		}
		stroke, sw, dash, marker := "#4b648a", "1.3", "", ""
		switch e.Relation {
		case "progression":
			stroke, sw, marker = "#fac740", "2.8", ` marker-end="url(#arrP)"`
		case "enables":
			stroke, sw, dash = "#5eb5e0", "1.0", ` stroke-dasharray="3 4" opacity="0.30"`
		default:
			if e.FromAxis == "Z" {
				stroke, sw, marker = "#3ddc94", "1.6", ` marker-end="url(#arrZ)"`
			} else if e.FromAxis == "Y" {
				stroke, sw, marker = "#ae75fa", "1.4", ` marker-end="url(#arrY)"`
			} else {
				stroke, sw, marker = "#29c7f5", "1.4", ` marker-end="url(#arrX)"`
			}
		}
		b.WriteString(fmt.Sprintf(`  <path d="M %.1f %.1f Q %.1f %.1f %.1f %.1f" fill="none" stroke="%s" stroke-width="%s"%s%s/>`+"\n",
			x1, y1, cx, cy, x2, y2, stroke, sw, dash, marker))
	}

	// Project & depth-sort nodes back-to-front
	type svgNode struct {
		m      Milestone
		sx, sy float64
		nz     float64
	}
	var nodes []svgNode
	for _, n := range m.Milestones {
		sx, sy, nz, ok := pt(n.X, n.Y, n.Z)
		if !ok {
			continue
		}
		nodes = append(nodes, svgNode{m: n, sx: sx, sy: sy, nz: nz})
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].nz > nodes[j].nz })

	// Render circular badges with embedded tech logos
	for _, item := range nodes {
		n := item.m
		ring := fmt.Sprintf("rgb(%d,%d,%d)", int(n.R*255), int(n.G*255), int(n.B*255))
		rad := 10.5
		clipID := "badgeClip10"
		imgSize := 19.0
		if n.Axis == "XYZ" {
			rad = 13.0
			clipID = "badgeClip13"
			imgSize = 24.0
		}
		b.WriteString(fmt.Sprintf(`  <g transform="translate(%.1f,%.1f)">`+"\n", item.sx, item.sy))
		b.WriteString(fmt.Sprintf(`    <circle r="%.1f" fill="#0f121c" stroke="%s" stroke-width="2"/>`+"\n", rad, ring))
		if lg, ok := logoByKey[n.LogoKey]; ok && lg.DataURI != "" {
			b.WriteString(fmt.Sprintf(`    <image href="%s" x="%.1f" y="%.1f" width="%.1f" height="%.1f" clip-path="url(#%s)"/>`+"\n",
				html.EscapeString(lg.DataURI), -imgSize/2, -imgSize/2, imgSize, imgSize, clipID))
		}
		b.WriteString("  </g>\n")
	}

	// Render collision-free pill labels for key landmarks & XYZ trajectory
	type box struct{ x1, y1, x2, y2 float64 }
	var placed []box
	for i := len(nodes) - 1; i >= 0; i-- {
		item := nodes[i]
		n := item.m
		if n.Axis != "XYZ" && !n.sortHighlight() {
			continue
		}
		lbl := n.ShortLabel
		if n.Axis != "EXCLUDED" {
			lbl = fmt.Sprintf("%s %.0f%%", n.ShortLabel, n.Pct)
		}
		estW := float64(len(lbl))*6.4 + 14
		lx := item.sx + 15
		ly := item.sy + 4
		if lx+estW > 1060 {
			lx = item.sx - estW - 15
		}
		if lx < 12 || ly < 88 || ly > height-18 {
			continue
		}
		cand := box{lx - 2, ly - 14, lx + estW + 2, ly + 5}
		hit := false
		if n.Axis != "XYZ" {
			for _, p := range placed {
				if cand.x1 < p.x2 && cand.x2 > p.x1 && cand.y1 < p.y2 && cand.y2 > p.y1 {
					hit = true
					break
				}
			}
		}
		if hit {
			continue
		}
		placed = append(placed, cand)
		tcol := "#e2e8f0"
		border := "#3b4766"
		if n.Axis == "XYZ" {
			tcol = "#fac740"
			border = "#fac740"
		} else if n.Axis == "EXCLUDED" {
			tcol = "#f05261"
			border = "#f05261"
		}
		drawSVGPill(&b, lx, ly, lbl, border, "#0e121d", tcol, 11.2)
	}

	// Summary Legend Panel (right side, fed from v_axis_summary)
	b.WriteString(`  <rect x="1080" y="24" width="374" height="290" rx="12" fill="#131724" stroke="#2c3550"/>` + "\n")
	b.WriteString(`  <text x="1098" y="50" fill="#eef2ff" font-size="14" font-weight="700">SQLite v_axis_summary</text>` + "\n")
	yOff := 78
	for _, s := range m.Summaries {
		col := "#29c7f5"
		if s.Axis == "Y" {
			col = "#ae75fa"
		} else if s.Axis == "Z" {
			col = "#3ddc94"
		}
		b.WriteString(fmt.Sprintf(`  <text x="1098" y="%d" fill="%s" font-size="12.5" font-weight="700">%s-Axis: %.1f%% native / %.1f%% built</text>`+"\n",
			yOff, col, html.EscapeString(s.Axis), s.VerifiedPct, s.BuiltPct))
		b.WriteString(fmt.Sprintf(`  <text x="1098" y="%d" fill="#9aa5c4" font-size="11.5">%d verified, %d impl, %d partial, %d planned</text>`+"\n",
			yOff+17, s.VerifiedCount, s.ImplementedCount, s.PartialCount, s.PlannedCount))
		yOff += 46
	}
	b.WriteString(`  <text x="1098" y="232" fill="#fac740" font-size="12" font-weight="600">Current Frontier: X=46% Y=58% Z=54%</text>` + "\n")
	b.WriteString(`  <text x="1098" y="254" fill="#f05261" font-size="12" font-weight="600">Excluded Insecure (Y &lt; 0): Telnet, FTP, TFTP,</text>` + "\n")
	b.WriteString(`  <text x="1098" y="272" fill="#f05261" font-size="12" font-weight="600">RSH, SSL/TLS&lt;1.2, SMBv1, WEP/TKIP, Cleartext Mail</text>` + "\n")
	b.WriteString(`  <text x="1098" y="296" fill="#9aa5c4" font-size="11">Tip: Use the WebGL or -gl viewer to orbit in 3D</text>` + "\n")
	b.WriteString(`</svg>`)
	return b.String()
}

func drawSVGPill(b *strings.Builder, x, y float64, text, border, bg, fg string, fontSize float64) {
	estW := float64(len(text))*(fontSize*0.56) + 14
	ry := y - fontSize - 2
	rh := fontSize + 7
	b.WriteString(fmt.Sprintf(`  <rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="5" fill="%s" fill-opacity="0.90" stroke="%s" stroke-width="1"/>`+"\n",
		x, ry, estW, rh, bg, border))
	b.WriteString(fmt.Sprintf(`  <text x="%.1f" y="%.1f" fill="%s" font-size="%.1f" font-weight="600">%s</text>`+"\n",
		x+7, y, fg, fontSize, html.EscapeString(text)))
}

func (m Milestone) sortHighlight() bool {
	if m.Axis == "EXCLUDED" {
		return m.SortOrder%2 == 1
	}
	return m.SortOrder == 1 || m.SortOrder == 4 || m.SortOrder == 8 || m.SortOrder == 12 || m.SortOrder >= 15
}
