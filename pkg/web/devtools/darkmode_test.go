package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// darkPictures are the pictures of the page for automatic dark mode, by what they are.
func darkPictures(t *testing.T) map[string]string {
	made := map[string]string{}
	add := func(name string, w, h int, at func(x, y int) color.NRGBA) {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, at(x, y))
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		made["/"+name+".png"] = b.String()
	}
	disc := func(c color.NRGBA) func(x, y int) color.NRGBA {
		return func(x, y int) color.NRGBA {
			if (x-16)*(x-16)+(y-16)*(y-16) < 100 {
				return c
			}
			return color.NRGBA{}
		}
	}
	add("black", 32, 32, disc(color.NRGBA{0, 0, 0, 255}))
	add("grey", 32, 32, disc(color.NRGBA{60, 60, 60, 255}))
	add("white", 32, 32, disc(color.NRGBA{255, 255, 255, 255}))
	add("red", 32, 32, disc(color.NRGBA{200, 0, 0, 255}))
	add("navy", 32, 32, disc(color.NRGBA{30, 34, 48, 255}))
	add("paper", 32, 32, func(x, y int) color.NRGBA { return color.NRGBA{250, 250, 250, 255} })
	add("photo", 32, 32, func(x, y int) color.NRGBA { return color.NRGBA{uint8(x * 8), uint8(y * 8), uint8((x ^ y) * 7), 255} })
	add("greys", 32, 32, func(x, y int) color.NRGBA { v := uint8(x*7 + y); return color.NRGBA{v, v, v, 255} })
	add("few", 32, 32, func(x, y int) color.NRGBA { return color.NRGBA{uint8(100 + x*3), uint8(100 + y*3), 110, 255} })
	add("large", 100, 100, func(x, y int) color.NRGBA { return color.NRGBA{A: 255} })
	add("line", 200, 4, func(x, y int) color.NRGBA { return color.NRGBA{40, 40, 40, 255} })
	return made
}

// darkCells are what the page shows, each 40 by 40 pixels in a cell of its own. The color
// looked at is in the middle, or where a cell says.
var darkCells = [][2]string{
	{"white background", `style="background:#fff"`}, {"grey background", `style="background:#ccc"`}, {"light grey", `style="background:#d8d8d8"`},
	{"dark background", `style="background:#333"`}, {"yellow", `style="background:#ff0"`}, {"pale blue", `style="background:#cde"`}, {"blue", `style="background:#00f"`},
	{"beige", `style="background:beige"`}, {"half white", `style="background:rgba(255,255,255,.5)"`}, {"almost white", `style="background:#f8f8f8"`},
	{"black text", `style="color:#000">T`}, {"grey text", `style="color:#666">T`}, {"light text", `style="color:#aaa">T`}, {"blue text", `style="color:#00e">T`},
	{"red text", `style="color:#c00">T`}, {"green text", `style="color:#060">T`}, {"plain text", `>T`}, {"filled text", `style="-webkit-text-fill-color:#123">T`},
	{"text on white", `style="background:#fff;color:#222">T`}, {"text on black", `style="background:#000;color:#fff">T`},
	{"black border", `style="border:20px solid #000"`}, {"grey border", `style="border:20px solid #ccc"`}, {"white border", `style="border:20px solid #fff"`},
	{"blue border", `style="border:20px solid #0000c0"`}, {"red border", `style="border:20px solid #a00"`}, {"border on white", `style="border:18px solid #ddd;background:#fff" data-at="5,20"`},
	{"border on grey", `style="border:18px solid #111;background:#777" data-at="5,20"`}, {"pale border", `style="border:20px solid #ffe0b0"`},
	{"outline", `style="outline:20px solid #eee;outline-offset:-20px"`}, {"dark outline", `style="outline:20px solid #222;outline-offset:-20px"`},
	{"shadow", `style="box-shadow:inset 0 0 0 20px #fff"`}, {"dark shadow", `style="box-shadow:inset 0 0 0 20px #111"`},
	{"gradient", `style="background:linear-gradient(#fff,#fff)"`}, {"dark gradient", `style="background:linear-gradient(#111,#111)"`},
	{"two colors", `style="background:linear-gradient(90deg,#fff 50%,#36c 50%)" data-at="30,20"`},
	{"light only", `style="color-scheme:only light;background:#fff"`}, {"text of light only", `style="color-scheme:only light;color:#000;background:#eee">T`},
	{"light", `style="color-scheme:light;background:#fff"`}, {"dark scheme", `style="color-scheme:dark;background:#fff"`}, {"both", `style="color-scheme:light dark;background:#fff"`},
	{"both, text", `style="color-scheme:light dark;color:#000">T`}, {"light-dark()", `style="background:light-dark(#fff,#345)"`}, {"canvas color", `style="background:Canvas"`},
	{"list", `style="background:#fff;display:list-item;list-style:none;color:navy">T`},
	{"svg", `><svg width="40" height="40"><rect width="40" height="40" fill="#222"/></svg>`}, {"svg current", `style="color:#400"><svg width="40" height="40"><rect width="40" height="40" fill="currentColor"/></svg>`},
	{"light svg", `><svg width="40" height="40"><rect width="40" height="40" fill="#eee"/></svg>`}, {"large svg", `><svg width="100" height="100"><rect width="100" height="100" fill="#222"/></svg>`},
	{"black icon", `><img src="black.png">`}, {"grey icon", `><img src="grey.png">`}, {"white icon", `><img src="white.png">`}, {"red icon", `><img src="red.png">`}, {"navy icon", `><img src="navy.png">`},
	{"paper", `><img src="paper.png">`}, {"photo", `><img src="photo.png">`}, {"greys", `><img src="greys.png">`}, {"few colors", `><img src="few.png">`}, {"large picture", `><img src="large.png">`},
	{"line", `><img src="line.png" style="height:40px;width:200px">`}, {"large icon", `><img src="black.png" style="width:80px;height:80px" data-large>`},
	{"icon behind", `style="background:url(black.png) no-repeat"`}, {"icons behind", `style="background:url(black.png)"`}, {"svg picture", `><img src='data:image/svg+xml,<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"><rect width="32" height="32" fill="%23111"/></svg>'>`},
	{"button", `><button style="width:40px;height:40px;border:0;background:#fff;padding:0"></button>`}, {"own button", `><button style="width:40px;height:40px;padding:0"></button>`},
	{"field", `><input style="width:40px;height:40px;box-sizing:border-box">`}, {"check box", `><input type="checkbox" checked style="width:40px;height:40px;margin:0" data-x>`},
	{"table", `><table style="border-collapse:collapse" cellpadding=0><td style="border:20px solid #000">`},
	{"rule", `style="column-rule:20px solid #fff;column-count:2;column-gap:20px;font-size:10px;line-height:20px" data-at="20,10">a<br>b<br>c<br>d`},
	{"line below", `style="font-size:80px;line-height:0;text-decoration:underline #000 30px;text-underline-offset:0;overflow:hidden" data-at="20,10">&nbsp;`},
}

func darkPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>@font-face{font-family:none}body{margin:0}.c{position:absolute;width:40px;height:40px;box-sizing:border-box;overflow:hidden;font:60px/40px Arial}img,svg,button,input{display:block}</style><script>var x = 1;</script>`)
	for i, c := range darkCells {
		text := c[1]
		if strings.HasSuffix(text, ">T") { // a letter that fills the cell
			text = strings.TrimSuffix(text, "T") + `<span style="font-size:120px;margin-left:-20px">&#9608;</span>`
		} else if !strings.Contains(text, ">") {
			text += ">"
		}
		fmt.Fprintf(&b, `<div style="position:absolute;left:%dpx;top:%dpx;width:44px;height:44px"><div class=c %s</div></div>`+"\n", i%16*48+4, i/16*48+4, text)
	}
	return b.String()
}

// TestAutoDarkMode compares what Emulation.setAutoDarkModeOverride makes of the colors of
// a page with what Chromium 162 makes of them.
func TestAutoDarkMode(t *testing.T) {
	files := darkPictures(t)
	files["/"] = darkPage()
	address := site(t, files) + "/"
	ask := func(c asker, name string) string {
		var l []string
		shot := func(what string) {
			if o, ok := c.(*own); ok {
				o.settle(300 * time.Millisecond)
			} else {
				time.Sleep(500 * time.Millisecond)
			}
			var img *image.NRGBA
			if o, ok := c.(*own); ok {
				img = o.picture()
			} else {
				var r struct{ Result struct{ Data []byte } }
				got := c.do("Page.captureScreenshot", "")
				if err := json.Unmarshal([]byte(got[len(got)-1]), &r); err != nil {
					t.Fatal(err)
				}
				p, err := png.Decode(bytes.NewReader(r.Result.Data))
				if err != nil {
					t.Fatal(err)
				}
				img = image.NewNRGBA(p.Bounds())
				draw.Draw(img, img.Rect, p, image.Point{}, draw.Src)
			}
			if dir := os.Getenv("DEVTOOLS_PICTURES"); dir != "" {
				var b bytes.Buffer
				_ = png.Encode(&b, img)
				_ = os.WriteFile(filepath.Join(dir, "dark-"+what+"-"+name+".png"), b.Bytes(), 0o644)
			}
			at := func(name string, x, y int) {
				p := img.NRGBAAt(img.Rect.Min.X+x, img.Rect.Min.Y+y)
				l = append(l, fmt.Sprintf("%s, %s: %d %d %d", what, name, p.R, p.G, p.B))
			}
			at("page", 2, 2)
			for i, c := range darkCells {
				dx, dy := 20, 20
				if _, after, ok := strings.Cut(c[1], `data-at="`); ok {
					_, _ = fmt.Sscanf(after, "%d,%d", &dx, &dy)
				}
				if strings.Contains(c[1], "<img") {
					dx, dy = 16, 16
				}
				at(c[0], i%16*48+4+dx, i/16*48+4+dy)
			}
		}
		said := func(params string) {
			got := c.do("Emulation.setAutoDarkModeOverride", params)
			_, after, _ := strings.Cut(got[len(got)-1], `"result":`)
			l = append(l, params+" "+strings.TrimSuffix(after, "}"))
		}
		c.do("Emulation.setEmulatedMedia", `{"features":[{"name":"prefers-color-scheme","value":"light"}]}`) // not that of this computer
		shot("before")
		said(`{"enabled":true}`)
		shot("on")
		c.do("Emulation.setEmulatedMedia", `{"features":[{"name":"prefers-color-scheme","value":"dark"}]}`)
		shot("prefers dark")
		c.do("Emulation.setEmulatedMedia", `{"features":[{"name":"prefers-color-scheme","value":"light"}]}`)
		c.run("document.body.style.background = '#fff'; document.querySelector('.c').style.background = '#eee'")
		shot("changed")
		c.run("document.documentElement.style.colorScheme = 'only light'")
		shot("only light")
		c.run("document.documentElement.style.colorScheme = ''")
		said(`{"enabled":false}`)
		shot("off")
		said(`{"enabled":true}`)
		said(`{}`)
		shot("not said")
		return strings.Join(l, "\n") + "\n"
	}
	file := filepath.Join("testdata", "darkmode.txt")
	if exe := os.Getenv("DEVTOOLS_CHROMIUM"); exe != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, exe, address), "chromium")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	a, b := strings.Split(ask(newOwn(t, address), "gomium"), "\n"), strings.Split(string(want), "\n")
	if len(a) != len(b) {
		t.Fatalf("got %d lines, want %d", len(a), len(b))
	}
	for i := range a {
		var g, w [3]int
		name, colors, _ := strings.Cut(a[i], ": ")
		_, wants, _ := strings.Cut(b[i], ": ")
		_, _ = fmt.Sscan(colors, &g[0], &g[1], &g[2])
		_, _ = fmt.Sscan(wants, &w[0], &w[1], &w[2])
		far := 0.0
		for k := range g {
			far = max(far, math.Abs(float64(g[k]-w[k])))
		}
		if far > 1 || far == 0 && a[i] != b[i] {
			t.Errorf("%s: got %s, want %s", name, colors, wants)
		}
	}
}
