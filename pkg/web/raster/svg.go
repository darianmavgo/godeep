package skia

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"godeep/pkg/web/css"
)

func isSVG(b []byte) bool {
	s := bytes.TrimSpace(b)
	s = bytes.TrimPrefix(s, []byte{0xef, 0xbb, 0xbf})
	s = bytes.TrimSpace(s)
	if len(s) < 4 || s[0] != '<' {
		return false
	}
	if len(s) > 512 {
		s = s[:512]
	}
	low := strings.ToLower(string(s))
	return strings.Contains(low, "<svg")
}

// DecodeSVG rasterizes a basic SVG document (rect, circle, ellipse, polygon, path,
// gradients) into an *image.NRGBA in pure Go (CGO_ENABLED=0).
func DecodeSVG(b []byte) (image.Image, string, error) {
	return DecodeSVGWithColor(b, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
}

// DecodeSVGWithColor rasterizes an SVG document using currentColor for fill="currentColor".
func DecodeSVGWithColor(b []byte, currentColor color.NRGBA) (image.Image, string, error) {
	return DecodeSVGWithOptions(b, currentColor, 0, 0)
}

// DecodeSVGWithOptions rasterizes an SVG document using currentColor and optional
// CSS target dimensions (targetW, targetH in px; <= 0 uses SVG width/height/viewBox).
func DecodeSVGWithOptions(b []byte, currentColor color.NRGBA, targetW, targetH float64) (image.Image, string, error) {
	return decodeSVG(b, currentColor, targetW, targetH, 1)
}

// decodeSVG is DecodeSVGWithOptions with zoom device pixels to a CSS px. An
// svg without a viewBox is zoomed too, though its CSS size doesn't scale it.
func decodeSVG(b []byte, currentColor color.NRGBA, targetW, targetH, zoom float64) (image.Image, string, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false

	w, h := 0.0, 0.0
	vbX, vbY, vbW, vbH := 0.0, 0.0, 0.0, 0.0
	hasVB := false
	preserveAR := "xmidymid meet"

	// svgClip is the clipPath an element is cut to, in m's units.
	type svgClip struct {
		id string
		m  svgMatrix
	}
	type svgShape struct {
		tag         string
		attrs       map[string]string
		fill        string
		fillOp      float64
		stroke      string
		strokeWidth float64
		strokeOp    float64
		op          float64
		text        string
		m           svgMatrix
		fontSize    float64
		textAnchor  string
		fontWeight  int
		fontFamily  string
		hasFillAttr bool
		clip        svgClip
	}
	type svgDef struct {
		shapes []svgShape
		hasVB  bool
		vbX    float64
		vbY    float64
		vbW    float64
		vbH    float64
	}
	type defFrame struct {
		id    string
		depth int
		base  svgMatrix
	}
	var shapes []svgShape
	defs := map[string]*svgDef{}
	var defFrames []defFrame
	defsDepth := 0
	gradColors := map[string]color.NRGBA{}
	var curGradID string
	skipDepth := 0
	clips := map[string][]svgShape{}
	curClip := "" // the clipPath whose shapes are being read
	textIdx := -1
	xmlDepth := 0

	type groupState struct {
		fill        string
		fillOp      float64
		stroke      string
		strokeWidth float64
		strokeOp    float64
		op          float64
		m           svgMatrix
		fontSize    float64
		textAnchor  string
		fontWeight  int
		fontFamily  string
		clip        svgClip
	}
	stack := []groupState{{
		fill:        "#000000",
		fillOp:      1.0,
		stroke:      "none",
		strokeWidth: 1.0,
		strokeOp:    1.0,
		op:          1.0,
		m:           svgMatrix{1, 0, 0, 1, 0, 0},
		fontSize:    12.0,
		textAnchor:  "start",
		fontWeight:  400,
		fontFamily:  "sans-serif",
	}}
	sawSVG := false

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if sawSVG {
				break
			}
			return nil, "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			xmlDepth++
			tag := strings.ToLower(t.Name.Local)
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[strings.ToLower(a.Name.Local)] = strings.TrimSpace(a.Value)
			}
			// Also extract inline style fill/stop-color/opacity.
			if st := attrs["style"]; st != "" {
				for _, decl := range strings.Split(st, ";") {
					k, v, ok := strings.Cut(decl, ":")
					if ok {
						k = strings.ToLower(strings.TrimSpace(k))
						v = strings.TrimSpace(v)
						if _, exists := attrs[k]; !exists {
							attrs[k] = v
						}
					}
				}
			}
			cur := stack[len(stack)-1]
			next := cur
			if f := attrs["fill"]; f != "" {
				next.fill = f
			}
			if st := attrs["stroke"]; st != "" {
				next.stroke = st
			}
			if sw := attrs["stroke-width"]; sw != "" {
				if v := parseSVGLen(sw); v >= 0 {
					next.strokeWidth = v
				}
			}
			if opStr := attrs["opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.op *= clamp01(v)
				}
			}
			if opStr := attrs["fill-opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.fillOp *= clamp01(v)
				}
			}
			if opStr := attrs["stroke-opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.strokeOp *= clamp01(v)
				}
			}
			if fs := attrs["font-size"]; fs != "" {
				if v := parseSVGLen(fs); v > 0 {
					next.fontSize = v
				}
			}
			if ta := strings.ToLower(attrs["text-anchor"]); ta != "" {
				next.textAnchor = ta
			}
			if fw := strings.ToLower(attrs["font-weight"]); fw == "bold" || fw == "700" || fw == "600" {
				next.fontWeight = 700
			} else if fw == "normal" || fw == "400" {
				next.fontWeight = 400
			}
			if ff := attrs["font-family"]; ff != "" {
				next.fontFamily = ff
			}
			if tr := attrs["transform"]; tr != "" {
				next.m = next.m.mul(parseSVGTransform(tr))
			}
			if c := attrs["clip-path"]; strings.HasPrefix(c, "url(") {
				next.clip = svgClip{strings.TrimPrefix(strings.Trim(c[4:], `)"' `), "#"), next.m}
			}
			stack = append(stack, next)

			if id := attrs["id"]; id != "" && tag != "lineargradient" && tag != "radialgradient" && tag != "clippath" && tag != "mask" {
				d := &svgDef{}
				if tag == "symbol" {
					if vb := attrs["viewbox"]; vb != "" {
						nums := parseSVGNums(vb)
						if len(nums) == 4 && nums[2] > 0 && nums[3] > 0 {
							d.vbX, d.vbY, d.vbW, d.vbH = nums[0], nums[1], nums[2], nums[3]
							d.hasVB = true
						}
					}
				}
				defs[id] = d
				defFrames = append(defFrames, defFrame{
					id: id, depth: xmlDepth, base: cur.m})
			}

			recordShape := func(sh svgShape) {
				if curClip != "" {
					sh.fill, sh.fillOp, sh.stroke, sh.op, sh.hasFillAttr, sh.clip = "#fff", 1, "none", 1, true, svgClip{}
					clips[curClip] = append(clips[curClip], sh)
					return
				}
				sh.clip = next.clip
				if skipDepth == 0 && defsDepth == 0 {
					shapes = append(shapes, sh)
				}
				for _, df := range defFrames {
					d := defs[df.id]
					if d == nil {
						continue
					}
					rel := sh
					if back, ok := df.base.inverse(); ok {
						rel.m = back.mul(sh.m)
						rel.clip.m = back.mul(sh.clip.m)
					}
					d.shapes = append(d.shapes, rel)
				}
			}

			switch tag {
			case "svg":
				sawSVG = true
				w = parseSVGLen(attrs["width"])
				h = parseSVGLen(attrs["height"])
				if vb := attrs["viewbox"]; vb != "" {
					nums := parseSVGNums(vb)
					if len(nums) == 4 && nums[2] > 0 && nums[3] > 0 {
						vbX, vbY, vbW, vbH = nums[0], nums[1], nums[2], nums[3]
						hasVB = true
					}
				}
				if par := strings.ToLower(strings.TrimSpace(attrs["preserveaspectratio"])); par != "" {
					preserveAR = par
				}
			case "defs", "symbol":
				defsDepth++
			case "clippath", "mask", "title", "desc", "metadata", "style":
				skipDepth++
				if tag == "clippath" && !strings.EqualFold(attrs["clippathunits"], "objectBoundingBox") {
					curClip = attrs["id"]
				}
			case "lineargradient", "radialgradient":
				curGradID = attrs["id"]
			case "stop":
				if curGradID != "" {
					if _, exists := gradColors[curGradID]; !exists {
						if c, ok := parseSVGColor(attrs["stop-color"]); ok {
							gradColors[curGradID] = c
						}
					}
				}
			case "rect", "circle", "ellipse", "polygon", "polyline", "line", "path", "image":
				recordShape(svgShape{
					tag: tag, attrs: attrs,
					fill: next.fill, fillOp: next.fillOp,
					stroke: next.stroke, strokeWidth: next.strokeWidth, strokeOp: next.strokeOp,
					op:          next.op,
					m:           next.m,
					hasFillAttr: attrs["fill"] != "",
				})
			case "use":
				if href := attrs["href"]; strings.HasPrefix(href, "#") {
					ux := parseSVGLen(attrs["x"])
					uy := parseSVGLen(attrs["y"])
					recordShape(svgShape{
						tag: "__use__", attrs: attrs,
						fill: next.fill, fillOp: next.fillOp,
						stroke: next.stroke, strokeWidth: next.strokeWidth, strokeOp: next.strokeOp,
						op:          next.op,
						m:           next.m.mul(svgMatrix{1, 0, 0, 1, ux, uy}),
						hasFillAttr: attrs["fill"] != "",
					})
				}
			case "text":
				if skipDepth == 0 && defsDepth == 0 {
					shapes = append(shapes, svgShape{
						tag: tag, attrs: attrs,
						fill: next.fill, fillOp: next.fillOp,
						stroke: next.stroke, strokeWidth: next.strokeWidth, strokeOp: next.strokeOp,
						op:       next.op,
						m:        next.m,
						fontSize: next.fontSize, textAnchor: next.textAnchor,
						fontWeight: next.fontWeight, fontFamily: next.fontFamily,
						clip: next.clip,
					})
					textIdx = len(shapes) - 1
				}
			}
		case xml.CharData:
			if textIdx >= 0 && skipDepth == 0 && defsDepth == 0 {
				shapes[textIdx].text += string(t)
			}
		case xml.EndElement:
			tag := strings.ToLower(t.Name.Local)
			if tag == "defs" || tag == "symbol" {
				if defsDepth > 0 {
					defsDepth--
				}
			}
			if tag == "clippath" || tag == "mask" || tag == "title" || tag == "desc" || tag == "metadata" || tag == "style" {
				if skipDepth > 0 {
					skipDepth--
				}
				if tag == "clippath" {
					curClip = ""
				}
			}
			for len(defFrames) > 0 && defFrames[len(defFrames)-1].depth == xmlDepth {
				defFrames = defFrames[:len(defFrames)-1]
			}
			if xmlDepth > 0 {
				xmlDepth--
			}
			if tag == "text" {
				textIdx = -1
			}
			if tag == "lineargradient" || tag == "radialgradient" {
				curGradID = ""
			}
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}

	// Expand <use href="#id"> references (supports forward references & nested uses).
	var expandUses func(list []svgShape, depth int) []svgShape
	expandUses = func(list []svgShape, depth int) []svgShape {
		if depth > 8 {
			return nil
		}
		var out []svgShape
		for _, sh := range list {
			if sh.tag != "__use__" {
				out = append(out, sh)
				continue
			}
			refID := strings.TrimPrefix(sh.attrs["href"], "#")
			d := defs[refID]
			if d == nil || len(d.shapes) == 0 {
				continue
			}
			um := sh.m
			if d.hasVB && d.vbW > 0 && d.vbH > 0 {
				uw := parseSVGLen(sh.attrs["width"])
				uh := parseSVGLen(sh.attrs["height"])
				if uw > 0 && uh <= 0 {
					uh = uw * d.vbH / d.vbW
				} else if uh > 0 && uw <= 0 {
					uw = uh * d.vbW / d.vbH
				}
				if uw > 0 && uh > 0 {
					s := math.Min(uw/d.vbW, uh/d.vbH)
					um = um.mul(svgMatrix{s, 0, 0, s, (uw-d.vbW*s)*0.5 - d.vbX*s, (uh-d.vbH*s)*0.5 - d.vbY*s})
				} else {
					um = um.mul(svgMatrix{1, 0, 0, 1, -d.vbX, -d.vbY})
				}
			}
			inst := make([]svgShape, 0, len(d.shapes))
			for _, ds := range d.shapes {
				cp := ds
				cp.m = um.mul(ds.m)
				cp.op *= sh.op
				if cp.clip.id == "" {
					cp.clip = sh.clip
				} else {
					cp.clip.m = um.mul(ds.clip.m)
				}
				if !ds.hasFillAttr && sh.fill != "" {
					cp.fill = sh.fill
					cp.fillOp *= sh.fillOp
				}
				inst = append(inst, cp)
			}
			out = append(out, expandUses(inst, depth+1)...)
		}
		return out
	}
	shapes = expandUses(shapes, 0)

	if !sawSVG {
		return nil, "", errors.New("skia: not an svg")
	}
	if targetW > 0 {
		w = targetW
	}
	if targetH > 0 {
		h = targetH
	}
	if hasVB && vbW > 0 && vbH > 0 {
		switch {
		case w > 0 && h <= 0:
			h = w * vbH / vbW
		case h > 0 && w <= 0:
			w = h * vbW / vbH
		case w <= 0 && h <= 0:
			w, h = vbW, vbH
		}
	}
	if w <= 0 {
		w = 48
	}
	if h <= 0 {
		h = 48
	}
	if w > 1024 {
		h = h * 1024 / w
		w = 1024
	}
	if h > 1024 {
		w = w * 1024 / h
		h = 1024
	}
	w, h = w*zoom, h*zoom
	iw, ih := max(int(math.Ceil(w)), 1), max(int(math.Ceil(h)), 1)
	img := image.NewNRGBA(image.Rect(0, 0, iw, ih))

	sx, sy := float64(iw)*zoom/w, float64(ih)*zoom/h // up to the edge of the last pixels
	offX, offY := 0.0, 0.0
	if hasVB && vbW > 0 && vbH > 0 {
		if strings.HasPrefix(preserveAR, "none") {
			sx = float64(iw) / vbW
			sy = float64(ih) / vbH
		} else {
			scale := math.Min(float64(iw)/vbW, float64(ih)/vbH)
			if strings.Contains(preserveAR, "slice") {
				scale = math.Max(float64(iw)/vbW, float64(ih)/vbH)
			}
			sx, sy = scale, scale
			part := func(low, high string) float64 {
				switch {
				case strings.Contains(preserveAR, low):
					return 0
				case strings.Contains(preserveAR, high):
					return 1
				}
				return 0.5
			}
			offX = (float64(iw) - vbW*scale) * part("xmin", "xmax")
			offY = (float64(ih) - vbH*scale) * part("ymin", "ymax")
		}
	}
	page := svgMatrix{sx, 0, 0, sy, offX - vbX*sx, offY - vbY*sy}
	var svgFonts *Fonts

	resolvePaint := func(raw string, op float64) (color.NRGBA, bool) {
		if raw == "" || strings.EqualFold(raw, "none") || strings.EqualFold(raw, "transparent") {
			return color.NRGBA{}, false
		}
		var col color.NRGBA
		if strings.EqualFold(raw, "currentcolor") {
			col = currentColor
		} else if strings.HasPrefix(strings.ToLower(raw), "url(#") {
			id := strings.TrimSuffix(raw[5:], ")")
			if gc, ok := gradColors[id]; ok {
				col = gc
			} else {
				col = color.NRGBA{R: 66, G: 133, B: 244, A: 255}
			}
		} else if c, ok := parseSVGColor(raw); ok {
			col = c
		} else {
			return color.NRGBA{}, false
		}
		col.A = uint8(math.Round(float64(col.A) * clamp01(op)))
		return col, col.A > 0
	}

	draw := func(img *image.NRGBA, sh svgShape) {
		fillCol, hasFill := resolvePaint(sh.fill, sh.op*sh.fillOp)
		strokeCol, hasStroke := resolvePaint(sh.stroke, sh.op*sh.strokeOp)
		if sh.strokeWidth <= 0 {
			hasStroke = false
		}
		m := page.mul(sh.m)
		if sh.tag == "image" {
			drawSVGImage(img, sh.attrs, m, clamp01(sh.op))
			return
		}
		if !hasFill && !hasStroke {
			return
		}
		effSX, effSY := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3])
		effAvg := math.Min(effSX, effSY)
		upright := math.Abs(m[1]) < 1e-9 && math.Abs(m[2]) < 1e-9
		// Curves are made in units of a pixel, and then put in their place.
		place := func(pts [][2]float64) [][2]float64 {
			for i, p := range pts {
				pts[i][0], pts[i][1] = m.at(p[0]/max(effSX, 1e-9), p[1]/max(effSY, 1e-9))
			}
			return pts
		}
		sw := sh.strokeWidth * effAvg
		if sw < 0.75 {
			sw = 0.75
		}
		switch sh.tag {
		case "rect":
			rx := parseSVGLen(sh.attrs["x"])
			ry := parseSVGLen(sh.attrs["y"])
			rw := parseSVGLen(sh.attrs["width"])
			rh := parseSVGLen(sh.attrs["height"])
			radX, radY := parseSVGLen(sh.attrs["rx"]), parseSVGLen(sh.attrs["ry"])
			if sh.attrs["rx"] == "" {
				radX = radY
			} else if sh.attrs["ry"] == "" {
				radY = radX
			}
			radX, radY = radX*effSX, radY*effSY
			pw, ph := rw*effSX, rh*effSY
			outline := func() [][2]float64 { return place(roundedRect(rx*effSX, ry*effSY, pw, ph, radX, radY)) }
			if hasFill {
				fillPolygons(img, [][][2]float64{outline()}, fillCol)
			}
			if hasStroke && pw > 0 && ph > 0 {
				strokePolyline(img, outline(), true, sw, strokeCol)
			}
		case "circle", "ellipse":
			ux, uy := parseSVGLen(sh.attrs["cx"]), parseSVGLen(sh.attrs["cy"])
			rx, ry := parseSVGLen(sh.attrs["r"]), 0.0
			if ry = rx; sh.tag == "ellipse" {
				rx, ry = parseSVGLen(sh.attrs["rx"]), parseSVGLen(sh.attrs["ry"])
			}
			cx, cy := m.at(ux, uy)
			rx, ry = rx*effSX, ry*effSY
			if !upright && rx != ry {
				outline := func() [][2]float64 { return place(roundedRect(ux*effSX-rx, uy*effSY-ry, 2*rx, 2*ry, rx, ry)) }
				if hasFill {
					fillPolygons(img, [][][2]float64{outline()}, fillCol)
				}
				if hasStroke && rx > 0 && ry > 0 {
					strokePolyline(img, outline(), true, sw, strokeCol)
				}
				return
			}
			if hasFill {
				fillEllipse(img, cx, cy, rx, ry, fillCol)
			}
			if hasStroke && rx > 0 && ry > 0 {
				strokeEllipse(img, cx, cy, rx, ry, sw, strokeCol)
			}
		case "line":
			if hasStroke {
				x1, y1 := m.at(parseSVGLen(sh.attrs["x1"]), parseSVGLen(sh.attrs["y1"]))
				x2, y2 := m.at(parseSVGLen(sh.attrs["x2"]), parseSVGLen(sh.attrs["y2"]))
				strokeSegment(img, x1, y1, x2, y2, sw, strokeCol)
			}
		case "polyline":
			nums := parseSVGNums(sh.attrs["points"])
			var pts [][2]float64
			for i := 0; i+1 < len(nums); i += 2 {
				x, y := m.at(nums[i], nums[i+1])
				pts = append(pts, [2]float64{x, y})
			}
			if hasFill && len(pts) >= 3 {
				fillPolygons(img, [][][2]float64{pts}, fillCol)
			}
			if hasStroke && len(pts) >= 2 {
				strokePolyline(img, pts, false, sw, strokeCol)
			}
		case "polygon":
			nums := parseSVGNums(sh.attrs["points"])
			var pts [][2]float64
			for i := 0; i+1 < len(nums); i += 2 {
				x, y := m.at(nums[i], nums[i+1])
				pts = append(pts, [2]float64{x, y})
			}
			if hasFill && len(pts) >= 3 {
				fillPolygons(img, [][][2]float64{pts}, fillCol)
			}
			if hasStroke && len(pts) >= 2 {
				strokePolyline(img, pts, true, sw, strokeCol)
			}
		case "path":
			polys := flattenSVGPath(sh.attrs["d"], func(x float64) float64 { return x * effSX }, func(y float64) float64 { return y * effSY })
			for i := range polys {
				place(polys[i])
			}
			if len(polys) > 0 {
				if hasFill {
					fillPolygons(img, polys, fillCol)
				}
				if hasStroke {
					for _, poly := range polys {
						if len(poly) >= 2 {
							strokePolyline(img, poly, false, sw, strokeCol)
						}
					}
				}
			}
		case "text":
			if !hasFill {
				return
			}
			txt := strings.TrimSpace(sh.text)
			if txt == "" {
				return
			}
			if svgFonts == nil {
				svgFonts = NewFonts()
			}
			x := parseSVGLen(sh.attrs["x"])
			y := parseSVGLen(sh.attrs["y"])
			px, py := m.at(x, y)
			fsize := sh.fontSize * effSY
			if fsize < 6 {
				fsize = 6
			}
			if fsize > 256 {
				fsize = 256
			}
			face := svgFonts.Face(sh.fontFamily, fsize, sh.fontWeight, false)
			tw := face.Measure(txt)
			switch sh.textAnchor {
			case "middle":
				px -= tw * 0.5
			case "end":
				px -= tw
			}
			DrawText(img, face, txt, px, py, fillCol)
		}
	}
	for i := 0; i < len(shapes); {
		clip := shapes[i].clip
		outline := expandUses(clips[clip.id], 0)
		if clip.id == "" || len(outline) == 0 {
			draw(img, shapes[i])
			i++
			continue
		}
		// What one clipPath cuts is drawn apart, then through its outline.
		layer, hole := image.NewNRGBA(img.Rect), image.NewNRGBA(img.Rect)
		for ; i < len(shapes) && shapes[i].clip == clip; i++ {
			draw(layer, shapes[i])
		}
		for _, sh := range outline {
			sh.m = clip.m.mul(sh.m)
			draw(hole, sh)
		}
		xdraw.DrawMask(img, img.Rect, layer, image.Point{}, hole, image.Point{}, xdraw.Over)
	}
	return img, "svg", nil
}

// drawSVGImage draws an <image> that carries its picture in a data: URL.
func drawSVGImage(dst *image.NRGBA, attrs map[string]string, m svgMatrix, op float64) {
	head, body, ok := strings.Cut(attrs["href"], ",")
	if !ok || op <= 0 || !strings.HasPrefix(strings.ToLower(head), "data:") {
		return
	}
	var raw []byte
	var err error
	if text, uerr := url.PathUnescape(body); uerr == nil {
		body = text
	}
	if raw = []byte(body); strings.HasSuffix(strings.ToLower(head), ";base64") {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.Join(strings.Fields(body), ""), "="))
	}
	if err != nil {
		return
	}
	src, _, err := Decode(raw)
	if err != nil || src.Bounds().Empty() {
		return
	}
	sb := src.Bounds()
	sw, sh := float64(sb.Dx()), float64(sb.Dy())
	x, y := parseSVGLen(attrs["x"]), parseSVGLen(attrs["y"])
	w, h := parseSVGLen(attrs["width"]), parseSVGLen(attrs["height"])
	switch {
	case w <= 0 && h <= 0:
		w, h = sw, sh
	case w <= 0:
		w = h * sw / sh
	case h <= 0:
		h = w * sh / sw
	}
	kx, ky := w/sw, h/sh
	if !strings.HasPrefix(strings.ToLower(attrs["preserveaspectratio"]), "none") {
		k := math.Min(kx, ky)
		x, y = x+(w-sw*k)/2, y+(h-sh*k)/2
		kx, ky = k, k
	}
	t := m.mul(svgMatrix{kx, 0, 0, ky, x - float64(sb.Min.X)*kx, y - float64(sb.Min.Y)*ky})
	var opt *xdraw.Options
	if op < 1 {
		opt = &xdraw.Options{SrcMask: image.NewUniform(color.Alpha{A: uint8(math.Round(op * 255))})}
	}
	xdraw.CatmullRom.Transform(dst, f64.Aff3{t[0], t[2], t[4], t[1], t[3], t[5]}, src, sb, xdraw.Over, opt)
}

func strokePolyline(img *image.NRGBA, pts [][2]float64, closed bool, width float64, col color.NRGBA) {
	if len(pts) < 2 {
		return
	}
	for i := 0; i+1 < len(pts); i++ {
		strokeSegment(img, pts[i][0], pts[i][1], pts[i+1][0], pts[i+1][1], width, col)
	}
	if closed && len(pts) >= 3 {
		last := pts[len(pts)-1]
		strokeSegment(img, last[0], last[1], pts[0][0], pts[0][1], width, col)
	}
}

func strokeEllipse(img *image.NRGBA, cx, cy, rx, ry, width float64, col color.NRGBA) {
	steps := max(int(math.Ceil(2*math.Pi*math.Max(rx, ry)/2.5)), 24)
	if steps > 128 {
		steps = 128
	}
	pts := make([][2]float64, steps)
	for i := range steps {
		ang := 2 * math.Pi * float64(i) / float64(steps)
		pts[i] = [2]float64{cx + rx*math.Cos(ang), cy + ry*math.Sin(ang)}
	}
	strokePolyline(img, pts, true, width, col)
}

func strokeSegment(img *image.NRGBA, x0, y0, x1, y1, width float64, col color.NRGBA) {
	r := width * 0.5
	b := img.Bounds()
	minX := max(int(math.Floor(math.Min(x0, x1)-r-1)), b.Min.X)
	maxX := min(int(math.Ceil(math.Max(x0, x1)+r+1)), b.Max.X-1)
	minY := max(int(math.Floor(math.Min(y0, y1)-r-1)), b.Min.Y)
	maxY := min(int(math.Ceil(math.Max(y0, y1)+r+1)), b.Max.Y-1)
	dx, dy := x1-x0, y1-y0
	lenSq := dx*dx + dy*dy
	for py := minY; py <= maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px <= maxX; px++ {
			cx := float64(px) + 0.5
			var dist float64
			if lenSq == 0 {
				dist = math.Hypot(cx-x0, cy-y0)
			} else {
				t := ((cx-x0)*dx + (cy-y0)*dy) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				dist = math.Hypot(cx-(x0+t*dx), cy-(y0+t*dy))
			}
			cov := r + 0.5 - dist
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			c := col
			c.A = uint8(math.Round(float64(col.A) * cov))
			if c.A > 0 {
				blendPixel(img, px, py, c)
			}
		}
	}
}

// svgMatrix takes x, y to m[0]*x+m[2]*y+m[4], m[1]*x+m[3]*y+m[5].
type svgMatrix [6]float64

func (m svgMatrix) at(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// mul is the matrix that does n and then m.
func (m svgMatrix) mul(n svgMatrix) svgMatrix {
	e, f := m.at(n[4], n[5])
	return svgMatrix{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3], e, f,
	}
}

func (m svgMatrix) inverse() (svgMatrix, bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if math.Abs(det) < 1e-12 {
		return m, false
	}
	b := svgMatrix{m[3] / det, -m[1] / det, -m[2] / det, m[0] / det, 0, 0}
	x, y := b.at(m[4], m[5])
	b[4], b[5] = -x, -y
	return b, true
}

func parseSVGTransform(tr string) svgMatrix {
	m := svgMatrix{1, 0, 0, 1, 0, 0}
	s := strings.ToLower(tr)
	for len(s) > 0 {
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		close := strings.IndexByte(s[open+1:], ')')
		if close < 0 {
			break
		}
		fn := strings.TrimSpace(s[:open])
		if idx := strings.LastIndexAny(fn, " \t,;"); idx >= 0 {
			fn = fn[idx+1:]
		}
		args := parseSVGNums(s[open+1 : open+1+close])
		s = s[open+1+close+1:]
		if len(args) == 0 {
			continue
		}
		arg := func(i int, otherwise float64) float64 {
			if i < len(args) {
				return args[i]
			}
			return otherwise
		}
		part := math.Pi / 180
		switch fn {
		case "scale":
			m = m.mul(svgMatrix{args[0], 0, 0, arg(1, args[0]), 0, 0})
		case "translate":
			m = m.mul(svgMatrix{1, 0, 0, 1, args[0], arg(1, 0)})
		case "rotate":
			sin, cos := math.Sincos(args[0] * part)
			x, y := arg(1, 0), arg(2, 0)
			m = m.mul(svgMatrix{1, 0, 0, 1, x, y}).mul(svgMatrix{cos, sin, -sin, cos, 0, 0}).mul(svgMatrix{1, 0, 0, 1, -x, -y})
		case "skewx":
			m = m.mul(svgMatrix{1, 0, math.Tan(args[0] * part), 1, 0, 0})
		case "skewy":
			m = m.mul(svgMatrix{1, math.Tan(args[0] * part), 0, 1, 0, 0})
		case "matrix":
			if len(args) == 6 {
				m = m.mul(svgMatrix(args))
			}
		}
	}
	return m
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func parseSVGLen(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, "%") {
		return 0
	}
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "px"):
		s = strings.TrimSuffix(s, "px")
	case strings.HasSuffix(s, "pt"):
		s = strings.TrimSuffix(s, "pt")
		mult = 96.0 / 72.0
	case strings.HasSuffix(s, "rem"):
		s = strings.TrimSuffix(s, "rem")
		mult = 16.0
	case strings.HasSuffix(s, "em"):
		s = strings.TrimSuffix(s, "em")
		mult = 16.0
	}
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v * mult
}

func parseSVGNums(s string) []float64 {
	var out []float64
	n := len(s)
	i := 0
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		if s[i] == '+' || s[i] == '-' {
			i++
		}
		hasDot := false
		for i < n {
			c := s[i]
			if c >= '0' && c <= '9' {
				i++
			} else if c == '.' && !hasDot {
				hasDot = true
				i++
			} else if (c == 'e' || c == 'E') && i > start {
				i++
				if i < n && (s[i] == '+' || s[i] == '-') {
					i++
				}
			} else {
				break
			}
		}
		if i == start {
			i++
			continue
		}
		if v, err := strconv.ParseFloat(s[start:i], 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func parseSVGColor(s string) (color.NRGBA, bool) {
	c, current, ok := css.ParseColor(strings.TrimSpace(s))
	if current {
		return color.NRGBA{A: 255}, true
	}
	return c, ok && c.A > 0
}

func fillEllipse(dst *image.NRGBA, cx, cy, rx, ry float64, c color.NRGBA) {
	if rx <= 0 || ry <= 0 {
		return
	}
	n := min(max(int(math.Ceil(4*math.Sqrt(math.Max(rx, ry))))*4, 24), 512)
	pts := make([][2]float64, n)
	for i := range pts {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		pts[i] = [2]float64{cx + rx*cos, cy + ry*sin}
	}
	fillPolygons(dst, [][][2]float64{pts}, c)
}

func blendPixel(dst *image.NRGBA, x, y int, c color.NRGBA) {
	off := dst.PixOffset(x, y)
	if c.A == 255 {
		dst.Pix[off], dst.Pix[off+1], dst.Pix[off+2], dst.Pix[off+3] = c.R, c.G, c.B, 255
		return
	}
	// What is there may be see-through itself, and its color then counts for less.
	sa := uint32(c.A)
	under := uint32(dst.Pix[off+3]) * (255 - sa) / 255
	all := sa + under
	if all == 0 {
		return
	}
	dst.Pix[off] = uint8((uint32(c.R)*sa + uint32(dst.Pix[off])*under + all/2) / all)
	dst.Pix[off+1] = uint8((uint32(c.G)*sa + uint32(dst.Pix[off+1])*under + all/2) / all)
	dst.Pix[off+2] = uint8((uint32(c.B)*sa + uint32(dst.Pix[off+2])*under + all/2) / all)
	dst.Pix[off+3] = uint8(all)
}

// roundedRect is the outline of a rectangle whose corners are quarters of an
// ellipse.
func roundedRect(x, y, w, h, rx, ry float64) [][2]float64 {
	rx, ry = min(rx, w/2), min(ry, h/2)
	if rx <= 0 || ry <= 0 {
		return [][2]float64{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
	}
	steps := min(max(int(math.Ceil(2*math.Sqrt(max(rx, ry)))), 4), 64)
	var out [][2]float64
	for corner, c := range [4][2]float64{{x + w - rx, y + h - ry}, {x + rx, y + h - ry}, {x + rx, y + ry}, {x + w - rx, y + ry}} {
		for i := range steps + 1 {
			sin, cos := math.Sincos(math.Pi / 2 * (float64(corner) + float64(i)/float64(steps)))
			out = append(out, [2]float64{c[0] + rx*cos, c[1] + ry*sin})
		}
	}
	return out
}

// svgSubRows is how many lines across a pixel row fillPolygons samples; along
// each it takes the exact part of a pixel that is covered.
const svgSubRows = 5

// fillPolygons fills polys (even-odd) with smooth edges.
func fillPolygons(dst *image.NRGBA, polys [][][2]float64, c color.NRGBA) {
	b := dst.Bounds()
	minX, maxX := float64(b.Max.X), float64(b.Min.X)
	minY, maxY := float64(b.Max.Y), float64(b.Min.Y)
	for _, p := range polys {
		for _, pt := range p {
			minX, maxX = math.Min(minX, pt[0]), math.Max(maxX, pt[0])
			minY, maxY = math.Min(minY, pt[1]), math.Max(maxY, pt[1])
		}
	}
	left := max(int(math.Floor(minX)), b.Min.X)
	right := min(int(math.Ceil(maxX)), b.Max.X)
	y0 := max(int(math.Floor(minY)), b.Min.Y)
	y1 := min(int(math.Ceil(maxY)), b.Max.Y)
	if left >= right || y0 >= y1 {
		return
	}
	cover := make([]float64, right-left)
	var xs []float64
	for y := y0; y < y1; y++ {
		clear(cover)
		for sub := range svgSubRows {
			sy := float64(y) + (float64(sub)+0.5)/svgSubRows
			xs = xs[:0]
			for _, poly := range polys {
				n := len(poly)
				for i := 0; i < n; i++ {
					p1 := poly[i]
					p2 := poly[(i+1)%n]
					if (p1[1] <= sy && p2[1] > sy) || (p2[1] <= sy && p1[1] > sy) {
						t := (sy - p1[1]) / (p2[1] - p1[1])
						xs = append(xs, p1[0]+t*(p2[0]-p1[0]))
					}
				}
			}
			sort.Float64s(xs)
			for i := 0; i+1 < len(xs); i += 2 {
				a := math.Max(xs[i], float64(left)) - float64(left)
				z := math.Min(xs[i+1], float64(right)) - float64(left)
				if z <= a {
					continue
				}
				first, last := int(a), min(int(z), len(cover)-1)
				if first == last {
					cover[first] += z - a
					continue
				}
				cover[first] += float64(first+1) - a
				for x := first + 1; x < last; x++ {
					cover[x]++
				}
				cover[last] += z - float64(last)
			}
		}
		for i, v := range cover {
			if v <= 0 {
				continue
			}
			px := c
			if px.A = uint8(math.Round(float64(c.A) * math.Min(1, v/svgSubRows))); px.A > 0 {
				blendPixel(dst, left+i, y, px)
			}
		}
	}
}

// SVG is an inline svg drawn at its CSS size, which can be drawn again for a
// denser screen or a zoomed page.
type SVG struct {
	*image.NRGBA
	markup []byte
	color  color.NRGBA
	w, h   float64
	dense  atomic.Pointer[denseSVG]
}

type denseSVG struct {
	*image.NRGBA
	zoom float64
	size image.Point // if it was drawn for another shape
}

// NewSVG is DecodeSVGWithOptions with its result kept as an SVG.
func NewSVG(markup []byte, currentColor color.NRGBA, w, h float64) (*SVG, error) {
	img, _, err := DecodeSVGWithOptions(markup, currentColor, w, h)
	if err != nil {
		return nil, err
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		return nil, errors.New("svg: not drawn")
	}
	return &SVG{NRGBA: n, markup: markup, color: currentColor, w: w, h: h}, nil
}

// Sized reports whether the picture says how big it is; one that doesn't
// has only a shape.
func (s *SVG) Sized() bool {
	tag := s.tag()
	if tag == "" {
		return true
	}
	for _, name := range []string{"width", "height"} {
		for _, f := range strings.Fields(strings.ReplaceAll(tag, " =", "=")) {
			if v, ok := strings.CutPrefix(f, name+"="); ok && !strings.Contains(v, "%") {
				return true
			}
		}
	}
	return !strings.Contains(tag, "viewbox")
}

// tag is the start tag of the svg element, in lower case.
func (s *SVG) tag() string {
	low := strings.ToLower(string(s.markup[:min(len(s.markup), 4096)]))
	i := strings.Index(low, "<svg")
	if i < 0 {
		return ""
	}
	tag, _, _ := strings.Cut(low[i:], ">")
	return tag
}

func (s *SVG) hasViewBox() bool { return strings.Contains(s.tag(), "viewbox") }

// at is the picture to draw into size device pixels.
func (s *SVG) at(size image.Point) image.Image {
	own := s.Bounds().Size()
	if d := s.dense.Load(); d != nil && d.size == size {
		return d.NRGBA
	}
	// In a box of another shape it isn't stretched, but placed as its
	// preserveAspectRatio says.
	if dx, dy := float64(size.X)-float64(size.Y)*float64(own.X)/float64(own.Y), float64(size.Y)-float64(size.X)*float64(own.Y)/float64(own.X); math.Abs(dx) > 1.5 && math.Abs(dy) > 1.5 && size.X <= 4096 && size.Y <= 4096 && s.hasViewBox() {
		img, _, err := decodeSVG(s.markup, s.color, float64(size.X), float64(size.Y), 1)
		if d, ok := img.(*image.NRGBA); err == nil && ok {
			s.dense.Store(&denseSVG{NRGBA: d, size: size})
			return d
		}
	}
	k := math.Min(float64(size.X)/float64(own.X), float64(size.Y)/float64(own.Y))
	if k > 0.8 && k < 1.2 || size.X > 4096 || size.Y > 4096 { // the same size, but for rounding
		return s.NRGBA
	}
	if d := s.dense.Load(); d != nil && d.zoom == k {
		return d.NRGBA
	}
	img, _, err := decodeSVG(s.markup, s.color, s.w, s.h, k)
	if d, ok := img.(*image.NRGBA); err == nil && ok {
		s.dense.Store(&denseSVG{NRGBA: d, zoom: k})
		return d
	}
	return s.NRGBA
}

func flattenSVGPath(d string, tx, ty func(float64) float64) [][][2]float64 {
	var polys [][][2]float64
	var cur [][2]float64
	var cx, cy, sx, sy float64
	var lastCPX, lastCPY float64
	var prevCmd byte
	flush := func() {
		if len(cur) >= 3 {
			polys = append(polys, cur)
		}
		cur = nil
	}
	i, n := 0, len(d)
	var cmd byte
	readNum := func() (float64, bool) {
		for i < n && (d[i] == ' ' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r' || d[i] == ',') {
			i++
		}
		if i >= n {
			return 0, false
		}
		start := i
		if d[i] == '+' || d[i] == '-' {
			i++
		}
		hasDot := false
		for i < n {
			c := d[i]
			if c >= '0' && c <= '9' {
				i++
			} else if c == '.' && !hasDot {
				hasDot = true
				i++
			} else if (c == 'e' || c == 'E') && i > start {
				i++
				if i < n && (d[i] == '+' || d[i] == '-') {
					i++
				}
			} else {
				break
			}
		}
		if i == start {
			return 0, false
		}
		v, err := strconv.ParseFloat(d[start:i], 64)
		return v, err == nil
	}
	for i < n {
		for i < n && (d[i] == ' ' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r' || d[i] == ',') {
			i++
		}
		if i >= n {
			break
		}
		if (d[i] >= 'A' && d[i] <= 'Z') || (d[i] >= 'a' && d[i] <= 'z') {
			cmd = d[i]
			i++
		}
		switch cmd {
		case 'M', 'm':
			x, ok1 := readNum()
			y, ok2 := readNum()
			if !(ok1 && ok2) {
				i++
				continue
			}
			flush()
			if cmd == 'm' {
				cx += x
				cy += y
				cmd = 'l'
			} else {
				cx, cy = x, y
				cmd = 'L'
			}
			sx, sy = cx, cy
			cur = append(cur, [2]float64{tx(cx), ty(cy)})
		case 'L', 'l':
			x, ok1 := readNum()
			y, ok2 := readNum()
			if !(ok1 && ok2) {
				i++
				continue
			}
			if cmd == 'l' {
				cx += x
				cy += y
			} else {
				cx, cy = x, y
			}
			cur = append(cur, [2]float64{tx(cx), ty(cy)})
		case 'H', 'h':
			x, ok := readNum()
			if !ok {
				i++
				continue
			}
			if cmd == 'h' {
				cx += x
			} else {
				cx = x
			}
			cur = append(cur, [2]float64{tx(cx), ty(cy)})
		case 'V', 'v':
			y, ok := readNum()
			if !ok {
				i++
				continue
			}
			if cmd == 'v' {
				cy += y
			} else {
				cy = y
			}
			cur = append(cur, [2]float64{tx(cx), ty(cy)})
		case 'C', 'c':
			x1, ok1 := readNum()
			y1, ok2 := readNum()
			x2, ok3 := readNum()
			y2, ok4 := readNum()
			x3, ok5 := readNum()
			y3, ok6 := readNum()
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
				i++
				continue
			}
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				x3 += cx
				y3 += cy
			}
			x0, y0 := cx, cy
			for step := 1; step <= 8; step++ {
				t := float64(step) / 8.0
				u := 1 - t
				px := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
				py := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
				cur = append(cur, [2]float64{tx(px), ty(py)})
			}
			cx, cy = x3, y3
			lastCPX, lastCPY = x2, y2
		case 'S', 's':
			x2, ok1 := readNum()
			y2, ok2 := readNum()
			x3, ok3 := readNum()
			y3, ok4 := readNum()
			if !(ok1 && ok2 && ok3 && ok4) {
				i++
				continue
			}
			if cmd == 's' {
				x2 += cx
				y2 += cy
				x3 += cx
				y3 += cy
			}
			x1, y1 := cx, cy
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				x1 = 2*cx - lastCPX
				y1 = 2*cy - lastCPY
			}
			x0, y0 := cx, cy
			for step := 1; step <= 8; step++ {
				t := float64(step) / 8.0
				u := 1 - t
				px := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
				py := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
				cur = append(cur, [2]float64{tx(px), ty(py)})
			}
			cx, cy = x3, y3
			lastCPX, lastCPY = x2, y2
		case 'Q', 'q':
			x1, ok1 := readNum()
			y1, ok2 := readNum()
			x2, ok3 := readNum()
			y2, ok4 := readNum()
			if !(ok1 && ok2 && ok3 && ok4) {
				i++
				continue
			}
			if cmd == 'q' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
			}
			x0, y0 := cx, cy
			for step := 1; step <= 6; step++ {
				t := float64(step) / 6.0
				u := 1 - t
				px := u*u*x0 + 2*u*t*x1 + t*t*x2
				py := u*u*y0 + 2*u*t*y1 + t*t*y2
				cur = append(cur, [2]float64{tx(px), ty(py)})
			}
			cx, cy = x2, y2
			lastCPX, lastCPY = x1, y1
		case 'T', 't':
			x2, ok1 := readNum()
			y2, ok2 := readNum()
			if !(ok1 && ok2) {
				i++
				continue
			}
			if cmd == 't' {
				x2 += cx
				y2 += cy
			}
			x1, y1 := cx, cy
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				x1 = 2*cx - lastCPX
				y1 = 2*cy - lastCPY
			}
			x0, y0 := cx, cy
			for step := 1; step <= 6; step++ {
				t := float64(step) / 6.0
				u := 1 - t
				px := u*u*x0 + 2*u*t*x1 + t*t*x2
				py := u*u*y0 + 2*u*t*y1 + t*t*y2
				cur = append(cur, [2]float64{tx(px), ty(py)})
			}
			cx, cy = x2, y2
			lastCPX, lastCPY = x1, y1
		case 'A', 'a':
			readFlag := func() (float64, bool) {
				for i < n && (d[i] == ' ' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r' || d[i] == ',') {
					i++
				}
				if i < n && (d[i] == '0' || d[i] == '1') {
					v := float64(d[i] - '0')
					i++
					return v, true
				}
				return 0, false
			}
			rx, ok1 := readNum()
			ry, ok2 := readNum()
			xRot, ok3 := readNum()
			largeArc, ok4 := readFlag()
			sweep, ok5 := readFlag()
			x2, ok6 := readNum()
			y2, ok7 := readNum()
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
				i++
				continue
			}
			if cmd == 'a' {
				x2 += cx
				y2 += cy
			}
			pts := flattenSVGArc(cx, cy, rx, ry, xRot, largeArc != 0, sweep != 0, x2, y2)
			for _, pt := range pts {
				cur = append(cur, [2]float64{tx(pt[0]), ty(pt[1])})
			}
			cx, cy = x2, y2
		case 'Z', 'z':
			cx, cy = sx, sy
			flush()
		default:
			i++
		}
		prevCmd = cmd
	}
	flush()
	return polys
}

func flattenSVGArc(x1, y1, rx, ry, phiDeg float64, largeArc, sweep bool, x2, y2 float64) [][2]float64 {
	if (x1 == x2 && y1 == y2) || rx == 0 || ry == 0 {
		return [][2]float64{{x2, y2}}
	}
	rx = math.Abs(rx)
	ry = math.Abs(ry)
	phi := phiDeg * math.Pi / 180.0
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)
	dx2 := (x1 - x2) / 2.0
	dy2 := (y1 - y2) / 2.0
	x1p := cosPhi*dx2 + sinPhi*dy2
	y1p := -sinPhi*dx2 + cosPhi*dy2
	lam := (x1p*x1p)/(rx*rx) + (y1p*y1p)/(ry*ry)
	if lam > 1 {
		s := math.Sqrt(lam)
		rx *= s
		ry *= s
	}
	rx2, ry2 := rx*rx, ry*ry
	x1p2, y1p2 := x1p*x1p, y1p*y1p
	num := rx2*ry2 - rx2*y1p2 - ry2*x1p2
	den := rx2*y1p2 + ry2*x1p2
	coef := 0.0
	if den > 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if largeArc == sweep {
		coef = -coef
	}
	cxp := coef * (rx * y1p / ry)
	cyp := coef * (-ry * x1p / rx)
	cxm := cosPhi*cxp - sinPhi*cyp + (x1+x2)/2.0
	cym := sinPhi*cxp + cosPhi*cyp + (y1+y2)/2.0
	ang := func(ux, uy, vx, vy float64) float64 {
		dot := ux*vx + uy*vy
		lenProd := math.Hypot(ux, uy) * math.Hypot(vx, vy)
		if lenProd == 0 {
			return 0
		}
		c := math.Max(-1, math.Min(1, dot/lenProd))
		a := math.Acos(c)
		if ux*vy-uy*vx < 0 {
			a = -a
		}
		return a
	}
	ux, uy := (x1p-cxp)/rx, (y1p-cyp)/ry
	vx, vy := (-x1p-cxp)/rx, (-y1p-cyp)/ry
	theta1 := ang(1, 0, ux, uy)
	dtheta := ang(ux, uy, vx, vy)
	if !sweep && dtheta > 0 {
		dtheta -= 2 * math.Pi
	} else if sweep && dtheta < 0 {
		dtheta += 2 * math.Pi
	}
	const steps = 12
	out := make([][2]float64, 0, steps)
	for s := 1; s <= steps; s++ {
		t := theta1 + dtheta*float64(s)/float64(steps)
		ct, st := math.Cos(t), math.Sin(t)
		px := cosPhi*rx*ct - sinPhi*ry*st + cxm
		py := sinPhi*rx*ct + cosPhi*ry*st + cym
		out = append(out, [2]float64{px, py})
	}
	return out
}
