package devtools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const heldPage = `<!doctype html><title>t</title><style>
body { margin: 0; font: 16px Arial }
.in { position: absolute; width: 180px; height: 180px; border: 5px solid #eee; padding: 7px }
.in > div { width: 30px; height: 20px }
.a { position: absolute; anchor-name: --a; left: 60px; top: 70px; width: 40px; height: 30px }
.t { position: absolute; position-anchor: --a }
</style>
<div class=in style="left:10px;top:30px"><div id=insets style="position:absolute;top:20px;left:30px;right:40px;bottom:10%"></div></div>
<div class=in style="left:230px;top:30px">text<div id=auto style="position:absolute"></div></div>
<div class=in style="left:450px;top:30px"><div id=right style="position:absolute;right:25px;bottom:15px"></div></div>
<div class=in style="left:10px;top:250px;transform:rotate(10deg)"><div id=turned style="position:absolute;top:20px;left:30px"></div></div>
<div class=in style="left:230px;top:250px"><div class=a style="position-anchor:none"></div><div id=area class=t style="position-area:bottom right;right:10px"></div></div>
<div class=in style="left:450px;top:250px"><div class=a></div><div id=span class=t style="position-area:top span-all"></div></div>
<div class=in style="left:10px;top:460px;height:80px"><div class=a style="top:20px"></div><div id=func style="position:absolute;top:anchor(--a bottom);left:anchor(--a right)"></div></div>
<div class=in style="left:230px;top:460px;height:80px"><div class=a style="top:20px"></div><div id=centered class=t style="justify-self:anchor-center;top:anchor(bottom)"></div></div>
<div class=in style="left:450px;top:460px;height:80px;display:grid;align-items:center;justify-items:end"><div id=cell style="position:absolute"></div></div>
<div id=fixed style="position:fixed;right:20px;top:10px;width:30px;height:20px"></div>
<div id=page style="position:absolute;left:700px;top:40px;bottom:30px;width:30px"></div>`

// TestHeldBy: the highlight of an element out of the flow shows what it goes by. Chromium
// tells this to its overlay only, so its pictures are what ours are compared with
// (DEVTOOLS_CHROMIUM and DEVTOOLS_PICTURES as for TestOverlayDrawn).
func TestHeldBy(t *testing.T) {
	at := site(t, map[string]string{"/": heldPage}) + "/"
	o := newOwn(t, at)
	clients := []asker{o}
	dir := os.Getenv("DEVTOOLS_PICTURES")
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" && dir != "" {
		clients = append(clients, newChromium(t, path, at))
	}
	const config = `"highlightConfig":{"imcbHighlightConfig":{"imcbBorderColor":{"r":127,"g":32,"b":210},"imcbBackgroundColor":{"r":127,"g":32,"b":210,"a":0.2},"insetsBackgroundColor":{"r":250,"g":200,"b":0,"a":0.4},
"anchorBorderColor":{"r":26,"g":115,"b":232},"anchorBackgroundColor":{"r":26,"g":115,"b":232,"a":0.3},"showPositionAreaGrid":true,"positionAreaGridLineColor":{"r":0,"g":120,"b":0},"positionAreaActiveRegionColor":{"r":0,"g":200,"b":0,"a":0.3}}}`
	for i, c := range clients {
		c.do("DOM.enable", "")
		c.do("DOM.getDocument", `{"depth":-1}`)
		c.do("Overlay.enable", "")
		l := &sheetNames{site: at}
		for _, one := range heldCases {
			id := one[0]
			c.do("Overlay.highlightNode", l.nodes(t, c, `{"nodeId":"$#`+id+`",`+config+`}`))
			var img *image.NRGBA
			if i == 0 {
				n := o.b.page.Doc.ByID(id)
				info := (highlighter{t: o.s.Nodes(), zoom: 1}).heldBy(n, &heldConfig{ShowPositionAreaGrid: true})
				if info == nil {
					t.Fatalf("%s goes by nothing", id)
				}
				if got := fmt.Sprint(info["imcbBorder"], info["containingBlockBorder"], info["anchorTargets"] != nil, info["positionAreaGrid"] != nil); got != one[1] {
					t.Errorf("%s: got %s, want %s", id, got, one[1])
				}
				img = o.picture()
			} else {
				time.Sleep(400 * time.Millisecond)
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
			if dir != "" {
				var b bytes.Buffer
				_ = png.Encode(&b, img)
				if err := os.WriteFile(filepath.Join(dir, id+[]string{"-gomium", "-chromium"}[i]+".png"), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			c.do("Overlay.hideHighlight", "")
		}
	}
}

// heldCases are the elements, and what is left by their insets, the box that they go by,
// and whether they have an anchor and a grid.
var heldCases = [][2]string{
	{"insets", "[M 45 55 L 169 55 L 169 209.60000610351562 L 45 209.60000610351562 Z] [M 15 35 L 209 35 L 209 229 L 15 229 Z] false false"},
	{"auto", "[M 242 60 L 429 60 L 429 229 L 242 229 Z] [M 235 35 L 429 35 L 429 229 L 235 229 Z] false false"},
	{"right", "[M 455 35 L 624 35 L 624 214 L 455 214 Z] [M 455 35 L 649 35 L 649 229 L 455 229 Z] false false"},
	{"turned", "[M 59.388790130615234 264.5353698730469 L 220.8972625732422 293.013671875 L 190.68247985839844 464.3702392578125 L 29.174007415771484 435.8919372558594 Z] [M 33.31752014160156 239.62977600097656 L 224.37022399902344 273.3175354003906 L 190.68247985839844 464.3702392578125 L -0.37022528052330017 430.6824645996094 Z] false false"},
	{"area", "[M 325 345 L 419 345 L 419 449 L 325 449 Z] [M 235 255 L 429 255 L 429 449 L 235 449 Z] true true"},
	{"span", "[M 455 255 L 649 255 L 649 325 L 455 325 Z] [M 455 255 L 649 255 L 649 449 L 455 449 Z] true true"},
	{"func", "[M 105 505 L 209 505 L 209 559 L 105 559 Z] [M 15 465 L 209 465 L 209 559 L 15 559 Z] false false"},
	{"centered", "[M 235 505 L 429 505 L 429 559 L 235 559 Z] [M 235 465 L 429 465 L 429 559 L 235 559 Z] true false"},
	{"cell", "[M 455 465 L 649 465 L 649 559 L 455 559 Z] [M 455 465 L 649 465 L 649 559 L 455 559 Z] false false"},
	{"fixed", "[M 0 10 L 780 10 L 780 600 L 0 600 Z] [M 0 0 L 800 0 L 800 600 L 0 600 Z] false false"},
	{"page", "[M 700 40 L 800 40 L 800 570 L 700 570 Z] [M 0 0 L 800 0 L 800 600 L 0 600 Z] false false"},
}
