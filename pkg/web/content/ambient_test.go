package content

import (
	"bytes"
	"image"
	"testing"
)

// A page like YouTube's when it is dark: a small canvas made as large as the
// window behind a player, whose buttons blur what is behind them.
const ambientPage = `<!doctype html><style>
html,body{margin:0;background:#0f0f0f}
#bar{position:fixed;top:0;left:0;right:0;height:30px;background:rgba(15,15,15,.8);backdrop-filter:blur(12px);z-index:2}
#glow{position:absolute;left:40px;top:60px;width:200px;height:100px;transform:scale(1.5,2)}
#glow canvas{position:absolute;inset:0;width:100%;height:100%}
#same{position:absolute;left:-10px;top:10px;width:300px;height:200px}
#same canvas{position:absolute;inset:0;width:100%;height:100%}
.second{opacity:.5}
#pill{position:absolute;left:60px;top:130px;width:120px;height:20px;border-radius:10px;backdrop-filter:blur(8px)}
body{height:1000px}</style>
<div id=bar></div><div id=HOLDER><canvas width=20 height=10></canvas><canvas class=second width=20 height=10></canvas></div><div id=pill></div>
<script>for(const c of document.querySelectorAll('canvas')){const x=c.getContext('2d');for(let i=0;i<20;i++){x.fillStyle='hsl('+(i*18+(c.className?90:0))+' 80% 50%)';x.fillRect(i,0,1,10)}}</script>`

func ambient(t *testing.T, holder string) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", string(bytes.Replace([]byte(ambientPage), []byte("HOLDER"), []byte(holder), 1)), Options{ViewportWidth: 300, ViewportHeight: 240})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// What a transform makes larger looks the same as what is that large.
func TestStretchedCanvases(t *testing.T) {
	var of [2]*image.NRGBA
	for i, holder := range []string{"glow", "same"} {
		of[i] = image.NewNRGBA(image.Rect(0, 0, 600, 480))
		ambient(t, holder).RenderViewport(of[i], 2, nil)
	}
	for i, v := range of[0].Pix {
		if d := int(v) - int(of[1].Pix[i]); d < -1 || d > 1 {
			t.Fatalf("two canvases enlarged by a transform differ from two as large by %d at %d, %d", d, i/4%600, i/4/600)
		}
	}
	if c := of[0].NRGBAAt(300, 400); c == of[0].NRGBAAt(595, 400) || c.R == 15 && c.G == 15 {
		t.Errorf("the canvases aren't there: %v", c)
	}
}

// A part of the page that is painted again looks as it did, also where it cuts
// through something that blurs what is behind it.
func TestPaintPartThroughBlur(t *testing.T) {
	p := ambient(t, "glow")
	img := image.NewNRGBA(image.Rect(0, 0, 600, 480))
	p.RenderViewport(img, 2, nil)
	was := bytes.Clone(img.Pix)
	for _, part := range []image.Rectangle{image.Rect(100, 10, 200, 90), image.Rect(100, 100, 130, 140), image.Rect(0, 200, 300, 240)} {
		painted := p.PaintPart(img, 2, part)
		if !bytes.Equal(img.Pix, was) {
			t.Errorf("%v looks different once painted again", part)
			copy(img.Pix, was)
		}
		if want := image.Rect(2*part.Min.X, 2*part.Min.Y, 2*part.Max.X, 2*part.Max.Y); !want.In(painted) {
			t.Errorf("%v: painted %v", part, painted)
		}
	}
}
