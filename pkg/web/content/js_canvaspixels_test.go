package content_test

import "testing"

// A canvas in Display P3 has the colors that Chromium 162 gives it.
func TestCanvasWide(t *testing.T) {
	p := loadPage(t, 100, 100)
	const code = `(() => {
		const make = (colorSpace) => { const c = new OffscreenCanvas(8, 8); return c.getContext("2d", { colorSpace }); };
		const at = (x, colorSpace) => { const d = x.getImageData(2, 2, 1, 1, colorSpace && { colorSpace }); return d.colorSpace + " " + [...d.data].join(); };
		const out = [], wide = make("display-p3"), plain = make("srgb");
		const fill = (x, style) => { x.fillStyle = style; x.fillRect(0, 0, 8, 8); };
		fill(wide, "red"); out.push(at(wide), at(wide, "srgb"));
		fill(wide, "rgb(50, 100, 150)"); out.push(at(wide));
		plain.drawImage(wide.canvas, 0, 0); out.push(at(plain));
		fill(wide, wide.createPattern(plain.canvas, "repeat")); out.push(at(wide));
		const d = new ImageData(8, 8, { colorSpace: "display-p3" });
		for (let i = 0; i < 256; i += 4) d.data.set([255, 10, 20, 255], i);
		wide.putImageData(d, 0, 0); out.push(at(wide));
		plain.putImageData(d, 0, 0); out.push(at(plain));
		try { new ImageData(1, 1, { colorSpace: "x" }); } catch (e) { out.push(e.name); }
		return out.join("; ");
	})()`
	const want = "display-p3 234,51,35,255; srgb 255,0,0,255; display-p3 62,99,146,255; srgb 49,100,150,255; display-p3 62,99,146,255; display-p3 255,10,20,255; srgb 255,0,0,255; TypeError"
	if got, err := p.EvalV8(t.Context(), code); err != nil || got != want {
		t.Errorf("%v %v\nwant %s", got, err, want)
	}
}
