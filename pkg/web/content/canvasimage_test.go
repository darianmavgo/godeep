package content

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// canvasCases are async functions that draw pictures into canvases, and what
// they give in Chromium. quad.png is 4 by 4: red and green above, blue and
// half-transparent white below.
var canvasCases = []scriptCase{
	{"whole", `async () => { const c = C(4, 4); c.drawImage(await I("/quad.png"), 0, 0); return at(c, 0, 0, 3, 0, 0, 3) }`, `255,0,0,255 0,255,0,255 0,0,255,255`},
	{"alpha", `async () => { const c = C(4, 4); c.drawImage(await I("/quad.png"), 0, 0); return at(c, 3, 3) }`, `255,255,255,128`},
	{"offset", `async () => { const c = C(6, 4); c.drawImage(await I("/quad.png"), 2, -2); return at(c, 0, 0, 2, 0, 4, 2) }`, `0,0,0,0 0,0,255,255 0,0,0,0`},
	{"part", `async () => { const c = C(8, 8); c.drawImage(await I("/quad.png"), 2, 0, 2, 2, 1, 1, 6, 6); return at(c, 0, 0, 1, 1, 6, 6, 7, 7) }`, `0,0,0,0 0,255,0,255 0,255,0,255 0,0,0,0`},
	{"past the edge", `async () => { const c = C(4, 4); c.drawImage(await I("/quad.png"), -4, 0, 8, 4, 0, 0, 4, 4); return at(c, 1, 0, 2, 0) }`, `0,0,0,0 255,0,0,255`},
	{"negative size", `async () => { const c = C(4, 4); c.drawImage(await I("/quad.png"), 4, 4, -4, -4); return at(c, 0, 0, 3, 0) }`, `255,0,0,255 0,255,0,255`},
	{"mirrored", `async () => { const c = C(4, 4); c.scale(-1, 1); c.drawImage(await I("/quad.png"), -4, 0); return at(c, 0, 0, 3, 0) }`, `0,255,0,255 255,0,0,255`},
	{"turned", `async () => { const c = C(4, 4); c.translate(4, 0); c.rotate(Math.PI / 2); c.drawImage(await I("/quad.png"), 0, 0); return at(c, 3, 0, 3, 3, 0, 0) }`, `255,0,0,255 0,255,0,255 0,0,255,255`},
	{"shrunk", `async () => { const c = C(1, 1); c.drawImage(await I("/quad.png"), 0, 0, 4, 2, 0, 0, 1, 1); return at(c, 0, 0) }`, `128,128,0,255`},
	{"sharp", `async () => { const c = C(8, 8); c.imageSmoothingEnabled = false; c.drawImage(await I("/quad.png"), 0, 0, 8, 8); return at(c, 3, 0, 4, 0) }`, `255,0,0,255 0,255,0,255`},
	{"globalAlpha", `async () => { const c = C(4, 4); c.fillStyle = "#fff"; c.fillRect(0, 0, 4, 4); c.globalAlpha = 0.5; c.drawImage(await I("/quad.png"), 0, 0); return at(c, 0, 0) }`, `255,128,128,255`},
	{"clip", `async () => { const c = C(4, 4); c.rect(0, 0, 1, 4); c.clip(); c.drawImage(await I("/quad.png"), 0, 0); return at(c, 0, 0, 1, 0) }`, `255,0,0,255 0,0,0,0`},
	{"canvas", `async () => { const a = C(4, 4), b = C(4, 4); a.fillStyle = "#123456"; a.fillRect(0, 0, 2, 4); b.drawImage(a.canvas, 1, 0); return at(b, 0, 0, 1, 0, 3, 0) }`, `0,0,0,0 18,52,86,255 0,0,0,0`},
	{"itself", `async () => { const a = C(4, 1); a.fillStyle = "#f00"; a.fillRect(0, 0, 1, 1); a.drawImage(a.canvas, 1, 0); a.drawImage(a.canvas, 2, 0); return at(a, 0, 0, 1, 0, 2, 0, 3, 0) }`, `255,0,0,255 255,0,0,255 255,0,0,255 255,0,0,255`},
	{"src changed", `async () => { const c = C(4, 4), i = await I("/quad.png"); i.src = "/quad.png?2"; c.drawImage(i, 0, 0); const now = at(c, 0, 0); await i.decode(); c.drawImage(i, 0, 0); return [now, at(c, 0, 0)].join(" ") }`, `0,0,0,0 255,0,0,255`},
	{"decode of nothing", `async () => { try { await new Image().decode() } catch (e) { return e.name } }`, `EncodingError`},
	{"decode of what is not there", `async () => { const i = await I("/quad.png"); i.src = "/none.png"; try { await i.decode() } catch (e) { return [e.name, i.naturalWidth, i.complete] } }`, `EncodingError,0,true`},
	{"put into the page", `async () => { const i = await I("/quad.png"), s = () => i.naturalWidth + " " + i.complete, o = []; let n = 0; i.onload = () => n++; document.body.append(i); o.push(s()); await new Promise(requestAnimationFrame); o.push(s()); i.remove(); o.push(s()); document.body.append(i); o.push(s()); await new Promise((r) => setTimeout(r, 50)); return o.join() + "," + n }`, `4 true,4 true,4 true,4 true,0`},
	{"put into the page while it loads", `async () => { const i = new Image; let n = 0; i.onload = () => n++; i.src = "/quad.png?w"; document.body.append(i); await i.decode(); await new Promise((r) => setTimeout(r, 50)); return [i.naturalWidth, n] }`, `4,1`},
	{"loaded before", `async () => { await I("/quad.png?b"); const i = new Image; let n = 0; i.onload = () => n++; i.src = "/quad.png?b"; const o = [i.complete, i.naturalWidth, n]; await new Promise((r) => setTimeout(r, 50)); return [...o, n] }`, `true,4,0,1`},
	{"loaded before and changed at once", `async () => { await I("/quad.png?c"); const i = new Image; let n = 0; i.onload = () => n++; i.src = "/quad.png?c"; i.src = "/quad.png?d"; const o = [i.complete, i.naturalWidth]; await new Promise((r) => setTimeout(r, 50)); return [...o, i.naturalWidth, n] }`, `false,0,4,1`},
	{"not loaded", `async () => { const c = C(4, 4); c.drawImage(new Image, 0, 0); return at(c, 0, 0) }`, `0,0,0,0`},
	{"empty canvas", `async () => { try { C(4, 4).drawImage(C(0, 4).canvas, 0, 0) } catch (e) { return e.name } }`, `InvalidStateError`},
	{"not a picture", `async () => { try { C(4, 4).drawImage({}, 0, 0) } catch (e) { return e.name } }`, `TypeError`},

	{"offscreen", `async () => { const o = new OffscreenCanvas(4, 4), c = o.getContext("2d"); c.drawImage(await I("/quad.png"), 0, 0); return [c.constructor.name, c.canvas === o, c instanceof CanvasRenderingContext2D, o.getContext("2d") === c, at(c, 0, 0)] }`, `OffscreenCanvasRenderingContext2D,true,false,true,255,0,0,255`},
	{"offscreen to canvas", `async () => { const o = new OffscreenCanvas(4, 4), c = o.getContext("2d"), d = C(4, 4); c.fillStyle = "#0f0"; c.fillRect(0, 0, 4, 4); d.drawImage(o, 0, 0); return at(d, 3, 3) }`, `0,255,0,255`},
	{"offscreen resized", `async () => { const o = new OffscreenCanvas(1, 1), c = o.getContext("2d"); c.fillRect(0, 0, 9, 9); o.width = 3; return [o.width, at(c, 0, 0)] }`, `3,0,0,0,0`},
	{"offscreen blob", `async () => { const o = new OffscreenCanvas(4, 4), c = o.getContext("2d"); c.fillStyle = "#0f0"; c.fillRect(0, 0, 4, 4); const b = await o.convertToBlob(); const m = await createImageBitmap(b); const d = C(4, 4); d.drawImage(m, 0, 0); return [b.type, m.width, at(d, 0, 0)] }`, `image/png,4,0,255,0,255`},
	{"offscreen transfer", `async () => { const o = new OffscreenCanvas(4, 4), c = o.getContext("2d"); c.fillStyle = "#0f0"; c.fillRect(0, 0, 4, 4); const m = o.transferToImageBitmap(), d = C(4, 4); d.drawImage(m, 0, 0); return [m.width, at(d, 0, 0), at(c, 0, 0), c.fillStyle] }`, `4,0,255,0,255,0,0,0,0,#00ff00`},
	{"offscreen measures", `async () => new OffscreenCanvas(0, 0).getContext("2d").measureText("hello").width > 5`, `true`},

	{"bitmap", `async () => { const m = await createImageBitmap(await I("/quad.png")), c = C(4, 4); c.drawImage(m, 0, 0); return [m, m.width, m.height, at(c, 3, 0)] }`, `[object ImageBitmap],4,4,0,255,0,255`},
	{"bitmap part", `async () => { const m = await createImageBitmap(await I("/quad.png"), 2, 0, 2, 1), c = C(4, 4); c.drawImage(m, 0, 0); return [m.width, m.height, at(c, 0, 0, 2, 0)] }`, `2,1,0,255,0,255 0,0,0,0`},
	{"bitmap resized", `async () => { const m = await createImageBitmap(await I("/quad.png"), { resizeWidth: 8 }); return [m.width, m.height] }`, `8,8`},
	{"bitmap flipped", `async () => { const m = await createImageBitmap(await I("/quad.png"), { imageOrientation: "flipY" }), c = C(4, 4); c.drawImage(m, 0, 0); return at(c, 0, 0, 0, 3) }`, `0,0,255,255 255,0,0,255`},
	{"bitmap closed", `async () => { const m = await createImageBitmap(new ImageData(2, 3)); const w = m.width; m.close(); try { C(1, 1).drawImage(m, 0, 0) } catch (e) { return [w, m.width, e.name] } }`, `2,0,InvalidStateError`},
	{"bitmap of junk", `async () => { try { await createImageBitmap(new Blob(["nope"])) } catch (e) { return e.name } }`, `InvalidStateError`},
	{"fetched", `async () => { const m = await createImageBitmap(await (await fetch("/quad.png")).blob()); return m.width }`, `4`},

	// Pictures of another origin can be drawn, and not read.
	{"cross-origin", `async () => { const c = C(4, 4); c.drawImage(await I(OTHER + "/quad.png"), 0, 0); return [no(() => c.getImageData(0, 0, 1, 1)), no(() => c.canvas.toDataURL())] }`, `SecurityError,SecurityError`},
	{"cross-origin passed on", `async () => { const c = C(4, 4), d = C(4, 4); c.drawImage(await createImageBitmap(await I(OTHER + "/quad.png")), 0, 0); d.drawImage(c.canvas, 0, 0); return no(() => d.getImageData(0, 0, 1, 1)) }`, `SecurityError`},
	{"cross-origin with CORS", `async () => { const c = C(4, 4); c.drawImage(await I(OTHER + "/quad.png?cors", ""), 0, 0); return at(c, 0, 0) }`, `255,0,0,255`},
	{"same picture without CORS", `async () => { const c = C(4, 4); c.drawImage(await I(OTHER + "/quad.png?cors"), 0, 0); return no(() => c.getImageData(0, 0, 1, 1)) }`, `SecurityError`},
	{"crossorigin set later", `async () => { const c = C(4, 4), i = await I(OTHER + "/quad.png"); i.crossOrigin = ""; c.drawImage(i, 0, 0); return [i.complete, i.naturalWidth, no(() => c.getImageData(0, 0, 1, 1)), c.getImageData(0, 0, 1, 1).data.join("")].join() }`, `false,0,read,0000`},
	{"sent to another origin", `async () => { const c = C(4, 4); c.drawImage(await I("/away"), 0, 0); return no(() => c.getImageData(0, 0, 1, 1)) }`, `SecurityError`},
	{"sent to another origin again", `async () => { const c = C(4, 4); c.drawImage(await I("/away"), 0, 0); return no(() => c.getImageData(0, 0, 1, 1)) }`, `SecurityError`},
}

func TestCanvasImages(t *testing.T) {
	quad := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			quad.SetNRGBA(x, y, [4]color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 255, 128}}[y/2*2+x/2])
		}
	}
	var file bytes.Buffer
	if err := png.Encode(&file, quad); err != nil {
		t.Fatal(err)
	}
	serve := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "cors" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(file.Bytes())
	}
	other := httptest.NewServer(http.HandlerFunc(serve))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><script>const OTHER="`+other.URL+`";
			const C = (w, h) => { const c = document.createElement("canvas"); c.width = w; c.height = h; return c.getContext("2d") };
			const I = (src, cors) => new Promise((r, e) => { const i = new Image; if (cors !== undefined) i.crossOrigin = cors; i.onload = () => r(i); i.onerror = () => e(new Error("no picture")); i.src = src });
			const at = (c, ...p) => { const o = []; for (let i = 0; i < p.length; i += 2) o.push(c.getImageData(p[i], p[i + 1], 1, 1).data.join()); return o.join(" ") };
			const no = (f) => { try { f(); return "read" } catch (e) { return e.name } };
		</script>`)
	})
	mux.HandleFunc("/quad.png", serve)
	mux.HandleFunc("/none.png", http.NotFound)
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/quad.png", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	runCases(t, srv.URL, canvasCases)
}
