//go:build ignore

// Generates images.html: a self-contained Gomium image smoke page with every
// currently-decoded raster format and every HTML/CSS embedding path the
// engine understands.
//
//	go run ./gen_images_page.go
package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

type fmtBlob struct {
	Name       string
	MIME       string
	Ext        string
	Data       []byte
	Note       string
	Engine     bool // decoded by programs/gomium/engine/images.go
	StandAlone bool // decoded by DetectAndParse for naked image files
}

func main() {
	outPath := "images.html"
	if len(os.Args) > 1 {
		outPath = os.Args[1]
	}

	formats := []fmtBlob{
		must("PNG", "image/png", "png", encodePNG(swatch(0xe0, 0x40, 0x40)), "stdlib image/png", true, true),
		must("JPEG", "image/jpeg", "jpg", encodeJPEG(swatch(0x40, 0xa0, 0xe0)), "stdlib image/jpeg", true, true),
		must("GIF", "image/gif", "gif", encodeGIF(swatch(0x40, 0xc0, 0x60)), "stdlib image/gif (static)", true, true),
		must("GIF animated", "image/gif", "gif", encodeAnimGIF(), "stdlib image/gif (2 frames; decoder shows frame 1)", true, true),
		must("BMP", "image/bmp", "bmp", encodeBMP(swatch(0xc0, 0x80, 0x20)), "golang.org/x/image/bmp", true, true),
		must("TIFF", "image/tiff", "tif", encodeTIFF(swatch(0x80, 0x40, 0xc0)), "golang.org/x/image/tiff (DetectAndParse only today)", false, true),
		must("WebP", "image/webp", "webp", tinyWebP(), "golang.org/x/image/webp (lossy 1×1)", true, true),
	}

	var b bytes.Buffer
	w := func(s string, a ...any) { fmt.Fprintf(&b, s, a...) }

	w(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Gomium image format smoke test</title>
<style>
  :root {
    --ink: #1a1a1a;
    --muted: #5a5a5a;
    --line: #d0d0d0;
    --bg: #f6f4ef;
    --card: #fff;
    --accent: #0b6e4f;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font: 15px/1.45 "Segoe UI", system-ui, sans-serif;
    color: var(--ink);
    background: var(--bg);
  }
  header {
    padding: 28px 32px 18px;
    border-bottom: 1px solid var(--line);
    background: linear-gradient(180deg, #fff 0%%, var(--bg) 100%%);
  }
  header h1 { margin: 0 0 6px; font-size: 28px; letter-spacing: -0.02em; }
  header p { margin: 0; color: var(--muted); max-width: 62rem; }
  main { padding: 24px 32px 64px; max-width: 1100px; }
  section { margin: 0 0 36px; }
  h2 {
    margin: 0 0 12px;
    font-size: 18px;
    border-bottom: 2px solid var(--accent);
    display: inline-block;
    padding-bottom: 2px;
  }
  .note { color: var(--muted); font-size: 13px; margin: 0 0 14px; }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
    gap: 14px;
  }
  figure {
    margin: 0;
    padding: 12px;
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
  }
  figure img, figure object, figure embed, figure input {
    display: block;
    width: 64px;
    height: 64px;
    image-rendering: pixelated;
    background:
      linear-gradient(45deg, #ddd 25%%, transparent 25%%),
      linear-gradient(-45deg, #ddd 25%%, transparent 25%%),
      linear-gradient(45deg, transparent 75%%, #ddd 75%%),
      linear-gradient(-45deg, transparent 75%%, #ddd 75%%);
    background-size: 12px 12px;
    background-position: 0 0, 0 6px, 6px -6px, -6px 0;
    border: 1px solid #bbb;
  }
  figcaption {
    margin-top: 8px;
    font-size: 12px;
    color: var(--muted);
  }
  figcaption strong { color: var(--ink); display: block; font-size: 13px; }
  .badge {
    display: inline-block;
    margin-top: 4px;
    padding: 1px 6px;
    border-radius: 999px;
    font-size: 10px;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    background: #e8f5ef;
    color: var(--accent);
  }
  .badge.warn { background: #fff3cd; color: #7a5b00; }
  .bg-demo {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
    gap: 14px;
  }
  .bg-swatch {
    height: 96px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background-color: #fff;
    background-repeat: no-repeat;
    background-position: center;
    background-size: 48px 48px;
    position: relative;
  }
  .bg-swatch span {
    position: absolute;
    left: 8px; bottom: 6px;
    font-size: 12px;
    background: rgba(255,255,255,0.85);
    padding: 1px 6px;
    border-radius: 4px;
  }
  ul.list-images { margin: 0; padding-left: 40px; }
  ul.list-images li { margin: 8px 0; }
  .broken { display: flex; gap: 24px; flex-wrap: wrap; align-items: flex-start; }
  .broken figure { min-width: 180px; }
  table.matrix { border-collapse: collapse; width: 100%%; background: #fff; }
  table.matrix th, table.matrix td {
    border: 1px solid var(--line);
    padding: 8px 10px;
    text-align: left;
    font-size: 13px;
  }
  table.matrix th { background: #f0eee8; }
  code { font-family: ui-monospace, Consolas, monospace; font-size: 12px; }
  .inline-row img { vertical-align: middle; margin: 0 4px; width: 24px; height: 24px; }
  picture img { width: 64px; height: 64px; }
</style>
</head>
<body>
<header>
  <h1>Gomium image format smoke test</h1>
  <p>
    Self-contained page: every raster format Gomium currently decodes, embedded as
    <code>data:</code> URLs, exercised through every HTML/CSS image path the engine
    knows (<code>&lt;img&gt;</code>, CSS <code>background-image</code>,
    <code>list-style-image</code>, <code>&lt;input type=image&gt;</code>,
    <code>&lt;object&gt;</code>, <code>&lt;embed&gt;</code>, plus broken-image / alt fallbacks).
    Open this file in Gomium.
  </p>
</header>
<main>
`)

	// Coverage matrix
	w(`<section>
  <h2>Decoder coverage</h2>
  <p class="note">Engine = <code>programs/gomium/engine/images.go</code> (in-page images). Standalone = <code>DetectAndParse</code> when opening a naked image file.</p>
  <table class="matrix">
    <tr><th>Format</th><th>MIME</th><th>Engine</th><th>Standalone</th><th>Notes</th></tr>
`)
	for _, f := range formats {
		eng, alone := "yes", "yes"
		if !f.Engine {
			eng = "no"
		}
		if !f.StandAlone {
			alone = "no"
		}
		w(`    <tr><td>%s</td><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td></tr>
`, f.Name, f.MIME, eng, alone, f.Note)
	}
	w(`  </table>
</section>
`)

	// <img>
	w(`<section>
  <h2>&lt;img src="data:…"&gt;</h2>
  <p class="note">Primary replaced-element path. Each swatch is 32×32 (WebP is 1×1 upscaled by CSS).</p>
  <div class="grid">
`)
	for _, f := range formats {
		badge := `<span class="badge">engine</span>`
		if !f.Engine {
			badge = `<span class="badge warn">standalone only</span>`
		}
		w(`    <figure>
      <img src="%s" width="64" height="64" alt="%s sample">
      <figcaption><strong>%s</strong>.%s · %d bytes%s</figcaption>
    </figure>
`, dataURL(f), f.Name, f.Name, f.Ext, len(f.Data), badge)
	}
	w(`  </div>
</section>
`)

	// CSS background-image
	w(`<section>
  <h2>CSS background-image</h2>
  <p class="note">Uses the same data URLs via <code>style="background-image: url(…)"</code>.</p>
  <div class="bg-demo">
`)
	for _, f := range formats {
		if !f.Engine {
			continue
		}
		w(`    <div class="bg-swatch" style="background-image: url(%s)"><span>%s</span></div>
`, dataURL(f), f.Name)
	}
	w(`  </div>
</section>
`)

	// list-style-image
	w(`<section>
  <h2>CSS list-style-image</h2>
  <ul class="list-images">
`)
	for _, f := range formats {
		if !f.Engine {
			continue
		}
		w(`    <li style="list-style-image: url(%s)">list marker from %s</li>
`, dataURL(f), f.Name)
	}
	w(`  </ul>
</section>
`)

	// input type=image
	w(`<section>
  <h2>&lt;input type="image"&gt;</h2>
  <p class="note">Form replaced element; engine treats it like <code>&lt;img&gt;</code>.</p>
  <div class="grid">
`)
	for _, f := range formats {
		if !f.Engine {
			continue
		}
		w(`    <figure>
      <input type="image" src="%s" alt="%s button" width="64" height="64">
      <figcaption><strong>input</strong> %s</figcaption>
    </figure>
`, dataURL(f), f.Name, f.Name)
	}
	w(`  </div>
</section>
`)

	// object / embed
	w(`<section>
  <h2>&lt;object&gt; / &lt;embed&gt;</h2>
  <p class="note">Same image fetch path as <code>&lt;img&gt;</code> (<code>data</code> / <code>src</code>).</p>
  <div class="grid">
`)
	for _, f := range formats {
		if !f.Engine {
			continue
		}
		w(`    <figure>
      <object data="%s" type="%s" width="64" height="64">%s object fallback</object>
      <figcaption><strong>object</strong> %s</figcaption>
    </figure>
    <figure>
      <embed src="%s" type="%s" width="64" height="64">
      <figcaption><strong>embed</strong> %s</figcaption>
    </figure>
`, dataURL(f), f.MIME, f.Name, f.Name, dataURL(f), f.MIME, f.Name)
	}
	w(`  </div>
</section>
`)

	// picture / srcset (may be ignored; still useful as a parse/smoke case)
	png := formats[0]
	webp := formats[len(formats)-1]
	w(`<section>
  <h2>&lt;picture&gt; / srcset</h2>
  <p class="note">Gomium may ignore source selection today; the fallback <code>&lt;img&gt;</code> should still paint.</p>
  <div class="grid">
    <figure>
      <picture>
        <source type="image/webp" srcset="%s">
        <img src="%s" width="64" height="64" alt="picture fallback png">
      </picture>
      <figcaption><strong>picture</strong> webp source → png img</figcaption>
    </figure>
    <figure>
      <img src="%s" srcset="%s 1x, %s 2x" width="64" height="64" alt="srcset png">
      <figcaption><strong>srcset</strong> 1x/2x png</figcaption>
    </figure>
  </div>
</section>
`, dataURL(webp), dataURL(png), dataURL(png), dataURL(png), dataURL(png))

	// Inline SVG (vector; not via image.Decode)
	w(`<section>
  <h2>Inline SVG</h2>
  <p class="note">Not an <code>image.Decode</code> format. Text renderer currently skips <code>&lt;svg&gt;</code>; engine may treat foreign namespaces specially.</p>
  <figure style="display:inline-block;width:auto">
    <svg xmlns="http://www.w3.org/2000/svg" width="120" height="64" viewBox="0 0 120 64" role="img" aria-label="inline svg">
      <rect width="120" height="64" fill="#0b6e4f"/>
      <circle cx="36" cy="32" r="18" fill="#f6f4ef"/>
      <text x="62" y="38" fill="#f6f4ef" font-size="16" font-family="sans-serif">SVG</text>
    </svg>
    <figcaption><strong>inline SVG</strong> 120×64</figcaption>
  </figure>
  <figure style="display:inline-block;width:auto;margin-left:14px">
    <img width="120" height="64" alt="svg as img data url"
      src="data:image/svg+xml;utf8,%%3Csvg xmlns='http://www.w3.org/2000/svg' width='120' height='64'%%3E%%3Crect width='120' height='64' fill='%%234040e0'/%%3E%%3Ctext x='20' y='38' fill='white' font-size='16'%%3Esvg+img%%3C/text%%3E%%3C/svg%%3E">
    <figcaption><strong>&lt;img&gt; SVG data URL</strong> (no raster decoder)</figcaption>
  </figure>
</section>
`)

	// Broken images / sizing
	w(`<section>
  <h2>Broken images, alt text, sizing</h2>
  <div class="broken">
    <figure>
      <img src="data:image/png;base64,NOT_VALID" alt="broken png alt text" width="64" height="64">
      <figcaption><strong>broken data URL</strong> should show alt / empty replaced box</figcaption>
    </figure>
    <figure>
      <img src="about:blank" alt="missing resource" width="96" height="48">
      <figcaption><strong>missing src</strong> with explicit width/height</figcaption>
    </figure>
    <figure>
      <img src="%s" alt="intrinsic size png">
      <figcaption><strong>no width/height</strong> use intrinsic 32×32</figcaption>
    </figure>
    <figure>
      <img src="%s" width="128" height="32" alt="forced aspect">
      <figcaption><strong>forced 128×32</strong> CSS/HTML size override</figcaption>
    </figure>
  </div>
  <p class="inline-row">Inline with text:
    before
    <img src="%s" width="24" height="24" alt="inline png">
    mid
    <img src="%s" width="24" height="24" alt="inline jpeg">
    after.
  </p>
</section>
`, dataURL(png), dataURL(png), dataURL(png), dataURL(formats[1]))

	w(`<section>
  <h2>How to use</h2>
  <p class="note">
    From the repo root:
    <code>gomium images.html</code>
    then open
    <code>%s</code>
    (or pass the path on the command line). For a naked-file check of TIFF/WebP/etc.,
    drop the corresponding bytes next to this page later — this HTML keeps everything inlined.
  </p>
</section>
</main>
</body>
</html>
`, filepath.ToSlash(outPath))

	if err := os.WriteFile(outPath, b.Bytes(), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("wrote %s (%d bytes, %d formats)\n", outPath, b.Len(), len(formats))
}

func must(name, mime, ext string, data []byte, note string, engine, alone bool) fmtBlob {
	if len(data) == 0 {
		fatal(fmt.Errorf("empty blob for %s", name))
	}
	return fmtBlob{Name: name, MIME: mime, Ext: ext, Data: data, Note: note, Engine: engine, StandAlone: alone}
}

func dataURL(f fmtBlob) string {
	return "data:" + f.MIME + ";base64," + base64.StdEncoding.EncodeToString(f.Data)
}

func swatch(r, g, b uint8) *image.RGBA {
	const n = 32
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			c := color.RGBA{R: r, G: g, B: b, A: 255}
			// Checker + diagonal so scaling artifacts are obvious.
			if (x/4+y/4)%2 == 0 {
				c.R = r / 2
				c.G = g / 2
				c.B = b / 2
			}
			if x == y || x+y == n-1 {
				c = color.RGBA{255, 255, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(img image.Image) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

func encodeGIF(img image.Image) []byte {
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

func encodeAnimGIF() []byte {
	a := swatch(0xe0, 0x40, 0x40)
	b := swatch(0x40, 0x40, 0xe0)
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image:     []*image.Paletted{toPaletted(a), toPaletted(b)},
		Delay:     []int{50, 50},
		LoopCount: 0,
	}); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

func toPaletted(src *image.RGBA) *image.Paletted {
	b := src.Bounds()
	p := color.Palette{
		color.RGBA{0, 0, 0, 255},
		color.RGBA{255, 255, 255, 255},
		color.RGBA{0xe0, 0x40, 0x40, 255},
		color.RGBA{0x40, 0x40, 0xe0, 255},
		color.RGBA{0x70, 0x20, 0x20, 255},
		color.RGBA{0x20, 0x20, 0x70, 255},
	}
	dst := image.NewPaletted(b, p)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(x, y, src.At(x, y))
		}
	}
	return dst
}

func encodeBMP(img image.Image) []byte {
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, img); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

func encodeTIFF(img image.Image) []byte {
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, img, nil); err != nil {
		fatal(err)
	}
	return buf.Bytes()
}

// tinyWebP is a minimal lossy 1×1 VP8 WebP (red-ish) that x/image/webp decodes.
func tinyWebP() []byte {
	// RIFF/WEBP/VP8 bitstream, 1×1.
	return []byte{
		0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x20,
		0x18, 0x00, 0x00, 0x00, 0x30, 0x01, 0x00, 0x9d, 0x01, 0x2a, 0x01, 0x00, 0x01, 0x00, 0x02, 0x00,
		0x34, 0x25, 0xa4, 0x00, 0x03, 0x70, 0x00, 0xfe, 0xfb, 0x94, 0x00, 0x00,
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "gen_images_page: %v\n", err)
	os.Exit(1)
}
