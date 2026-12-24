package content

import (
	"fmt"
	"image"
	"testing"
)

// TestEffects looks at points of boxes that Chromium 149 paints alike: round
// corners that aren't, a picture as a border, turns in space and the light and
// dark colors of a drawing.
func TestEffects(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;background:#fff}body>div{position:absolute;box-sizing:border-box}.in{width:100%;height:100%;background:#00f}</style>
<div style="left:10px;top:10px;width:80px;height:40px;background:#f00;border-radius:50%"></div>
<div style="left:110px;top:10px;width:80px;height:40px;background:#f00;border-radius:40px 0 0 0/10px 0 0 0"></div>
<div style="left:210px;top:10px;width:80px;height:40px;border:10px solid #000;border-image:linear-gradient(90deg,#f00 50%,#00f 50%) 1"></div>
<div style="left:10px;top:70px;width:80px;height:60px;perspective:100px"><div class=in style="transform:rotateY(60deg)"></div></div>
<div style="left:110px;top:70px;width:80px;height:60px;transform-style:preserve-3d;transform:rotateY(180deg)"><div style="position:absolute;inset:0;background:#f00;backface-visibility:hidden"></div><div style="position:absolute;inset:0;background:#0f0;backface-visibility:hidden;transform:rotateY(180deg)"></div></div>
<div style="left:210px;top:70px;width:80px;height:60px;transform-style:preserve-3d;transform:rotateY(90deg)"><div style="position:absolute;inset:0;background:#f0f;transform:rotateY(-90deg)"></div></div>
<div style="left:10px;top:150px;width:80px;height:60px;transform-style:preserve-3d"><div style="position:absolute;inset:0;background:#0f0;transform:translateZ(10px)"></div><div style="position:absolute;inset:0;background:#f00;transform:translateZ(5px)"></div></div>
<div style="left:110px;top:150px;width:80px;height:60px;columns:2;column-gap:10px;column-rule:4px solid #f00;font-size:10px;column-fill:auto"><div style="height:60px"></div><div style="height:60px"></div></div>
<div style="left:210px;top:150px;width:80px;height:60px;color-scheme:dark"><svg width=80 height=60 style="fill:light-dark(#f00,#0f0)"><rect width=80 height=60 /></svg></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := renderPage(p)
	for _, c := range []struct {
		x, y int
		want string
	}{
		{14, 18, "ffffff"}, {24, 18, "ff0000"}, {84, 30, "ff0000"}, {115, 12, "ffffff"}, {115, 20, "ff0000"},
		{215, 15, "ff0000"}, {285, 45, "0000ff"}, {250, 30, "ffffff"},
		{22, 60, "0000ff"}, {60, 85, "0000ff"}, {70, 100, "ffffff"}, {150, 100, "00ff00"}, {250, 100, "ff00ff"},
		{50, 180, "00ff00"}, {149, 180, "ff0000"}, {145, 180, "ffffff"}, {155, 180, "ffffff"}, {250, 180, "00ff00"},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}

// TestPageBackground has points that Chromium 149 paints alike: the background
// of the body is behind everything and all over the window, and gradients and
// clip-path take what is written today.
func TestPageBackground(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `
<!doctype html><style>html{border:10px solid #000}body{margin:0;width:200px;height:60px;background:linear-gradient(90deg,#f00 50%,#00f 50%)}body>div{position:absolute}</style>
<div style="left:20px;top:20px;width:40px;height:30px;background:#0f0;z-index:-1"></div>
<div style="left:20px;top:120px;width:200px;height:20px;background:linear-gradient(90deg in hsl longer hue,#f00,#f00)"></div>
<div style="left:20px;top:150px;width:80px;height:60px;background:#0f0;clip-path:path(evenodd,'M0 0H80V60H0z M20 20H60V40H20z')"></div>
<div style="left:120px;top:150px;width:80px;height:60px;background:#0f0;clip-path:path('M0 0H20V60H0z M60 0H80V60H60z')"></div>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(400, 300)
	img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	p.RenderViewport(img, 1, nil)
	for _, c := range []struct {
		x, y int
		want string
	}{
		{30, 30, "00ff00"}, {5, 30, "000000"}, {100, 80, "ff0000"}, {300, 80, "0000ff"}, {5, 250, "0000ff"}, {395, 250, "ff0000"},
		{86, 130, "01ff00"}, {120, 130, "00fbff"},
		{30, 160, "00ff00"}, {60, 180, "ff0000"}, {130, 160, "00ff00"}, {160, 180, "ff0000"}, {190, 180, "00ff00"},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}

// TestBreakClears has the places that Chromium 149 gives what comes after a
// <br> with clear, and clip-path with the shapes of an SVG element.
func TestBreakClears(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><style>body{margin:0;font:16px/20px Arial}i{float:left;width:60px;height:50px}u{float:right;width:40px;height:90px}s{display:inline-block;width:20px;height:20px;vertical-align:top;background:#f00}</style>
<div style="height:60px"><i></i>one<br clear=all><s></s></div>
<div style="float:left;width:120px;height:100px"><i></i><u></u>a<br clear=left><s></s><br clear=all><s></s></div>
<div style="position:absolute;left:200px;top:0;width:60px;background:#00f"><i></i>x<br clear=all></div>
<svg width=0 height=0 style="position:absolute"><clipPath id=Half clipPathUnits=objectBoundingBox><path d="M0 0H.5V1H0z"/></clipPath></svg>
<div style="position:absolute;left:200px;top:100px;width:60px;height:60px;background:#0f0;clip-path:url(#Half)"></div>
<div style="position:absolute;left:200px;top:170px;width:60px;height:60px;background:#0f0;clip-path:url(#none)"></div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := renderPage(p)
	for _, c := range []struct {
		x, y int
		want string
	}{
		{10, 45, "ffffff"}, {10, 60, "ff0000"}, {250, 45, "0000ff"}, {250, 55, "0000ff"},
		{10, 105, "ffffff"}, {10, 125, "ff0000"}, {10, 145, "ffffff"}, {10, 165, "ff0000"},
		{210, 130, "00ff00"}, {250, 130, "ffffff"}, {250, 200, "00ff00"},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}

// TestTableLines has points of merged table borders where Chromium 149 has
// them: dashed, double, hidden and in a table that runs to the left.
func TestTableLines(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `
<!doctype html><style>body{margin:0}table{border-collapse:collapse;position:absolute;top:10px}td{padding:0;width:40px;height:30px}</style>
<table style="left:10px"><tr><td style="border:6px dashed #f00"><td style="border:6px dashed #f00"><tr><td style="border:6px dashed #f00"><td style="border:6px dashed #f00"></table>
<table style="left:120px;border:9px double #00f"><tr><td><td><tr><td><td></table>
<table style="left:10px;top:110px;border:4px solid"><tr><td style="border:hidden"><td></table>
<table dir=rtl style="left:120px;top:110px"><tr><td style="border-left:8px solid #f00;border-right:4px solid #0f0"><td></table>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := renderPage(p)
	const none, red, green, blue, black = "ffffff", "ff0000", "00ff00", "0000ff", "000000"
	for _, c := range []struct {
		x, y int
		want string
	}{
		{14, 13, red}, {26, 13, none}, {60, 13, red}, {121, 50, blue}, {124, 50, none}, {127, 50, blue}, {160, 14, none}, {160, 17, blue},
		{20, 112, none}, {70, 112, black}, {11, 130, none}, {164, 130, red}, {168, 130, none}, {210, 130, green},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}

// TestClonedDecorations has points of an element on two lines that has its
// border on both, and of one that is cut, where Chromium 149 has them.
func TestClonedDecorations(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `
<!doctype html><style>body{margin:0}div{position:absolute;top:10px;width:80px;font:0/20px Arial}s{display:inline-block;width:30px;height:10px;vertical-align:top}b{background:#f00;border:solid #00f;border-width:0 5px;padding:5px 0}.c{box-decoration-break:clone}</style>
<div style="left:10px"><b class=c><s></s><wbr><s></s><wbr><s></s></b></div><div style="left:110px"><b><s></s><wbr><s></s><wbr><s></s></b></div>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := renderPage(p)
	const none, red, blue = "ffffff", "ff0000", "0000ff"
	for _, c := range []struct {
		x, y int
		want string
	}{
		{12, 20, blue}, {17, 20, red}, {77, 20, blue}, {82, 20, none}, {12, 40, blue}, {40, 40, red}, {47, 40, blue}, {52, 40, none},
		{112, 20, blue}, {160, 20, red}, {177, 20, none}, {112, 40, red}, {142, 40, blue}, {150, 40, none},
	} {
		at := img.NRGBAAt(c.x, c.y)
		if got := fmt.Sprintf("%02x%02x%02x", at.R, at.G, at.B); got != c.want {
			t.Errorf("%d,%d: %s, want %s", c.x, c.y, got, c.want)
		}
	}
}
