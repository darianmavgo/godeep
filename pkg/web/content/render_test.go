package content

import (
	"context"
	"image"
	"image/color"
	"path/filepath"
	"testing"
)

func TestRenderSamplePage(t *testing.T) {
	page := filepath.Join("..", "examples", "hello", "index.html")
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
		{11, 18, 32, 255},    // wasm clear
		{125, 211, 252, 255}, // wasm bar
		{229, 57, 53, 255},   // wasm red
		{255, 196, 0, 255},   // wasm gold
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
