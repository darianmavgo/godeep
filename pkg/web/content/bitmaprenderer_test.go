package content

import (
	"testing"
	"time"
)

// A canvas can show the picture that another one made (ImageBitmapRenderingContext).
// Chromium 162 gives the same answers.
func TestBitmapRenderer(t *testing.T) {
	p := loadHTML(t, `<!doctype html><canvas id=c width=4 height=4></canvas><canvas id=d></canvas><script>
		var made = "";
		(async () => {
			const o = new OffscreenCanvas(4, 4), x = o.getContext("2d");
			x.fillStyle = "#f00"; x.fillRect(0, 0, 4, 4);
			const r = c.getContext("bitmaprenderer"), b = o.transferToImageBitmap();
			r.transferFromImageBitmap(b);
			const px = async () => { const m = await createImageBitmap(c), y = document.createElement("canvas").getContext("2d"); y.drawImage(m, 0, 0); return y.getImageData(1, 1, 1, 1).data.join(); };
			made = r + " " + (r === c.getContext("bitmaprenderer")) + " " + c.getContext("2d") + " " + (r.canvas === c) + " " + b.width + " " + await px();
			try { r.transferFromImageBitmap(b); } catch (e) { made += " " + e.name; }
			try { r.transferFromImageBitmap({}); } catch (e) { made += " " + e.name; }
			r.transferFromImageBitmap(null);
			made += " " + await px();
			d.getContext("2d");
			made += " " + d.getContext("") + " " + d.getContext("bitmaprenderer") + " " + new OffscreenCanvas(1, 1).getContext("bitmaprenderer");
		})().catch((e) => { made += " " + e; });</script>`)
	_ = p.Runtime.Settle(t.Context(), 100*time.Millisecond, 5*time.Second)
	evals(t, p, [][2]string{{`made`, "[object ImageBitmapRenderingContext] true null true 0 255,0,0,255 InvalidStateError TypeError 0,0,0,0 null null [object ImageBitmapRenderingContext]"}})
}
