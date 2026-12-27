package skia

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"io"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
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
	return decodeSVG(b, currentColor, targetW, targetH, 1, nil, nil)
}

// decodeSVG is DecodeSVGWithOptions with zoom device pixels to a CSS px. An
// svg without a viewBox is zoomed too, though its CSS size doesn't scale it.
func decodeSVG(b []byte, currentColor color.NRGBA, targetW, targetH, zoom float64, svgFonts *Fonts, pictures map[string]image.Image) (image.Image, string, error) {
	return drawSVG(b, currentColor, targetW, targetH, zoom, svgFonts, pictures, 0)
}

// drawSVG is decodeSVG with beyond pixels more on each side, for what a drawing has outside
// of its box, which begins at 0, 0.
func drawSVG(b []byte, currentColor color.NRGBA, targetW, targetH, zoom float64, svgFonts *Fonts, pictures map[string]image.Image, beyond int) (image.Image, string, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false

	w, h := 0.0, 0.0
	vbX, vbY, vbW, vbH := 0.0, 0.0, 0.0, 0.0
	hasVB := false
	preserveAR := "xmidymid meet"

	// svgCut is a clipPath or a mask that an element is seen through, in m's
	// units.
	type svgCut struct {
		id   string
		mask bool
		m    svgMatrix
		// of a filter:
		by *SVGFilter
		of int     // which element it is of
		op float64 // how solid the result is drawn
	}
	type svgShape struct {
		tag         string
		attrs       map[string]string
		fill        string
		fillOp      float64
		stroke      string
		strokeWidth float64
		strokeOp    float64
		look        svgLook
		op          float64
		text        *string
		m           svgMatrix
		fontSize    float64
		textAnchor  string
		fontWeight  int
		fontFamily  string
		italic      bool
		hasFillAttr bool
		cuts        []svgCut // the outermost first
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
		cuts  int // how many there are around it
	}
	var shapes []svgShape
	defs := map[string]*svgDef{}
	var defFrames []defFrame
	defsDepth := 0
	elements := 0
	filters := map[string]*dom.Node{}
	grads := map[string]*svgGradient{}
	var curGrad *svgGradient
	var sheet svgSheet
	inStyle := false
	var path []*dom.Node // the elements around, for the rules of a <style>
	skipDepth := 0
	clips := map[string][]svgShape{}
	masks := map[string][]svgShape{}
	alphaMasks := map[string]bool{}
	curClip, curMask := "", "" // the clipPath or mask whose shapes are being read
	var text *string           // of the <text> being read
	xmlDepth := 0

	type groupState struct {
		hidden      bool // display: none
		fill        string
		fillOp      float64
		stroke      string
		strokeWidth float64
		strokeOp    float64
		look        svgLook
		op          float64
		m           svgMatrix
		fontSize    float64
		textAnchor  string
		fontWeight  int
		fontFamily  string
		italic      bool
		cuts        []svgCut
	}
	stack := []groupState{{
		fill:        "#000000",
		fillOp:      1.0,
		stroke:      "none",
		strokeWidth: 1.0,
		strokeOp:    1.0,
		look:        svgLook{miter: 4},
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
			el := &dom.Node{Type: dom.TypeElement, Tag: tag, Attr: maps.Clone(attrs)}
			if len(path) > 0 {
				el.Parent = path[len(path)-1]
				el.Parent.Children = append(el.Parent.Children, el)
			}
			path = append(path, el)
			elements++
			if id := attrs["id"]; tag == "filter" && id != "" && filters[id] == nil {
				filters[id] = el
			}
			sheet.apply(el, attrs)
			// Also extract inline style fill/stop-color/opacity.
			if st := attrs["style"]; st != "" {
				for _, decl := range strings.Split(st, ";") {
					k, v, ok := strings.Cut(decl, ":")
					if ok {
						k = strings.ToLower(strings.TrimSpace(k))
						v = strings.TrimSpace(v)
						attrs[k] = strings.TrimSpace(strings.TrimSuffix(v, "!important"))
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
			next.look = next.look.with(attrs)
			next.hidden = next.hidden || strings.EqualFold(attrs["display"], "none")
			if opStr := attrs["opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.op *= clamp01(v)
				}
			}
			if opStr := attrs["fill-opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.fillOp = clamp01(v)
				}
			}
			if opStr := attrs["stroke-opacity"]; opStr != "" {
				if v, err := strconv.ParseFloat(opStr, 64); err == nil {
					next.strokeOp = clamp01(v)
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
			switch fw := strings.ToLower(attrs["font-weight"]); fw {
			case "bold":
				next.fontWeight = 700
			case "normal":
				next.fontWeight = 400
			default:
				if v, err := strconv.ParseFloat(fw, 64); err == nil && v >= 1 && v <= 1000 {
					next.fontWeight = int(v)
				}
			}
			if fs := strings.ToLower(attrs["font-style"]); fs != "" {
				next.italic = strings.HasPrefix(fs, "italic") || strings.HasPrefix(fs, "oblique")
			}
			if ff := attrs["font-family"]; ff != "" {
				next.fontFamily = ff
			}
			if tr := attrs["transform"]; tr != "" {
				next.m = next.m.mul(parseSVGTransform(tr))
			}
			for i, name := range [2]string{"clip-path", "mask"} {
				if c := attrs[name]; strings.HasPrefix(c, "url(") {
					ref, _, _ := strings.Cut(c[4:], ")")
					next.cuts = append(slices.Clip(next.cuts), svgCut{id: strings.TrimPrefix(strings.Trim(ref, `"' `), "#"), mask: i == 1, m: next.m})
				}
			}
			if c := attrs["filter"]; c != "" && !strings.EqualFold(c, "none") {
				next.cuts = append(slices.Clip(next.cuts), svgCut{id: c, m: next.m, of: elements, op: next.op})
				next.op = 1
			}
			if tag == "clippath" || tag == "mask" {
				// Its shapes stand in the place of what uses it, wherever it is itself.
				next.m, next.cuts, next.op = svgMatrix{1, 0, 0, 1, 0, 0}, nil, 1
				if tag == "clippath" {
					next.m = parseSVGTransform(attrs["transform"])
				}
			}
			outW, outH := cmp.Or(vbW, max(targetW, 0), w), cmp.Or(vbH, max(targetH, 0), h)
			inner := tag == "svg" && sawSVG && outW > 0 && outH > 0
			if inner {
				next.m = next.m.mul(innerView(attrs, outW, outH))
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
					id: id, depth: xmlDepth, base: cur.m, cuts: len(cur.cuts)})
			}

			recordShape := func(sh svgShape) {
				if curClip != "" {
					sh.fill, sh.fillOp, sh.stroke, sh.op, sh.hasFillAttr, sh.cuts = "#fff", 1, "none", 1, true, nil
					clips[curClip] = append(clips[curClip], sh)
					return
				}
				sh.cuts = next.cuts
				if curMask != "" {
					if !strings.EqualFold(attrs["display"], "none") {
						masks[curMask] = append(masks[curMask], sh)
					}
					return
				}
				if skipDepth == 0 && defsDepth == 0 && !next.hidden {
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
						rel.cuts = nil
						for _, c := range sh.cuts[min(df.cuts, len(sh.cuts)):] {
							c.m = back.mul(c.m)
							rel.cuts = append(rel.cuts, c)
						}
					}
					d.shapes = append(d.shapes, rel)
				}
			}

			switch tag {
			case "svg":
				if inner {
					break
				}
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
				inStyle = tag == "style"
				if tag == "clippath" && !strings.EqualFold(attrs["clippathunits"], "objectBoundingBox") {
					curClip = attrs["id"]
				}
				if id := attrs["id"]; tag == "mask" && id != "" && masks[id] == nil {
					curMask, masks[id] = id, []svgShape{}
					alphaMasks[id] = strings.EqualFold(attrs["mask-type"], "alpha")
				}
			case "lineargradient", "radialgradient":
				curGrad = &svgGradient{attrs: attrs, href: attrs["href"], radial: tag == "radialgradient"}
				if id := attrs["id"]; id != "" && grads[id] == nil {
					grads[id] = curGrad
				}
			case "stop":
				if curGrad != nil {
					curGrad.stop(attrs, currentColor)
				}
			case "rect", "circle", "ellipse", "polygon", "polyline", "line", "path", "image":
				recordShape(svgShape{
					tag: tag, attrs: attrs,
					fill: next.fill, fillOp: next.fillOp,
					stroke: next.stroke, strokeWidth: next.strokeWidth, strokeOp: next.strokeOp,
					look:        next.look,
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
						look:        next.look,
						op:          next.op,
						m:           next.m.mul(svgMatrix{1, 0, 0, 1, ux, uy}),
						hasFillAttr: attrs["fill"] != "",
					})
				}
			case "text":
				text = new(string)
				recordShape(svgShape{
					tag: tag, attrs: attrs,
					fill: next.fill, fillOp: next.fillOp,
					stroke: next.stroke, strokeWidth: next.strokeWidth, strokeOp: next.strokeOp,
					look: next.look,
					op:   next.op,
					m:    next.m,
					text: text, fontSize: next.fontSize, textAnchor: next.textAnchor,
					fontWeight: next.fontWeight, fontFamily: next.fontFamily, italic: next.italic,
					hasFillAttr: attrs["fill"] != "",
				})
			}
		case xml.CharData:
			if inStyle {
				sheet.add(string(t))
			}
			if text != nil && len(path) > 0 && path[len(path)-1].Tag != "title" && path[len(path)-1].Tag != "desc" {
				*text += string(t)
			}
		case xml.EndElement:
			if len(path) > 0 {
				path = path[:len(path)-1]
			}
			inStyle = false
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
				if tag == "mask" {
					curMask = ""
				}
			}
			for len(defFrames) > 0 && defFrames[len(defFrames)-1].depth == xmlDepth {
				defFrames = defFrames[:len(defFrames)-1]
			}
			if xmlDepth > 0 {
				xmlDepth--
			}
			if tag == "text" {
				text = nil
			}
			if tag == "lineargradient" || tag == "radialgradient" {
				curGrad = nil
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
				cp.cuts = slices.Clone(sh.cuts)
				for _, c := range ds.cuts {
					c.m = um.mul(c.m)
					cp.cuts = append(cp.cuts, c)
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
		w = 300
	}
	if h <= 0 {
		h = 150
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
	img := image.NewNRGBA(image.Rect(-beyond, -beyond, iw+beyond, ih+beyond))

	sx, sy := float64(iw)*zoom/w, float64(ih)*zoom/h // up to the edge of the last pixels
	offX, offY := 0.0, 0.0
	if hasVB && vbW > 0 && vbH > 0 {
		sx, sy, offX, offY = fitView(preserveAR, float64(iw), float64(ih), vbW, vbH)
	}
	page := svgMatrix{sx, 0, 0, sy, offX - vbX*sx, offY - vbY*sy}
	unitsW, unitsH := w/zoom, h/zoom // that percentages are of
	if hasVB {
		unitsW, unitsH = vbW, vbH
	}

	resolvePaint := func(raw string, op float64) (color.NRGBA, bool) {
		if raw == "" || strings.EqualFold(raw, "none") || strings.EqualFold(raw, "transparent") {
			return color.NRGBA{}, false
		}
		var col color.NRGBA
		if strings.EqualFold(raw, "currentcolor") {
			col = currentColor
		} else if strings.HasPrefix(strings.ToLower(raw), "url(#") {
			return color.NRGBA{}, false // see shadeOf
		} else if c, ok := parseSVGColor(raw); ok {
			col = c
		} else {
			return color.NRGBA{}, false
		}
		col.A = uint8(math.Round(float64(col.A) * clamp01(op)))
		return col, col.A > 0
	}

	// shadeOf gives the color of each pixel of a shape with these bounds, or
	// nil if it isn't painted.
	shadeOf := func(raw string, op float64, m svgMatrix, box [4]float64) func(x, y int) color.NRGBA {
		if strings.HasPrefix(strings.ToLower(raw), "url(") {
			ref, otherwise, _ := strings.Cut(raw[4:], ")")
			if g := grads[strings.TrimPrefix(strings.Trim(ref, `"' `), "#")]; g != nil {
				return g.resolve(grads).shade(m, box, clamp01(op))
			}
			raw = strings.TrimSpace(otherwise)
		}
		c, ok := resolvePaint(raw, op)
		if !ok {
			return nil
		}
		return func(_, _ int) color.NRGBA { return c }
	}

	draw := func(img *image.NRGBA, sh svgShape) {
		sh.attrs = svgPercent(sh.attrs, unitsW, unitsH)
		m := page.mul(sh.m)
		if sh.tag == "image" {
			drawSVGImage(img, sh.attrs, m, clamp01(sh.op), pictures)
			return
		}
		effSY := math.Hypot(m[2], m[3])
		k := max(math.Hypot(m[0], m[1]), effSY)
		switch sh.tag {
		case "rect", "circle", "ellipse", "line", "polyline", "polygon", "path":
			subs := svgOutline(sh.tag, sh.attrs, k)
			if len(subs) == 0 {
				return
			}
			box := bounds(subs)
			place := func(polys [][][2]float64) [][][2]float64 {
				out := make([][][2]float64, len(polys))
				for i, p := range polys {
					out[i] = make([][2]float64, len(p))
					for j, pt := range p {
						out[i][j][0], out[i][j][1] = m.at(pt[0], pt[1])
					}
				}
				return out
			}
			if shade := shadeOf(sh.fill, sh.op*sh.fillOp, m, box); shade != nil && sh.tag != "line" {
				fillShape(img, place(polygons(subs)), sh.look.evenOdd, shade)
			}
			if sh.strokeWidth <= 0 {
				return
			}
			if shade := shadeOf(sh.stroke, sh.op*sh.strokeOp, m, box); shade != nil {
				polys := place(sh.look.pen(sh.strokeWidth).outline(subs, k))
				if m[0]*m[3]-m[1]*m[2] < 0 { // mirrored, but all the same way
					for _, p := range polys {
						slices.Reverse(p)
					}
				}
				fillShape(img, polys, false, shade)
			}
		case "text":
			fillCol, hasFill := resolvePaint(sh.fill, sh.op*sh.fillOp)
			if !hasFill {
				return
			}
			txt := strings.Join(strings.Fields(*sh.text), " ")
			if txt == "" {
				return
			}
			if svgFonts == nil {
				svgFonts = NewFonts()
			}
			x := parseSVGLen(sh.attrs["x"]) + parseSVGLen(sh.attrs["dx"])
			y := parseSVGLen(sh.attrs["y"]) + parseSVGLen(sh.attrs["dy"])
			px, py := m.at(x, y)
			fsize := sh.fontSize * effSY
			if fsize < 6 {
				fsize = 6
			}
			if fsize > 256 {
				fsize = 256
			}
			face := svgFonts.Face(sh.fontFamily, fsize, sh.fontWeight, sh.italic)
			switch strings.ToLower(cmp.Or(sh.attrs["dominant-baseline"], sh.attrs["alignment-baseline"])) {
			case "central":
				py += (face.Ascent - face.Descent) / 2
			case "middle":
				py += float64(face.Face.Metrics().XHeight) / 128
			case "hanging", "text-before-edge", "text-top":
				py += face.Ascent
			case "text-after-edge", "text-bottom", "ideographic":
				py -= face.Descent
			}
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
	// boxOf is what the outlines of shapes take in the units of m.
	boxOf := func(shapes []svgShape, m svgMatrix) (box [4]float64, any bool) {
		back, ok := m.inverse()
		if !ok {
			return box, false
		}
		box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, sh := range shapes {
			attrs := svgPercent(sh.attrs, unitsW, unitsH)
			var b [4]float64
			switch sh.tag {
			case "image":
				b = [4]float64{parseSVGLen(attrs["x"]), parseSVGLen(attrs["y"]), 0, 0}
				b[2], b[3] = b[0]+parseSVGLen(attrs["width"]), b[1]+parseSVGLen(attrs["height"])
			case "text":
				if svgFonts == nil {
					svgFonts = NewFonts()
				}
				face := svgFonts.Face(sh.fontFamily, sh.fontSize, sh.fontWeight, sh.italic)
				w := face.Measure(strings.Join(strings.Fields(*sh.text), " "))
				x, y := parseSVGLen(attrs["x"])+parseSVGLen(attrs["dx"]), parseSVGLen(attrs["y"])+parseSVGLen(attrs["dy"])
				switch sh.textAnchor {
				case "middle":
					x -= w / 2
				case "end":
					x -= w
				}
				b = [4]float64{x, y - face.Ascent, x + w, y + face.Descent}
			default:
				subs := svgOutline(sh.tag, attrs, 4)
				if len(subs) == 0 {
					continue
				}
				b = bounds(subs)
				b[2], b[3] = b[0]+b[2], b[1]+b[3]
			}
			to := back.mul(sh.m)
			for _, c := range [4][2]float64{{b[0], b[1]}, {b[2], b[1]}, {b[0], b[3]}, {b[2], b[3]}} {
				x, y := to.at(c[0], c[1])
				box, any = [4]float64{min(box[0], x), min(box[1], y), max(box[2], x), max(box[3], y)}, true
			}
		}
		return box, any
	}
	// filtered draws in dst what the filter of cut makes of shapes, which draw draws.
	filtered := func(dst *image.NRGBA, shapes []svgShape, cut svgCut, draw func(on *image.NRGBA)) {
		box, any := boxOf(shapes, cut.m)
		if !any {
			return
		}
		list := css.ParseFilters(cut.id)
		by := make([]*SVGFilter, len(list))
		m := page.mul(cut.m)
		k := max(math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3]))
		reach := 0.0
		for i, f := range list {
			if f.Op != "url" {
				reach += f.Reach()
			} else if n := filters[strings.TrimPrefix(f.URL, "#")]; n != nil {
				by[i] = NewSVGFilter(n)
				reach += by[i].Reach(box[2]-box[0], box[3]-box[1])
			}
		}
		on := image.NewNRGBA(dst.Rect.Inset(-min(int(math.Ceil(reach*k)), 512)))
		draw(on)
		s := sheetOf(on)
		for i, f := range list {
			if by[i] != nil {
				by[i].apply(s, m, box, unitsW, unitsH, currentColor)
			} else if f.Op != "url" {
				s.Filter(f, k, false)
			}
		}
		out := s.Picture()
		mask := image.Image(nil)
		if cut.op < 1 {
			mask = image.NewUniform(color.Alpha{A: uint8(math.Round(clamp01(cut.op) * 255))})
		}
		xdraw.DrawMask(dst, dst.Rect, out, dst.Rect.Min, mask, image.Point{}, xdraw.Over)
	}
	// paint draws shapes in dst, through their cuts from the one at level on.
	var paint func(dst *image.NRGBA, shapes []svgShape, level, depth int)
	paint = func(dst *image.NRGBA, shapes []svgShape, level, depth int) {
		for i := 0; i < len(shapes); {
			if len(shapes[i].cuts) <= level || depth > 8 {
				draw(dst, shapes[i])
				i++
				continue
			}
			// What one of them cuts is drawn apart, then through it.
			cut, from := shapes[i].cuts[level], i
			for ; i < len(shapes) && len(shapes[i].cuts) > level && shapes[i].cuts[level] == cut; i++ {
			}
			if cut.of != 0 {
				filtered(dst, shapes[from:i], cut, func(on *image.NRGBA) { paint(on, shapes[from:i], level+1, depth) })
				continue
			}
			outline, known := clips[cut.id]
			if cut.mask {
				outline, known = masks[cut.id]
			}
			outline = expandUses(outline, 0)
			if !known || len(outline) == 0 && !cut.mask {
				paint(dst, shapes[from:i], level+1, depth)
				continue
			}
			layer, hole := image.NewNRGBA(dst.Rect), image.NewNRGBA(dst.Rect)
			paint(layer, shapes[from:i], level+1, depth)
			for k := range outline {
				sh := &outline[k]
				sh.m = cut.m.mul(sh.m)
				sh.cuts = slices.Clone(sh.cuts)
				for n := range sh.cuts {
					sh.cuts[n].m = cut.m.mul(sh.cuts[n].m)
				}
			}
			paint(hole, outline, 0, depth+1)
			if cut.mask && !alphaMasks[cut.id] {
				for p := 0; p < len(hole.Pix); p += 4 {
					c := hole.Pix[p : p+4 : p+4]
					light := 0.2125*float64(c[0]) + 0.7154*float64(c[1]) + 0.0721*float64(c[2])
					c[3] = uint8(light*float64(c[3])/255 + 0.5)
				}
			}
			xdraw.DrawMask(dst, dst.Rect, layer, image.Point{}, hole, image.Point{}, xdraw.Over)
		}
	}
	paint(img, shapes, 0, 0)
	return img, "svg", nil
}

// fitView is how a drawing of vbW by vbH units fits into w by h, as
// preserveAspectRatio says in small letters: its scale, and where it begins.
func fitView(how string, w, h, vbW, vbH float64) (sx, sy, x, y float64) {
	sx, sy = w/vbW, h/vbH
	if strings.HasPrefix(how, "none") {
		return sx, sy, 0, 0
	}
	scale := min(sx, sy)
	if strings.Contains(how, "slice") {
		scale = max(sx, sy)
	}
	part := func(low, high string) float64 {
		switch {
		case strings.Contains(how, low):
			return 0
		case strings.Contains(how, high):
			return 1
		}
		return 0.5
	}
	return scale, scale, (w - vbW*scale) * part("xmin", "xmax"), (h - vbH*scale) * part("ymin", "ymax")
}

// innerView is where the content of an <svg> in another one goes. The outer
// one is w by h in its own units.
func innerView(attrs map[string]string, w, h float64) svgMatrix {
	attrs = svgPercent(attrs, w, h)
	m := svgMatrix{1, 0, 0, 1, parseSVGLen(attrs["x"]), parseSVGLen(attrs["y"])}
	if v := attrs["width"]; v != "" && v != "auto" {
		w = parseSVGLen(v)
	}
	if v := attrs["height"]; v != "" && v != "auto" {
		h = parseSVGLen(v)
	}
	vb := parseSVGNums(attrs["viewbox"])
	if len(vb) != 4 || vb[2] <= 0 || vb[3] <= 0 {
		return m
	}
	sx, sy, x, y := fitView(cmp.Or(strings.ToLower(strings.TrimSpace(attrs["preserveaspectratio"])), "xmidymid meet"), w, h, vb[2], vb[3])
	return m.mul(svgMatrix{sx, 0, 0, sy, x - vb[0]*sx, y - vb[1]*sy})
}

// svgPercent is attrs with units in place of percentages of a w by h drawing.
func svgPercent(attrs map[string]string, w, h float64) map[string]string {
	cloned := false
	for k, v := range attrs {
		p, ok := strings.CutSuffix(v, "%")
		if !ok {
			continue
		}
		of := 0.0
		switch k {
		case "x", "x1", "x2", "cx", "dx", "rx", "width":
			of = w
		case "y", "y1", "y2", "cy", "dy", "ry", "height":
			of = h
		case "r", "stroke-width":
			of = math.Sqrt((w*w + h*h) / 2)
		default:
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			continue
		}
		if !cloned {
			attrs, cloned = maps.Clone(attrs), true
		}
		attrs[k] = strconv.FormatFloat(f*of/100, 'f', -1, 64)
	}
	return attrs
}

// dataPicture is the picture in a data: URL, nil if there is none.
func dataPicture(href string) image.Image {
	head, body, ok := strings.Cut(href, ",")
	if !ok || !strings.HasPrefix(strings.ToLower(head), "data:") {
		return nil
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
		return nil
	}
	src, _, err := Decode(raw)
	if err != nil {
		return nil
	}
	return src
}

// drawSVGImage draws an <image>. Its picture is the one of pictures that its
// href names, or in a data: URL.
func drawSVGImage(dst *image.NRGBA, attrs map[string]string, m svgMatrix, op float64, pictures map[string]image.Image) {
	if op <= 0 {
		return
	}
	src := pictures[attrs["href"]]
	if src == nil {
		src = dataPicture(attrs["href"])
	}
	if src == nil || src.Bounds().Empty() {
		return
	}
	sw, sh := NaturalOf(src, 1).Size()
	if sw <= 0 || sh <= 0 {
		return
	}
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
	full := [4]float64{x, y, x + w, y + h} // what doesn't fit isn't seen
	cut := false
	if par := strings.Fields(strings.ToLower(attrs["preserveaspectratio"])); len(par) == 0 || par[0] != "none" {
		k, at := math.Min(kx, ky), "xmidymid"
		if len(par) > 0 {
			at = par[0]
		}
		if len(par) > 1 && par[1] == "slice" {
			k, cut = math.Max(kx, ky), true
		}
		place := func(room float64, low, high bool) float64 {
			switch {
			case low:
				return 0
			case high:
				return room
			}
			return room / 2
		}
		x += place(w-sw*k, strings.HasPrefix(at, "xmin"), strings.HasPrefix(at, "xmax"))
		y += place(h-sh*k, strings.HasSuffix(at, "ymin"), strings.HasSuffix(at, "ymax"))
		kx, ky = k, k
	}
	if now, ok := src.(interface{ Now() image.Image }); ok {
		src = now.Now()
	}
	if s, ok := src.(*SVG); ok { // drawn as sharp as it is seen
		big := func(k, a, b float64) int { return int(math.Round(k * math.Hypot(a, b))) }
		if size := image.Pt(big(sw*kx, m[0], m[1]), big(sh*ky, m[2], m[3])); size.X > 0 && size.Y > 0 {
			src = s.at(size)
		}
	}
	if p, ok := src.(*Picture); ok {
		src = p.Image
	}
	sb := src.Bounds()
	kx, ky = kx*sw/float64(sb.Dx()), ky*sh/float64(sb.Dy())
	t := m.mul(svgMatrix{kx, 0, 0, ky, x - float64(sb.Min.X)*kx, y - float64(sb.Min.Y)*ky})
	var opt *xdraw.Options
	if op < 1 {
		opt = &xdraw.Options{SrcMask: image.NewUniform(color.Alpha{A: uint8(math.Round(op * 255))})}
	}
	if cut {
		all := image.NewNRGBA(dst.Rect)
		xdraw.CatmullRom.Transform(all, f64.Aff3{t[0], t[2], t[4], t[1], t[3], t[5]}, src, sb, xdraw.Over, opt)
		seen := make([][2]float64, 4)
		for i, c := range [4][2]float64{{full[0], full[1]}, {full[2], full[1]}, {full[2], full[3]}, {full[0], full[3]}} {
			seen[i][0], seen[i][1] = m.at(c[0], c[1])
		}
		fillShape(dst, [][][2]float64{seen}, false, func(x, y int) color.NRGBA { return all.NRGBAAt(x, y) })
		return
	}
	xdraw.CatmullRom.Transform(dst, f64.Aff3{t[0], t[2], t[4], t[1], t[3], t[5]}, src, sb, xdraw.Over, opt)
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

func blendPixel(dst *image.NRGBA, x, y int, c color.NRGBA) {
	off := dst.PixOffset(x, y)
	if c.A == 255 {
		dst.Pix[off], dst.Pix[off+1], dst.Pix[off+2], dst.Pix[off+3] = c.R, c.G, c.B, 255
		return
	}
	if dst.Pix[off+3] == 255 {
		a := int(c.A)
		dst.Pix[off], dst.Pix[off+1], dst.Pix[off+2] = over(c.R, a, dst.Pix[off]), over(c.G, a, dst.Pix[off+1]), over(c.B, a, dst.Pix[off+2])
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
func roundedRect(x, y, w, h, rx, ry, k float64) [][2]float64 {
	rx, ry = min(rx, w/2), min(ry, h/2)
	if rx <= 0 || ry <= 0 {
		return [][2]float64{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
	}
	steps := min(max(int(math.Ceil(2.2*math.Sqrt(max(rx, ry)*k))), 4), 64)
	var out [][2]float64
	for corner, c := range [4][2]float64{{x + w - rx, y + h - ry}, {x + rx, y + h - ry}, {x + rx, y + ry}, {x + w - rx, y + ry}} {
		for i := range steps + 1 {
			sin, cos := math.Sincos(math.Pi / 2 * (float64(corner) + float64(i)/float64(steps)))
			out = append(out, [2]float64{c[0] + rx*cos, c[1] + ry*sin})
		}
	}
	return out
}

// SVG is an inline svg drawn at its CSS size, which can be drawn again for a
// denser screen or a zoomed page.
type SVG struct {
	*image.NRGBA
	markup   []byte
	color    color.NRGBA
	w, h     float64
	old      bool // NRGBA is what the picture was before
	natural  Natural
	fonts    *Fonts                 // of the page
	pictures map[string]image.Image // by the href of the <image> elements in it
	dense    atomic.Pointer[denseSVG]

	// Spills says that it shows what is outside of its box, by overflow: visible.
	Spills bool
	spilt  atomic.Pointer[denseSVG]
}

// Redrawn is the picture after a change of its markup or color, at the density
// that s was painted at last. Where that is another one than its own, s's own
// pixels stay in the result until it is painted at that size.
func (s *SVG) Redrawn(markup []byte, currentColor color.NRGBA, pictures map[string]image.Image) (*SVG, error) {
	d := s.dense.Load()
	if d == nil || d.zoom == 0 {
		return s.fonts.NewSVG(markup, currentColor, s.w, s.h, pictures)
	}
	img, _, err := decodeSVG(markup, currentColor, s.w, s.h, d.zoom, s.fonts, pictures)
	if err != nil {
		return nil, err
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		return nil, errors.New("svg: not drawn")
	}
	out := &SVG{NRGBA: s.NRGBA, markup: markup, color: currentColor, w: s.w, h: s.h, old: true, fonts: s.fonts, pictures: pictures, Spills: s.Spills}
	out.natural = naturalSVG(out.tag())
	out.dense.Store(&denseSVG{NRGBA: n, zoom: d.zoom})
	return out, nil
}

type denseSVG struct {
	*image.NRGBA
	zoom float64
	size image.Point // if it was drawn for another shape
}

// NewSVG is DecodeSVGWithOptions with its result kept as an SVG.
func NewSVG(markup []byte, currentColor color.NRGBA, w, h float64) (*SVG, error) {
	return (*Fonts)(nil).NewSVG(markup, currentColor, w, h, nil)
}

// NewSVG is an SVG whose text is in the fonts of fs, and whose <image> elements
// show the pictures that their href names.
func (fs *Fonts) NewSVG(markup []byte, currentColor color.NRGBA, w, h float64, pictures map[string]image.Image) (*SVG, error) {
	img, _, err := decodeSVG(markup, currentColor, w, h, 1, fs, pictures)
	if err != nil {
		return nil, err
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		return nil, errors.New("svg: not drawn")
	}
	s := &SVG{NRGBA: n, markup: markup, color: currentColor, w: w, h: h, fonts: fs, pictures: pictures}
	s.natural = naturalSVG(s.tag())
	return s, nil
}

// Sized reports whether the picture says how big it is; one that doesn't
// has only a shape.
func (s *SVG) Sized() bool {
	n := s.natural
	return n.HasW || n.HasH || n.Ratio == 0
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

// Unboxed is the picture for size device pixels, of which scale are a unit
// wide. Without a viewBox, a box of another size shows more or less of the
// drawing instead of stretching it.
func (s *SVG) Unboxed(size image.Point, scale float64) image.Image {
	if s.hasViewBox() || scale <= 0 || size.X <= 0 || size.Y <= 0 || size.X > 4096 || size.Y > 4096 {
		return s
	}
	own := s.NRGBA.Rect.Size()
	if w, h := float64(size.X)/scale, float64(size.Y)/scale; math.Abs(w-float64(own.X)) > 1.5 || math.Abs(h-float64(own.Y)) > 1.5 {
		if d := s.dense.Load(); d != nil && d.size == size {
			return d.NRGBA
		}
		img, _, err := decodeSVG(s.markup, s.color, w, h, scale, s.fonts, s.pictures)
		if d, ok := img.(*image.NRGBA); err == nil && ok {
			s.dense.Store(&denseSVG{NRGBA: d, size: size})
			return d
		}
	}
	return s
}

// SpillReach is how far a drawing shows outside of its box, in units of CSS.
const SpillReach = 128

// Spilt is the drawing for size device pixels, of which scale are a unit wide, with what is
// outside of its box: that begins at 0, 0. It is nil if there is nothing outside.
func (s *SVG) Spilt(size image.Point, scale float64) *image.NRGBA {
	if scale <= 0 || size.X <= 0 || size.Y <= 0 || size.X > 4096 || size.Y > 4096 {
		return nil
	}
	if d := s.spilt.Load(); d != nil && d.size == size && d.zoom == scale {
		return d.NRGBA
	}
	w, h := float64(size.X)/scale, float64(size.Y)/scale
	d := &denseSVG{size: size, zoom: scale}
	if w <= 1024 && h <= 1024 {
		img, _, err := drawSVG(s.markup, s.color, w, h, scale, s.fonts, s.pictures, int(SpillReach*scale))
		if all, ok := img.(*image.NRGBA); err == nil && ok {
			if used := shownIn(all); !used.In(image.Rectangle{Max: size}) {
				part := image.NewNRGBA(used)
				xdraw.Draw(part, used, all, used.Min, xdraw.Src)
				d.NRGBA = part
			}
		}
	}
	s.spilt.Store(d)
	return d.NRGBA
}

// shownIn is the part of m that isn't clear.
func shownIn(m *image.NRGBA) (r image.Rectangle) {
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		row := m.Pix[m.PixOffset(m.Rect.Min.X, y):]
		for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
			if row[(x-m.Rect.Min.X)*4+3] != 0 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// at is the picture to draw into size device pixels.
func (s *SVG) at(size image.Point) image.Image {
	own := s.Bounds().Size()
	if d := s.dense.Load(); d != nil && d.size == size {
		return d.NRGBA
	}
	// In a box of another shape it isn't stretched, but placed as its
	// preserveAspectRatio says.
	if dx, dy := float64(size.X)-float64(size.Y)*float64(own.X)/float64(own.Y), float64(size.Y)-float64(size.X)*float64(own.Y)/float64(own.X); math.Abs(dx) > 1.5 && math.Abs(dy) > 1.5 && size.X <= 4096 && size.Y <= 4096 && s.hasViewBox() {
		img, _, err := decodeSVG(s.markup, s.color, float64(size.X), float64(size.Y), 1, s.fonts, s.pictures)
		if d, ok := img.(*image.NRGBA); err == nil && ok {
			s.dense.Store(&denseSVG{NRGBA: d, size: size})
			return d
		}
	}
	k := math.Min(float64(size.X)/float64(own.X), float64(size.Y)/float64(own.Y))
	if k > 0.8 && k < 1.2 || size.X > 4096 || size.Y > 4096 { // the same size, but for rounding
		if s.old {
			k = 1
		} else {
			return s.NRGBA
		}
	}
	if d := s.dense.Load(); d != nil && d.zoom == k {
		return d.NRGBA
	}
	img, _, err := decodeSVG(s.markup, s.color, s.w, s.h, k, s.fonts, s.pictures)
	if d, ok := img.(*image.NRGBA); err == nil && ok {
		s.dense.Store(&denseSVG{NRGBA: d, zoom: k})
		return d
	}
	return s.NRGBA
}

// flattenSVGPath reads path data. k is how many pixels a unit is, which says
// into how many pieces a curve goes.
func flattenSVGPath(d string, k float64) []subpath {
	var subs []subpath
	var cur [][2]float64
	var cx, cy, sx, sy float64
	var lastCPX, lastCPY float64
	var prevCmd byte
	flush := func(closed bool) {
		if len(cur) > 1 || closed && len(cur) == 1 {
			subs = append(subs, subpath{cur, closed})
		}
		cur = nil
	}
	to := func(x, y float64) {
		if len(cur) == 0 { // after a z the next line starts where the last did
			cur = append(cur, [2]float64{cx, cy})
		}
		cur = append(cur, [2]float64{x, y})
	}
	// pieces is for a curve whose control points span this far.
	pieces := func(pts ...float64) int {
		var far float64
		for i := 2; i < len(pts); i += 2 {
			far += math.Hypot(pts[i]-pts[i-2], pts[i+1]-pts[i-1])
		}
		return min(max(int(math.Ceil(1.5*math.Sqrt(far*k))), 4), 200)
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
		} else if cmd == 0 || cmd|0x20 == 'z' { // nothing takes a number here: what is wrong ends it
			break
		}
		switch cmd {
		case 'M', 'm':
			x, ok1 := readNum()
			y, ok2 := readNum()
			if !(ok1 && ok2) {
				i++
				continue
			}
			flush(false)
			if cmd == 'm' {
				cx += x
				cy += y
				cmd = 'l'
			} else {
				cx, cy = x, y
				cmd = 'L'
			}
			sx, sy = cx, cy
			cur = append(cur, [2]float64{cx, cy})
		case 'L', 'l':
			x, ok1 := readNum()
			y, ok2 := readNum()
			if !(ok1 && ok2) {
				i++
				continue
			}
			if cmd == 'l' {
				x += cx
				y += cy
			}
			to(x, y)
			cx, cy = x, y
		case 'H', 'h':
			x, ok := readNum()
			if !ok {
				i++
				continue
			}
			if cmd == 'h' {
				x += cx
			}
			to(x, cy)
			cx = x
		case 'V', 'v':
			y, ok := readNum()
			if !ok {
				i++
				continue
			}
			if cmd == 'v' {
				y += cy
			}
			to(cx, y)
			cy = y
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
			steps := pieces(x0, y0, x1, y1, x2, y2, x3, y3)
			for step := 1; step <= steps; step++ {
				t := float64(step) / float64(steps)
				u := 1 - t
				px := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
				py := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
				to(px, py)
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
			steps := pieces(x0, y0, x1, y1, x2, y2, x3, y3)
			for step := 1; step <= steps; step++ {
				t := float64(step) / float64(steps)
				u := 1 - t
				px := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
				py := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
				to(px, py)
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
			steps := pieces(x0, y0, x1, y1, x2, y2)
			for step := 1; step <= steps; step++ {
				t := float64(step) / float64(steps)
				u := 1 - t
				px := u*u*x0 + 2*u*t*x1 + t*t*x2
				py := u*u*y0 + 2*u*t*y1 + t*t*y2
				to(px, py)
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
			steps := pieces(x0, y0, x1, y1, x2, y2)
			for step := 1; step <= steps; step++ {
				t := float64(step) / float64(steps)
				u := 1 - t
				px := u*u*x0 + 2*u*t*x1 + t*t*x2
				py := u*u*y0 + 2*u*t*y1 + t*t*y2
				to(px, py)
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
			pts := flattenSVGArc(cx, cy, rx, ry, xRot, largeArc != 0, sweep != 0, x2, y2, k)
			for _, pt := range pts {
				to(pt[0], pt[1])
			}
			cx, cy = x2, y2
		case 'Z', 'z':
			flush(true)
			cx, cy = sx, sy
		default:
			i++
		}
		prevCmd = cmd
	}
	flush(false)
	return subs
}

func flattenSVGArc(x1, y1, rx, ry, phiDeg float64, largeArc, sweep bool, x2, y2, k float64) [][2]float64 {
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
	steps := min(max(int(math.Ceil(math.Abs(dtheta)*1.6*math.Sqrt(max(rx, ry)*k))), 4), 256)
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

var svgSize = regexp.MustCompile(`(?i)\s(width|height)\s*=\s*["']\s*([0-9.]+)\s*(?:px)?\s*["']`)

// ownViewBox gives a picture that says its size, but has no viewBox, one of that
// size: as an image it is scaled as a whole, and stretched to a box of another
// shape (SVGSVGElement::ShouldSynthesizeViewBox and CurrentPreserveAspectRatio).
func ownViewBox(b []byte) []byte {
	i := bytes.Index(bytes.ToLower(b[:min(len(b), 4096)]), []byte("<svg"))
	if i < 0 {
		return b
	}
	end := bytes.IndexByte(b[i:], '>')
	if end < 0 {
		return b
	}
	tag := b[i : i+end]
	if bytes.Contains(bytes.ToLower(tag), []byte("viewbox")) {
		return b
	}
	var w, h string
	for _, m := range svgSize.FindAllSubmatch(tag, -1) {
		if strings.EqualFold(string(m[1]), "width") {
			w = string(m[2])
		} else {
			h = string(m[2])
		}
	}
	if w == "" || h == "" {
		return b
	}
	box := ` viewBox="0 0 ` + w + ` ` + h + `" preserveAspectRatio="none"`
	if at := bytes.Index(bytes.ToLower(tag), []byte("preserveaspectratio")); at >= 0 { // it isn't heeded
		b = slices.Concat(b[:i+at], []byte("data-"), b[i+at:])
	}
	return slices.Concat(b[:i+len("<svg")], []byte(box), b[i+len("<svg"):])
}
