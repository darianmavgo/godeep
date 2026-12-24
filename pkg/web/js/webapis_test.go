package js_test

// Web API conformance checks against the specifications, run on a real
// content.Page (its own viewport, layout and media evaluation; no stand-in
// host):
//   - HTML §4.12.5 Canvas 2D: pixels drawn by fillRect/strokeRect/paths/
//     fillText read back through getImageData, putImageData round trips,
//     toDataURL is a PNG that decodes to the same pixels; TextMetrics.
//   - CSSOM View: Screen, ScreenOrientation, VisualViewport, matchMedia/
//     MediaQueryList.
//   - High Resolution Time / Performance Timeline / User Timing L3.
//   - HTML §8.9.1 navigator.languages, hardwareConcurrency; Pointer Events
//     maxTouchPoints.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

func loadPage(t *testing.T, w, h float64) *content.Page {
	t.Helper()
	p, err := content.LoadHTMLWithOptions(context.Background(), "https://example.test/",
		`<!doctype html><html><body><canvas id="c" width="40" height="30"></canvas><script>window.__loaded = true;</script></body></html>`,
		content.Options{ViewportWidth: w, ViewportHeight: h})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	if p.Runtime == nil {
		t.Fatal("page has no JavaScript runtime")
	}
	return p
}

// evalTo runs body (a function body returning a value) and decodes its JSON.
func evalTo(t *testing.T, p *content.Page, body string, out any) {
	t.Helper()
	v, err := p.Runtime.EvalAny("JSON.stringify((() => { " + body + " })())")
	if err != nil {
		t.Fatalf("eval: %v\n%s", err, body)
	}
	s, _ := v.(string)
	if err := json.Unmarshal([]byte(s), out); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
}

type pixels struct {
	W, H int
	Data []int
}

func (p pixels) at(x, y int) [4]int {
	o := (y*p.W + x) * 4
	return [4]int{p.Data[o], p.Data[o+1], p.Data[o+2], p.Data[o+3]}
}

const readCanvas = `const img = ctx.getImageData(0, 0, c.width, c.height);
	return { W: img.width, H: img.height, Data: Array.from(img.data) };`

func TestCanvasFillRectGetImageData(t *testing.T) {
	p := loadPage(t, 800, 600)
	var px pixels
	evalTo(t, p, `
		const c = document.getElementById("c");
		const ctx = c.getContext("2d");
		ctx.fillStyle = "rgb(255, 0, 0)";
		ctx.fillRect(5, 5, 10, 10);
		ctx.globalAlpha = 0.5;
		ctx.fillStyle = "#0000ff";
		ctx.fillRect(20, 5, 5, 5);
		ctx.globalAlpha = 1;
		ctx.save();
		ctx.translate(30, 20);
		ctx.scale(2, 2);
		ctx.fillStyle = "lime";
		ctx.fillRect(0, 0, 2, 2);
		ctx.restore();
		ctx.fillRect(0, 28, 2, 2); // after restore: no transform, and the saved blue fillStyle
		`+readCanvas, &px)
	if px.W != 40 || px.H != 30 || len(px.Data) != 40*30*4 {
		t.Fatalf("ImageData %dx%d, %d bytes", px.W, px.H, len(px.Data))
	}
	red, clear, green := [4]int{255, 0, 0, 255}, [4]int{0, 0, 0, 0}, [4]int{0, 255, 0, 255}
	for _, c := range []struct {
		x, y int
		want [4]int
	}{
		{5, 5, red}, {14, 14, red}, {10, 9, red},
		{4, 5, clear}, {15, 15, clear}, {5, 15, clear},
		{20, 5, [4]int{0, 0, 255, 128}}, {24, 9, [4]int{0, 0, 255, 128}}, {25, 5, clear},
		{30, 20, green}, {33, 23, green}, {34, 20, clear}, {30, 24, clear}, {29, 20, clear},
		{0, 28, [4]int{0, 0, 255, 255}}, {1, 29, [4]int{0, 0, 255, 255}}, {2, 28, clear},
	} {
		if got := px.at(c.x, c.y); got != c.want {
			t.Errorf("pixel (%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

func TestCanvasPutImageDataRoundTrip(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got struct {
		Back, Dirty []int
		Transformed []int
		W, H        int
		NegW, NegX  int
		ZeroErr     string
		Created     []int
		ImgDataTag  string
		CtorErr     string
	}
	evalTo(t, p, `
		const c = document.getElementById("c");
		const ctx = c.getContext("2d");
		const src = new ImageData(4, 4);
		for (let i = 0; i < 16; i++) {
			src.data.set([i * 16, 255 - i * 16, (i * 37) & 255, 255], i * 4);
		}
		ctx.putImageData(src, 10, 10);
		const back = ctx.getImageData(10, 10, 4, 4);

		// The dirty rectangle limits what is written.
		ctx.clearRect(0, 0, 40, 30);
		ctx.putImageData(src, 0, 0, 1, 1, 2, 2);
		const dirty = ctx.getImageData(0, 0, 4, 4);

		// putImageData ignores the transform and globalAlpha.
		ctx.clearRect(0, 0, 40, 30);
		ctx.translate(5, 5); ctx.globalAlpha = 0.25;
		ctx.putImageData(src, 20, 20);
		ctx.resetTransform(); ctx.globalAlpha = 1;
		const tr = ctx.getImageData(20, 20, 4, 4);

		const neg = ctx.getImageData(24, 20, -4, 4); // the spec flips negative sizes
		let zeroErr = "";
		try { ctx.getImageData(0, 0, 0, 4); } catch (e) { zeroErr = e.name; }
		let ctorErr = "";
		try { new ImageData(new Uint8ClampedArray(7), 1); } catch (e) { ctorErr = e.name; }
		const created = ctx.createImageData(2, -3);
		return {
			Back: Array.from(back.data), Dirty: Array.from(dirty.data), Transformed: Array.from(tr.data),
			W: back.width, H: back.height, NegW: neg.width, NegX: neg.data[0],
			ZeroErr: zeroErr, Created: [created.width, created.height, created.data.length],
			ImgDataTag: Object.prototype.toString.call(back), CtorErr: ctorErr,
		};`, &got)
	want := make([]int, 64)
	for i := 0; i < 16; i++ {
		copy(want[i*4:], []int{i * 16, 255 - i*16, (i * 37) & 255, 255})
	}
	if got.W != 4 || got.H != 4 || !equalInts(got.Back, want) {
		t.Errorf("round trip %dx%d %v, want %v", got.W, got.H, got.Back, want)
	}
	if !equalInts(got.Transformed, want) {
		t.Errorf("putImageData under transform/globalAlpha = %v, want untouched %v", got.Transformed, want)
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			o := (y*4 + x) * 4
			inside := x >= 1 && x < 3 && y >= 1 && y < 3
			if inside && !equalInts(got.Dirty[o:o+4], want[o:o+4]) || !inside && !equalInts(got.Dirty[o:o+4], []int{0, 0, 0, 0}) {
				t.Errorf("dirty rect pixel (%d,%d) = %v (inside=%v)", x, y, got.Dirty[o:o+4], inside)
			}
		}
	}
	if got.NegW != 4 || got.NegX != want[0] {
		t.Errorf("negative width: width %d first red %d, want 4 and %d", got.NegW, got.NegX, want[0])
	}
	if got.ZeroErr != "IndexSizeError" || got.CtorErr != "InvalidStateError" {
		t.Errorf("errors: getImageData(w=0) %q, ImageData(len 7) %q", got.ZeroErr, got.CtorErr)
	}
	if !equalInts(got.Created, []int{2, 3, 24}) || got.ImgDataTag != "[object ImageData]" {
		t.Errorf("createImageData %v, tag %q", got.Created, got.ImgDataTag)
	}
}

func TestCanvasToDataURLPNGMatchesPixels(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got struct {
		pixels
		URL, Webp, Jpeg, Empty, Blank string
	}
	evalTo(t, p, `
		const c = document.getElementById("c");
		const ctx = c.getContext("2d");
		ctx.fillStyle = "#123456"; ctx.fillRect(0, 0, 40, 30);
		ctx.fillStyle = "rgba(255, 128, 0, 0.6)"; ctx.fillRect(3, 4, 17, 9);
		ctx.clearRect(30, 20, 5, 5);
		ctx.strokeStyle = "white"; ctx.lineWidth = 2; ctx.strokeRect(22, 2, 10, 10);
		ctx.beginPath(); ctx.arc(10, 22, 6, 0, Math.PI * 2); ctx.fillStyle = "yellow"; ctx.fill();
		const img = ctx.getImageData(0, 0, 40, 30);
		const empty = document.createElement("canvas"); empty.width = 0;
		const blank = document.createElement("canvas"); blank.width = 3; blank.height = 2;
		return {
			W: 40, H: 30, Data: Array.from(img.data), URL: c.toDataURL("image/png"),
			Webp: c.toDataURL("image/webp").slice(0, 22), Jpeg: c.toDataURL("image/jpeg", 0.9),
			Empty: empty.toDataURL(), Blank: blank.toDataURL(),
		};`, &got)
	img := decodeDataURL(t, got.URL, "image/png")
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Fatalf("PNG is %v, want 40x30", b)
	}
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if g := got.at(x, y); g != [4]int{int(c.R), int(c.G), int(c.B), int(c.A)} {
				t.Fatalf("PNG pixel (%d,%d) = %v, getImageData %v", x, y, c, g)
			}
		}
	}
	// Spot checks of the drawing itself.
	if g := got.at(0, 0); g != [4]int{0x12, 0x34, 0x56, 255} {
		t.Errorf("background %v", g)
	}
	// rgba(255,128,0,0.6) over #123456: 0.6*src + 0.4*dst.
	if g := got.at(10, 8); g != [4]int{160, 98, 34, 255} {
		t.Errorf("translucent orange over navy = %v, want [160 98 34 255]", g)
	}
	if g := got.at(32, 22); g != [4]int{0, 0, 0, 0} {
		t.Errorf("cleared pixel %v", g)
	}
	if g := got.at(10, 22); g != [4]int{255, 255, 0, 255} {
		t.Errorf("arc centre %v", g)
	}
	if g := got.at(21, 6); g != [4]int{255, 255, 255, 255} {
		t.Errorf("strokeRect edge (21,6) %v", g)
	}
	if g := got.at(27, 7); g != [4]int{0x12, 0x34, 0x56, 255} {
		t.Errorf("strokeRect interior %v", g)
	}
	if got.Webp != "data:image/png;base64," {
		t.Errorf("unsupported type should fall back to PNG: %q", got.Webp)
	}
	if j := decodeDataURL(t, got.Jpeg, "image/jpeg"); j.Bounds().Dx() != 40 {
		t.Errorf("JPEG bounds %v", j.Bounds())
	}
	if got.Empty != "data:," {
		t.Errorf("zero-width canvas: %q, want data:,", got.Empty)
	}
	blank := decodeDataURL(t, got.Blank, "image/png")
	if b := blank.Bounds(); b.Dx() != 3 || b.Dy() != 2 {
		t.Errorf("blank canvas PNG %v", b)
	}
	if _, _, _, a := blank.At(1, 1).RGBA(); a != 0 {
		t.Errorf("blank canvas should be transparent black")
	}
}

func TestCanvasPathsStrokesClipAndText(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got struct {
		Line, Hole, Clip, Resized pixels
		Ink                       int
		InkBox                    [4]int
		Styles                    []string
	}
	evalTo(t, p, `
		const c = document.getElementById("c");
		const ctx = c.getContext("2d");
		const read = () => { const i = ctx.getImageData(0, 0, 40, 30); return { W: 40, H: 30, Data: Array.from(i.data) }; };
		ctx.beginPath(); ctx.moveTo(2, 10); ctx.lineTo(30, 10); ctx.lineWidth = 2; ctx.strokeStyle = "#000"; ctx.stroke();
		const line = read();

		ctx.clearRect(0, 0, 40, 30);
		ctx.beginPath(); ctx.rect(0, 0, 20, 20); ctx.rect(5, 5, 10, 10);
		ctx.fillStyle = "blue"; ctx.fill("evenodd");
		const hole = read();

		ctx.clearRect(0, 0, 40, 30);
		ctx.save();
		ctx.beginPath(); ctx.rect(10, 10, 5, 5); ctx.clip();
		ctx.fillStyle = "red"; ctx.fillRect(0, 0, 40, 30);
		ctx.restore();
		ctx.fillStyle = "lime"; ctx.fillRect(30, 0, 2, 2); // clip gone after restore
		const clip = read();

		ctx.clearRect(0, 0, 40, 30);
		ctx.fillStyle = "black"; ctx.font = "20px sans-serif";
		ctx.fillText("Hi", 2, 22);
		const t = read();
		let ink = 0, box = [99, 99, -1, -1];
		for (let y = 0; y < 30; y++) for (let x = 0; x < 40; x++) {
			if (t.Data[(y * 40 + x) * 4 + 3] > 0) {
				ink++; box = [Math.min(box[0], x), Math.min(box[1], y), Math.max(box[2], x), Math.max(box[3], y)];
			}
		}

		const styles = [];
		ctx.fillStyle = "red"; styles.push(ctx.fillStyle);
		ctx.fillStyle = "not a colour"; styles.push(ctx.fillStyle);
		ctx.fillStyle = "rgba(0, 0, 255, 0.5)"; styles.push(ctx.fillStyle);
		ctx.globalAlpha = 2; styles.push(String(ctx.globalAlpha));
		ctx.lineWidth = -1; styles.push(String(ctx.lineWidth));

		ctx.fillRect(0, 0, 40, 30);
		c.width = 40; // setting the size clears the bitmap and resets state
		styles.push(ctx.fillStyle);
		return { Line: line, Hole: hole, Clip: clip, Resized: read(), Ink: ink, InkBox: box, Styles: styles };`, &got)
	black, clear := [4]int{0, 0, 0, 255}, [4]int{0, 0, 0, 0}
	for _, c := range []struct {
		x, y int
		want [4]int
	}{{15, 9, black}, {15, 10, black}, {15, 8, clear}, {15, 11, clear}, {1, 10, clear}, {30, 10, clear}} {
		if g := got.Line.at(c.x, c.y); g != c.want {
			t.Errorf("stroked line (%d,%d) = %v, want %v", c.x, c.y, g, c.want)
		}
	}
	if g := got.Hole.at(2, 2); g != [4]int{0, 0, 255, 255} {
		t.Errorf("evenodd outer %v", g)
	}
	if g := got.Hole.at(10, 10); g != clear {
		t.Errorf("evenodd hole %v", g)
	}
	if g := got.Clip.at(12, 12); g != [4]int{255, 0, 0, 255} {
		t.Errorf("inside clip %v", g)
	}
	if g := got.Clip.at(5, 5); g != clear {
		t.Errorf("outside clip %v", g)
	}
	if g := got.Clip.at(30, 0); g != [4]int{0, 255, 0, 255} {
		t.Errorf("after restore the clip must be gone: %v", g)
	}
	if got.Ink < 20 || got.InkBox[0] < 2 || got.InkBox[3] > 22+6 || got.InkBox[1] < 22-20 {
		t.Errorf("fillText ink %d px in box %v (want glyphs right of x=2, between y=2 and the descent below 22)", got.Ink, got.InkBox)
	}
	want := []string{"#ff0000", "#ff0000", "rgba(0, 0, 255, 0.5)", "1", "2", "#000000"}
	if strings.Join(got.Styles, "|") != strings.Join(want, "|") {
		t.Errorf("styles %q, want %q", got.Styles, want)
	}
	for _, v := range got.Resized.Data {
		if v != 0 {
			t.Fatalf("resizing the canvas must clear it")
		}
	}
}

func TestCanvasTextMetrics(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got map[string]map[string]float64
	evalTo(t, p, `
		const ctx = document.createElement("canvas").getContext("2d");
		const m = (font, align, base, s) => {
			ctx.font = font; ctx.textAlign = align; ctx.textBaseline = base;
			const t = ctx.measureText(s);
			const o = {};
			for (const k of ["width", "actualBoundingBoxLeft", "actualBoundingBoxRight", "actualBoundingBoxAscent",
				"actualBoundingBoxDescent", "fontBoundingBoxAscent", "fontBoundingBoxDescent", "emHeightAscent",
				"emHeightDescent", "alphabeticBaseline", "ideographicBaseline", "hangingBaseline"]) o[k] = t[k];
			o.isTM = t instanceof TextMetrics ? 1 : 0;
			return o;
		};
		return {
			s10: m("10px sans-serif", "start", "alphabetic", "Hello gy"),
			s20: m("20px sans-serif", "start", "alphabetic", "Hello gy"),
			pt15: m("15pt sans-serif", "start", "alphabetic", "Hello gy"),
			center: m("20px sans-serif", "center", "alphabetic", "Hello gy"),
			right: m("20px sans-serif", "right", "alphabetic", "Hello gy"),
			top: m("20px sans-serif", "start", "top", "Hello gy"),
			bottom: m("20px sans-serif", "start", "bottom", "Hello gy"),
			empty: m("20px sans-serif", "start", "alphabetic", ""),
		};`, &got)
	s10, s20 := got["s10"], got["s20"]
	if s10["isTM"] != 1 {
		t.Fatalf("not a TextMetrics")
	}
	if !(s10["width"] > 0) || math.Abs(s20["width"]-2*s10["width"]) > 0.02*s20["width"] {
		t.Errorf("width 10px %v, 20px %v: should scale linearly", s10["width"], s20["width"])
	}
	// 15pt is 20px (CSS Values: 1pt = 4/3 px).
	if math.Abs(got["pt15"]["width"]-s20["width"]) > 1e-6 {
		t.Errorf("15pt width %v != 20px width %v", got["pt15"]["width"], s20["width"])
	}
	for _, k := range []string{"actualBoundingBoxAscent", "actualBoundingBoxDescent", "fontBoundingBoxAscent", "fontBoundingBoxDescent"} {
		if !(s10[k] > 0) || math.Abs(s20[k]-2*s10[k]) > 1.5 {
			t.Errorf("%s 10px %v, 20px %v: positive and scaling with the size", k, s10[k], s20[k])
		}
	}
	if s20["actualBoundingBoxAscent"] > s20["fontBoundingBoxAscent"]+1 || s20["actualBoundingBoxDescent"] > s20["fontBoundingBoxDescent"]+1 {
		t.Errorf("ink box should fit the font box: %v", s20)
	}
	if math.Abs(s20["emHeightAscent"]+s20["emHeightDescent"]-20) > 1e-6 {
		t.Errorf("em height %v + %v, want 20", s20["emHeightAscent"], s20["emHeightDescent"])
	}
	if s20["alphabeticBaseline"] != 0 || !(s20["ideographicBaseline"] < 0) || !(s20["hangingBaseline"] > 0) {
		t.Errorf("baselines relative to alphabetic: %v", s20)
	}
	// Left/right are measured from the alignment point.
	if math.Abs(s20["actualBoundingBoxLeft"]) > 2 || math.Abs(s20["actualBoundingBoxRight"]-s20["width"]) > 2 {
		t.Errorf("start-aligned left %v right %v width %v", s20["actualBoundingBoxLeft"], s20["actualBoundingBoxRight"], s20["width"])
	}
	c := got["center"]
	if math.Abs(c["actualBoundingBoxLeft"]-c["width"]/2) > 2 || math.Abs(c["actualBoundingBoxRight"]-c["width"]/2) > 2 {
		t.Errorf("center-aligned left %v right %v width %v", c["actualBoundingBoxLeft"], c["actualBoundingBoxRight"], c["width"])
	}
	r := got["right"]
	if math.Abs(r["actualBoundingBoxLeft"]-r["width"]) > 2 || math.Abs(r["actualBoundingBoxRight"]) > 2 {
		t.Errorf("right-aligned left %v right %v width %v", r["actualBoundingBoxLeft"], r["actualBoundingBoxRight"], r["width"])
	}
	// textBaseline moves the reference line: top puts it at the font's ascent.
	top, bot := got["top"], got["bottom"]
	if top["fontBoundingBoxAscent"] != 0 || math.Abs(top["fontBoundingBoxDescent"]-(s20["fontBoundingBoxAscent"]+s20["fontBoundingBoxDescent"])) > 1e-6 {
		t.Errorf("top baseline font box %v / %v", top["fontBoundingBoxAscent"], top["fontBoundingBoxDescent"])
	}
	if bot["fontBoundingBoxDescent"] != 0 || math.Abs(top["width"]-s20["width"]) > 1e-9 {
		t.Errorf("bottom baseline font descent %v; width must not depend on baseline", bot["fontBoundingBoxDescent"])
	}
	if e := got["empty"]; e["width"] != 0 || e["actualBoundingBoxRight"] != 0 {
		t.Errorf("empty string metrics %v", e)
	}
}

func TestScreenAndVisualViewport(t *testing.T) {
	p := loadPage(t, 1024, 768)
	var got map[string]any
	evalTo(t, p, `
		const o = screen.orientation;
		return {
			w: screen.width, h: screen.height, aw: screen.availWidth, ah: screen.availHeight,
			cd: screen.colorDepth, pd: screen.pixelDepth, type: o.type, angle: o.angle,
			oET: o instanceof EventTarget && typeof o.addEventListener === "function" && typeof o.removeEventListener === "function",
			isScreen: screen instanceof Screen, tag: Object.prototype.toString.call(screen),
			vw: visualViewport.width, vh: visualViewport.height, ol: visualViewport.offsetLeft, ot: visualViewport.offsetTop,
			pl: visualViewport.pageLeft === scrollX, pt: visualViewport.pageTop === scrollY, scale: visualViewport.scale,
			vET: visualViewport instanceof EventTarget && typeof visualViewport.addEventListener === "function"
				&& typeof visualViewport.removeEventListener === "function",
			vvIsIW: visualViewport.width === innerWidth,
		};`, &got)
	want := map[string]any{
		"w": 1024.0, "h": 768.0, "aw": 1024.0, "ah": 768.0, "cd": 24.0, "pd": 24.0,
		"type": "landscape-primary", "angle": 0.0, "oET": true, "isScreen": true, "tag": "[object Screen]",
		"vw": 1024.0, "vh": 768.0, "ol": 0.0, "ot": 0.0, "pl": true, "pt": true, "scale": 1.0, "vET": true, "vvIsIW": true,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	portrait := loadPage(t, 400, 800)
	var typ string
	evalTo(t, portrait, `return screen.orientation.type;`, &typ)
	if typ != "portrait-primary" {
		t.Errorf("400x800 orientation %q, want portrait-primary", typ)
	}
}

func TestPerformanceUserTiming(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got map[string]any
	evalTo(t, p, `
		const out = {};
		out.originOK = Math.abs(performance.timeOrigin + performance.now() - Date.now()) < 1000;
		const s = performance.mark("s", { startTime: 10, detail: { k: 1 } });
		performance.mark("e", { startTime: 35 });
		performance.mark("early", { startTime: 1 });
		out.markIs = s instanceof PerformanceMark && s instanceof PerformanceEntry;
		out.mark = [s.name, s.entryType, s.startTime, s.duration, s.detail.k];
		const m = performance.measure("m", "s", "e");
		out.measure = [m.entryType, m.startTime, m.duration, m instanceof PerformanceMeasure];
		const m2 = performance.measure("m2", { start: "s", duration: 5 });
		out.m2 = [m2.startTime, m2.duration];
		const m3 = performance.measure("m3", { start: 2, end: 9, detail: "d" });
		out.m3 = [m3.startTime, m3.duration, m3.detail];
		out.marks = performance.getEntriesByType("mark").map((e) => e.name);
		out.byName = performance.getEntriesByName("m").map((e) => e.entryType);
		out.byNameType = performance.getEntriesByName("s", "measure").length;
		const all = performance.getEntries();
		out.sorted = all.every((e, i) => i === 0 || all[i - 1].startTime <= e.startTime);
		out.count = all.length;
		try { performance.measure("bad", "nope"); } catch (e) { out.missing = e.name; }
		try { performance.mark("navigationStart"); } catch (e) { out.reserved = e.name; }
		try { performance.mark("neg", { startTime: -1 }); } catch (e) { out.negative = e.name; }
		out.json = Object.keys(s.toJSON()).join(",");
		performance.clearMarks("s");
		out.afterClearOne = performance.getEntriesByType("mark").map((e) => e.name);
		performance.clearMeasures();
		out.afterClearMeasures = performance.getEntriesByType("measure").length;
		performance.clearMarks();
		out.afterClearAll = performance.getEntries().length;
		performance.mark("e", { startTime: 35 });
		out.empty = [[{}, "e"], [null, "e"], [{ other: 1 }, "e"], [undefined, "e"], [{ detail: undefined }, "e"]].map((a) => performance.measure("x", ...a).duration);
		try { performance.measure("x", { start: 1 }, "e"); } catch (e) { out.both = e.name; }
		out.toJSON = typeof performance.toJSON().timeOrigin;
		return out;`, &got)
	check := func(k string, want any) {
		t.Helper()
		g, _ := json.Marshal(got[k])
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("%s = %s, want %s", k, g, w)
		}
	}
	check("originOK", true)
	check("markIs", true)
	check("mark", []any{"s", "mark", 10, 0, 1})
	check("measure", []any{"measure", 10, 25, true})
	check("m2", []any{10, 5})
	check("m3", []any{2, 7, "d"})
	check("marks", []string{"early", "s", "e"})
	check("byName", []string{"measure"})
	check("byNameType", 0)
	check("sorted", true)
	check("count", 8) // with those of the page and that it is visible
	check("missing", "SyntaxError")
	check("empty", []any{35, 35, 35, 35, 35})
	check("both", "TypeError")
	check("reserved", "SyntaxError")
	check("negative", "TypeError")
	check("json", "name,entryType,startTime,duration,detail")
	check("afterClearOne", []string{"early", "e"})
	check("afterClearMeasures", 0)
	check("afterClearAll", 2)
	check("toJSON", "number")
}

func TestNavigatorLanguagesAndHardware(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got map[string]any
	evalTo(t, p, `
		const l = navigator.languages;
		navigator.languages = ["xx"];
		navigator.hardwareConcurrency = 999;
		return {
			langs: l, frozen: Object.isFrozen(l), same: l === navigator.languages, first: l[0] === navigator.language,
			stillLangs: navigator.languages.join(","),
			own: Object.prototype.hasOwnProperty.call(navigator, "languages"),
			onProto: typeof Object.getOwnPropertyDescriptor(Navigator.prototype, "languages").get,
			cpus: navigator.hardwareConcurrency, touch: navigator.maxTouchPoints,
		};`, &got)
	if l, _ := got["langs"].([]any); len(l) != 2 || l[0] != "en-US" || l[1] != "en" {
		t.Errorf("languages %v", got["langs"])
	}
	if got["frozen"] != true || got["same"] != true || got["first"] != true || got["stillLangs"] != "en-US,en" {
		t.Errorf("languages must be one frozen read-only array led by navigator.language: %v", got)
	}
	if got["own"] != false || got["onProto"] != "function" {
		t.Errorf("languages should be a Navigator.prototype accessor: own %v, getter %v", got["own"], got["onProto"])
	}
	if got["cpus"] != float64(runtime.NumCPU()) {
		t.Errorf("hardwareConcurrency %v, want runtime.NumCPU() = %d", got["cpus"], runtime.NumCPU())
	}
	if got["touch"] != 0.0 {
		t.Errorf("maxTouchPoints %v, want 0", got["touch"])
	}
}

func TestMatchMediaQueries(t *testing.T) {
	p := loadPage(t, 1024, 768)
	var got map[string]any
	evalTo(t, p, `
		const q = (s) => matchMedia(s).matches;
		const mql = matchMedia("(MIN-WIDTH:600px)");
		return {
			minW: q("(min-width: 1000px)"), minWNo: q("(min-width: 1100px)"),
			maxW: q("(max-width: 1024px)"), maxWNo: q("(max-width: 1000px)"),
			minH: q("(min-height: 700px)"), maxHNo: q("(max-height: 700px)"), maxH: q("(max-height: 768px)"),
			light: q("(prefers-color-scheme: light)"), dark: q("(prefers-color-scheme: dark)"),
			fine: q("(pointer: fine)"), coarse: q("(pointer: coarse)"), hover: q("(hover: hover)"), none: q("(hover: none)"),
			list: q("print, (min-width: 1px)"), notQ: q("not all and (min-width: 1px)"),
			media: mql.media, multi: matchMedia("screen  and (min-width:600px) ,print").media,
			bad: matchMedia("(min-width: 600px").media, badMatches: matchMedia("(min-width: 600px").matches,
			isMQL: mql instanceof MediaQueryList && mql instanceof EventTarget,
			fns: [mql.addListener, mql.removeListener, mql.addEventListener, mql.removeEventListener].every((f) => typeof f === "function"),
		};`, &got)
	want := map[string]any{
		"minW": true, "minWNo": false, "maxW": true, "maxWNo": false, "minH": true, "maxHNo": false, "maxH": true,
		"light": true, "dark": false, "fine": true, "coarse": false, "hover": true, "none": false,
		"list": true, "notQ": false,
		"media": "(min-width: 600px)", "multi": "screen and (min-width: 600px), print",
		"bad": "not all", "badMatches": false, "isMQL": true, "fns": true,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}

	// A colour scheme change fires "change" on the list through
	// addEventListener, addListener and onchange; removeListener stops one.
	if _, err := p.Runtime.EvalAny(`
		window.__mq = matchMedia("(prefers-color-scheme: dark)");
		window.__ev = [];
		const legacy = (e) => __ev.push("legacy:" + e.matches);
		__mq.addEventListener("change", (e) => __ev.push("listener:" + e.matches + ":" + e.media + ":" + (e instanceof MediaQueryListEvent)));
		__mq.addListener(legacy);
		__mq.onchange = (e) => __ev.push("onchange:" + e.matches);
		window.__legacy = legacy;`); err != nil {
		t.Fatal(err)
	}
	p.SetColorScheme(true)
	if _, err := p.Runtime.EvalAny(`__mq.removeListener(__legacy)`); err != nil {
		t.Fatal(err)
	}
	p.SetColorScheme(false)
	var ev []string
	evalTo(t, p, `return __ev;`, &ev)
	wantEv := "listener:true:(prefers-color-scheme: dark):true|legacy:true|onchange:true|listener:false:(prefers-color-scheme: dark):true|onchange:false"
	if strings.Join(ev, "|") != wantEv {
		t.Errorf("change events\n got %s\nwant %s", strings.Join(ev, "|"), wantEv)
	}
}

func decodeDataURL(t *testing.T, url, mime string) image.Image {
	t.Helper()
	prefix := "data:" + mime + ";base64,"
	if !strings.HasPrefix(url, prefix) {
		t.Fatalf("data URL %.40q does not start with %q", url, prefix)
	}
	b, err := base64.StdEncoding.DecodeString(url[len(prefix):])
	if err != nil {
		t.Fatal(err)
	}
	var img image.Image
	if mime == "image/jpeg" {
		img, err = jpeg.Decode(bytes.NewReader(b))
	} else {
		img, err = png.Decode(bytes.NewReader(b))
	}
	if err != nil {
		t.Fatalf("decode %s: %v", mime, err)
	}
	return img
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The names that DOM's "valid element local name" and "valid attribute local
// name" accept, as Chromium does.
func TestElementAndAttributeNames(t *testing.T) {
	p := loadPage(t, 300, 200)
	var got []string
	evalTo(t, p, `
		const no = [];
		for (const n of ["_", "_a", ":x", "a:b", "é", "a\"b", "a<", "x\u00a0y", "日本-1"]) { try { document.createElement(n) } catch (e) { no.push("refused " + n) } }
		for (const n of ["", "1", "-", "a b", "a/", "a>", "_ b", "_\"", "@"]) { try { document.createElement(n); no.push("took " + n) } catch (e) { if (e.name !== "InvalidCharacterError") no.push(e.name) } }
		const d = document.createElement("div");
		for (const n of ["@click", "a\"", "_", "1", "(x)", "'"]) { try { d.setAttribute(n, "v"); if (d.getAttribute(n) !== "v") no.push("lost " + n) } catch (e) { no.push("refused attribute " + n) } }
		for (const n of ["", "a b", "a=", "a/", "a>"]) { try { d.setAttribute(n, "v"); no.push("took attribute " + n) } catch (e) {} }
		return no;`, &got)
	if len(got) > 0 {
		t.Errorf("%q", got)
	}
}

func TestDropDownSelection(t *testing.T) {
	p := loadPage(t, 300, 200)
	var got []string
	evalTo(t, p, `
		const out = [], f = document.createElement("form");
		document.body.append(f);
		const show = (s) => [s.selectedIndex, s.value, Array.from(s.selectedOptions, (o) => o.value).join("+"), Array.from(s.options, (o) => +o.selected).join(""), new FormData(f).getAll("s").join("+")].join("|");
		const make = (h) => { f.innerHTML = h; return f.firstChild; };
		let s = make("<select name=s><option>a<option>b</select>");
		out.push(show(s));
		s.value = "b"; out.push(show(s));
		s.value = "nothing"; out.push(show(s));
		s.options[1].selected = true; out.push(show(s));
		s.options[1].selected = false; out.push(show(s));
		s.selectedIndex = -1; out.push(show(s));
		out.push(show(make("<select name=s><option disabled>a<optgroup disabled><option>b</optgroup><option>c</select>")));
		out.push(show(make("<select name=s><option disabled selected>a<option>b</select>")));
		out.push(show(make("<select name=s><option selected>a<option selected>b</select>")));
		out.push(show(make("<select name=s size=3><option>a<option>b</select>")));
		out.push(show(make("<select name=s multiple><option>a<option selected>b<option selected>c</select>")));
		out.push(show(make("<select name=s></select>")));
		return out;`, &got)
	want := []string{"0|a|a|10|a", "1|b|b|01|b", "-1|||00|", "1|b|b|01|b", "0|a|a|10|a", "-1|||00|",
		"2|c|c|001|c", "0|a|a|10|", "1|b|b|01|b", "-1|||00|", "1|b|b+c|011|b+c", "-1||||"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// TestPresentation checks the Presentation API of a browser without displays.
func TestPresentation(t *testing.T) {
	p := loadPage(t, 800, 600)
	var got []string
	evalTo(t, p, `
		const name = (f) => { try { f(); return "ok"; } catch (e) { return e.name; } };
		const r = new PresentationRequest(["cast:233637DE", "https://example.test/x"]);
		navigator.presentation.defaultRequest = r;
		window.out = [];
		r.getAvailability().then((a) => out.push("available " + a.value + " " + (a instanceof PresentationAvailability)));
		r.start().catch((e) => out.push("start " + e.name));
		a = [r instanceof EventTarget, navigator.presentation.defaultRequest === r, String(r), r.onconnectionavailable].map(String);
		return a.concat(name(() => new PresentationRequest("https://a.test/")), name(() => new PresentationRequest([])),
			name(() => new PresentationRequest("http://a.test/")), name(() => new PresentationRequest("https://")),
			name(() => new PresentationAvailability()), name(() => { navigator.presentation.defaultRequest = {}; }));`, &got)
	want := []string{"true", "true", "[object PresentationRequest]", "null", "ok", "NotSupportedError", "SecurityError", "SyntaxError", "TypeError", "TypeError"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	evalTo(t, p, `return window.out;`, &got)
	slices.Sort(got)
	if want := []string{"available false true", "start NotFoundError"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Pages take a browser that has ontouchstart for a telephone.
func TestNoTouchHandlers(t *testing.T) {
	p := loadPage(t, 1024, 768)
	var got map[string]any
	evalTo(t, p, `return {
		window: "ontouchstart" in window, document: "ontouchend" in document,
		element: "ontouchstart" in document.documentElement, click: "onclick" in window,
	};`, &got)
	if got["window"] != false || got["document"] != false || got["element"] != false || got["click"] != true {
		t.Errorf("handlers %v", got)
	}
}

// The load of an element is for the element and the document, not the window.
func TestLoadStopsAtDocument(t *testing.T) {
	p := loadPage(t, 1024, 768)
	var got map[string]any
	evalTo(t, p, `
		let seen = "";
		for (const [name, t] of [["window", window], ["document", document]])
			for (const type of ["load", "error"]) t.addEventListener(type, () => { seen += name + " " + type + ","; }, true);
		const img = document.createElement("img");
		document.body.append(img);
		for (const type of ["load", "error"]) img.dispatchEvent(new Event(type));
		const own = seen;
		seen = "";
		window.dispatchEvent(new Event("load"));
		return { own, window: seen };`, &got)
	if got["own"] != "document load,window error,document error," || got["window"] != "window load," {
		t.Errorf("%v", got)
	}
}

// Lists of nodes that a script keeps follow the tree, with Chrome's answers.
func TestLiveLists(t *testing.T) {
	p := loadPage(t, 1024, 768)
	var got []any
	evalTo(t, p, `
		const o = [], p = document.createElement("div"), el = (t) => document.createElement(t);
		p.innerHTML = " <i id=a>1</i> <i id=b>2</i> ";
		const nodes = p.childNodes, kids = p.children, is = p.getElementsByTagName("I"), cs = p.getElementsByClassName("on");
		const names = (l) => Array.from(l, (n) => n.nodeName).join();
		o.push(nodes === p.childNodes, is === p.getElementsByTagName("I"), kids instanceof HTMLCollection, nodes instanceof NodeList);
		o.push(nodes.length, kids.length, is.length, cs.length, cs[0] === undefined);
		p.replaceChild(el("u"), nodes[1]);
		o.push(names(nodes), names(kids), is.length);
		is[0].className = "on"; o.push(cs.length, cs[0] === is[0]);
		is[0].classList.remove("on"); o.push(cs.length, 0 in cs, Object.keys(kids).join());
		const f = document.createDocumentFragment(), fk = f.childNodes;
		f.append(kids[0], kids[0]); o.push(kids.length, names(fk));
		p.append(f); o.push(fk.length, names(kids));
		for (let i = 0; i < 40; i++) p.append(el("i"));
		o.push(is.length, is[40].nodeName, is[41] === undefined, is.item(41), [].slice.call(is, 39).length);
		while (nodes.length) nodes[0].remove();
		o.push(kids.length, is.length, is[3] === undefined, 3 in nodes);
		p.textContent = "x"; o.push(names(nodes));
		const tp = el("template"), tk = tp.content.childNodes; tk.length;
		tp.innerHTML = "<b></b>"; o.push(names(tk));
		const q = p.querySelectorAll("b"); p.innerHTML = "<b></b>"; o.push(q.length, names(kids));
		return o;`, &got)
	want := `[true true true true 5 2 2 0 true #text,U,#text,I,#text U,I 1 1 true 0 false 0,1 1 U 0 I,U 41 I true <nil> 2 0 0 true false #text B 0 B]`
	if s := fmt.Sprint(got); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}
}
