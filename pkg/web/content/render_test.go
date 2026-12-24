package content

import (
	"context"
	"image"
	"image/color"
	"path/filepath"
	"testing"
)

func TestRenderSamplePage(t *testing.T) {
	page := filepath.Join("testdata", "hello", "index.html")
	res, err := Render(context.Background(), page, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) > 0 {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	img := res.Image
	if img.Bounds().Dx() < 800 || img.Bounds().Dy() < 200 {
		t.Fatalf("bounds %v", img.Bounds())
	}
	for _, c := range []color.NRGBA{
		{15, 23, 42, 255},    // page background
		{30, 41, 59, 255},    // card
		{22, 32, 51, 255},    // accent card
		{244, 63, 94, 255},   // mark.png
		{251, 191, 36, 255},  // mark accent
		{11, 18, 32, 255},    // canvas clear
		{125, 211, 252, 255}, // canvas bar
		{229, 57, 53, 255},   // canvas red
		{255, 196, 0, 255},   // canvas gold
	} {
		if !hasExact(img, c) {
			t.Fatalf("missing color %+v", c)
		}
	}
}

func TestPageJavaScriptAndCanvas2D(t *testing.T) {
	html := `<!doctype html><html><head><title>Before</title></head><body>
		<div id="msg">initial</div>
		<canvas id="c" width="40" height="40"></canvas>
		<script id="boot">
			document.title = "After " + document.currentScript.id;
			document.getElementById("msg").textContent = "updated-by-js";
			const ctx = document.getElementById("c").getContext("2d");
			ctx.fillStyle = "#ff0088";
			ctx.fillRect(0, 0, 40, 40);
		</script>
	</body></html>`
	p, err := LoadHTML(context.Background(), "https://example.test/app", html, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.ScriptsRun != 1 {
		t.Fatalf("ScriptsRun = %d, want 1", p.ScriptsRun)
	}
	if p.Title != "After boot" {
		t.Fatalf("Title = %q, want %q", p.Title, "After boot")
	}
	if got := p.Doc.ByID("msg").TextContent(); got != "updated-by-js" {
		t.Fatalf("msg = %q", got)
	}
	img, ok := p.Replaced[p.Doc.ByID("c")].(*image.NRGBA)
	if !ok || !hasExact(img, color.NRGBA{255, 0, 136, 255}) {
		t.Fatalf("expected #ff0088 pixel on canvas 2D")
	}

	pNoJS, err := LoadHTMLWithOptions(context.Background(), "https://example.test/app", html, Options{NoJS: true})
	if err != nil {
		t.Fatal(err)
	}
	if pNoJS.ScriptsRun != 0 || pNoJS.Doc.ByID("msg").TextContent() != "initial" {
		t.Fatalf("NoJS should not run scripts: ScriptsRun=%d msg=%q", pNoJS.ScriptsRun, pNoJS.Doc.ByID("msg").TextContent())
	}
}

func hasExact(img *image.NRGBA, c color.NRGBA) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := img.Pix[y*img.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			i := x * 4
			if row[i] == c.R && row[i+1] == c.G && row[i+2] == c.B && row[i+3] == c.A {
				return true
			}
		}
	}
	return false
}

func TestCanvas2DPath2DSVGAndCompositeOps(t *testing.T) {
	html := `<!doctype html><html><body>
		<canvas id="qr" width="64" height="64"></canvas>
		<script>
			(async () => {
				const loaded = await document.fonts.load("12px TestFont");
				if (!Array.isArray(loaded) || loaded.length) throw new Error("fonts.load found what isn't declared");
				const c = document.getElementById("qr");
				const ctx = c.getContext("2d");
				// Draw SVG Path2D square in top-left (4..24, 4..24)
				ctx.fillStyle = "#000000";
				ctx.fill(new Path2D("M4 4 H24 V24 H4 Z"));
				// source-in recolors ONLY existing drawn pixels to red; outside stays transparent
				ctx.globalCompositeOperation = "source-in";
				ctx.fillStyle = "#ff0000";
				ctx.fillRect(0, 0, 64, 64);
				// source-over draws blue center dot at (40,40)
				ctx.globalCompositeOperation = "source-over";
				ctx.fillStyle = "#0000ff";
				ctx.beginPath();
				ctx.arc(40, 40, 8, 0, 2 * Math.PI);
				ctx.fill();
			})();
		</script>
	</body></html>`
	p, err := LoadHTML(context.Background(), "https://example.test/qr", html, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.Tick()
	p.FlushCanvases()
	img, ok := p.Replaced[p.Doc.ByID("qr")].(*image.NRGBA)
	if !ok || img == nil {
		t.Fatalf("expected synced *image.NRGBA for canvas, got %T", p.Replaced[p.Doc.ByID("qr")])
	}
	// Inside SVG Path2D square -> recolored red by source-in
	if got := img.NRGBAAt(14, 14); got != (color.NRGBA{255, 0, 0, 255}) {
		t.Fatalf("(14,14) = %+v, want red", got)
	}
	// Outside square & arc -> must remain transparent (not filled red by source-in)
	if got := img.NRGBAAt(2, 2); got.A != 0 {
		t.Fatalf("(2,2) = %+v, want transparent", got)
	}
	// Center of blue arc -> blue
	if got := img.NRGBAAt(40, 40); got != (color.NRGBA{0, 0, 255, 255}) {
		t.Fatalf("(40,40) = %+v, want blue", got)
	}
}
