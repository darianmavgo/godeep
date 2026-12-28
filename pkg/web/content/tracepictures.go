package content

import (
	"bytes"
	"hash/fnv"
	"image"
	"math"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	skia "github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/trace"
)

// pictureKey is one picture that an element shows.
type pictureKey struct {
	n   *dom.Node
	url string
	css bool
}

// picturesDrawn is what a recording knows of the pictures that were painted.
type picturesDrawn struct {
	box   any // the box of the document that was looked at
	stale bool
	y     float64
	at    map[pictureKey][6]float64 // where, and how large its file is
}

// beyond is how far outside the window Blink paints what is scrolled (kPixelDistanceToExpand).
const beyond = 4000

// tracePictures records the pictures that were painted at from for the first time, or
// larger or elsewhere than before. scale is that of the window's pixels.
func (p *Page) tracePictures(r *trace.Recorder, scale float64, from time.Time) {
	d := &p.drawn.pictures
	if p.lastBox == nil || !r.Wants(trace.Details) || d.box == any(p.lastBox) && !d.stale && math.Abs(p.scrollY-d.y) < beyond/2 {
		return
	}
	d.box, d.stale, d.y = p.lastBox, false, p.scrollY
	if d.at == nil {
		d.at = map[pictureKey][6]float64{}
	}
	v := view{p: p, beyond: beyond}
	v.w, v.h, _, _ = p.Viewport()
	v.walk(p.lastBox, nil)
	for i := range v.parts {
		q := &v.parts[i]
		if !q.picture || q.n == nil || q.natural[0] <= 0 || q.natural[1] <= 0 {
			continue
		}
		sw, sh := float64(q.natural[0]), float64(q.natural[1])
		x, y, w, h := q.x+p.scrollX, q.y+p.scrollY, q.w, q.h
		if st := p.Styles[q.n]; st != nil && !q.css {
			x, y, w, h, sw, sh = fitted(st, x, y, w, h, sw, sh)
		}
		is := [6]float64{math.Round(x * scale), math.Round(y * scale), math.Round(w * scale), math.Round(h * scale), sw, sh}
		key := pictureKey{q.n, q.url, q.css}
		if was, ok := d.at[key]; ok && was == is {
			continue
		}
		d.at[key] = is
		data := trace.Args{"nodeId": p.nodeID(q.n), "nodeName": nodeName(q.n), "url": elided(q.url), "x": is[0], "y": is[1], "width": is[2], "height": is[3],
			"srcWidth": sw, "srcHeight": sh, "isCSS": q.css}
		if q.n.Tag == "img" && !q.css {
			data["loadingAttribute"], data["srcsetAttribute"] = q.n.Get("loading"), q.n.Get("srcset")
			data["isPicture"] = q.n.Parent != nil && q.n.Parent.Tag == "picture"
		}
		r.Add(trace.Event{Name: "PaintImage", Cat: trace.Details, Ph: "X", At: from, Args: p.trace.Data(r, data), Process: p.trace.Process, Thread: trace.Main})
		r.Add(trace.Event{Name: "Draw LazyPixelRef", Cat: trace.Details, Ph: "I", At: from, Args: trace.Args{"LazyPixelRef": pixelRef(q.url)}, Process: p.trace.Process, Thread: trace.Main})
	}
}

// fitted is where object-fit has a picture of sw by sh in the box, and which part of the
// picture is seen there.
func fitted(st *css.Style, x, y, w, h, sw, sh float64) (_, _, _, _, _, _ float64) {
	if st.ObjectFit == "" || st.ObjectFit == "fill" || w <= 0 || h <= 0 {
		return x, y, w, h, sw, sh
	}
	fx, fy, fw, fh := st.FitObject(w, h, sw, sh)
	if fw <= 0 || fh <= 0 {
		return x, y, w, h, sw, sh
	}
	x0, y0, x1, y1 := max(fx, 0), max(fy, 0), min(fx+fw, w), min(fy+fh, h)
	if x1 <= x0 || y1 <= y0 {
		return x, y, w, h, sw, sh
	}
	return x + x0, y + y0, x1 - x0, y1 - y0, sw * (x1 - x0) / fw, sh * (y1 - y0) / fh
}

// elided is KURL::ElidedString.
func elided(s string) string {
	if len(s) <= 1024 {
		return s
	}
	return s[:511] + "..." + s[len(s)-510:]
}

// pixelRef is the number by which a recording knows the picture at an address.
func pixelRef(address string) int {
	h := fnv.New32a()
	h.Write([]byte(address))
	return int(h.Sum32() >> 1)
}

// decodePicture decodes b, which has the address at, and records that in t.
func decodePicture(t *trace.Page, at string, b []byte) (image.Image, error) {
	r := t.On()
	if !r.Wants(trace.Details) {
		return skia.DecodePicture(b)
	}
	thread, done := t.Aside()
	defer done()
	start := clock.Now()
	img, err := skia.DecodePicture(b)
	took := clock.Since(start)
	for _, e := range [...]struct {
		name string
		args trace.Args
	}{
		{"Decode Image", trace.Args{"imageType": pictureType(b)}},
		{"Decode LazyPixelRef", trace.Args{"LazyPixelRef": pixelRef(at)}},
		{"ImageDecodeTask", trace.Args{"pixelRefId": pixelRef(at)}},
	} {
		r.Add(trace.Event{Name: e.name, Cat: trace.Details, Ph: "X", At: start, Dur: took, Args: e.args, Process: t.Process, Thread: thread})
	}
	return img, err
}

// pictureType is ImageDecoder::FilenameExtension for the file b.
func pictureType(b []byte) string {
	for _, k := range [...]struct{ begin, is string }{{"\x89PNG", "png"}, {"\xff\xd8", "jpg"}, {"GIF8", "gif"}, {"BM", "bmp"}, {"\x00\x00\x01\x00", "ico"}, {"\x00\x00\x02\x00", "ico"},
		{"\xff\x0a", "jxl"}, {"\x00\x00\x00\x0cJXL ", "jxl"}} {
		if bytes.HasPrefix(b, []byte(k.begin)) {
			return k.is
		}
	}
	switch {
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return "avif"
	}
	return "svg"
}
