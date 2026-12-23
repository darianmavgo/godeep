package content

import (
	"context"
	"image"
	"runtime"
	"testing"
	"time"

	"godeep/pkg/web/dom"
)

func TestPicturesOfRemovedElements(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.test/", `<!doctype html><div id=root></div><script>
	const root = document.getElementById('root');
	const c = document.createElement('canvas'); c.id = 'c'; c.width = c.height = 10;
	const paint = (col) => { const x = c.getContext('2d'); x.fillStyle = col; x.fillRect(0, 0, 10, 10); };
	root.appendChild(c); paint('#ff0000');
	root.insertAdjacentHTML('beforeend', '<svg id=s width=10 height=10><path d="M0 0h10v10H0z"/></svg>');
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	run := func(js string) {
		t.Helper()
		if err := p.Runtime.Eval(js, "test"); err != nil {
			t.Fatal(err)
		}
		p.Layout(400)
	}
	p.Layout(400)
	c, svg := p.Doc.ByID("c"), p.Doc.ByID("s")
	red := func() uint8 {
		img := p.picture(c)
		if img == nil {
			t.Fatal("the canvas has no picture")
		}
		r, _, _, _ := img.At(5, 5).RGBA()
		return uint8(r >> 8)
	}
	if len(p.Replaced) != 2 || red() != 255 {
		t.Fatalf("%d pictures, red %d", len(p.Replaced), red())
	}
	run(`globalThis.kept = [...root.children]; root.textContent = ''`)
	if len(p.Replaced) != 0 || len(p.svgCache) != 0 || red() != 255 {
		t.Errorf("removed: %d pictures, %d svgs, red %d", len(p.Replaced), len(p.svgCache), red())
	}
	run(`paint('#000000')`)
	if len(p.Replaced) != 0 || red() != 0 {
		t.Errorf("drawn while removed: %d pictures, red %d", len(p.Replaced), red())
	}
	run(`kept.forEach((e) => root.appendChild(e))`)
	if p.Replaced[c] == nil || p.Replaced[svg] == nil || red() != 0 || len(p.parked) != 0 {
		t.Errorf("put back: %d pictures, red %d, %d still parked", len(p.Replaced), red(), len(p.parked))
	}
}

// A picture goes with its element once nothing holds the element.
func TestPicturesAreFreed(t *testing.T) {
	doc, err := dom.ParseString(`<body></body>`)
	if err != nil {
		t.Fatal(err)
	}
	p := &Page{Doc: doc, Replaced: map[*dom.Node]image.Image{}}
	for range 50 {
		p.Replaced[&dom.Node{Type: dom.TypeElement, Tag: "img"}] = image.NewNRGBA(image.Rect(0, 0, 100, 100))
	}
	p.sortPictures()
	if len(p.Replaced) != 0 {
		t.Errorf("%d pictures of elements outside the document", len(p.Replaced))
	}
	for i := 0; i < 100 && len(p.parked) > 0; i++ {
		runtime.GC()
		time.Sleep(time.Millisecond)
		p.sortPictures()
	}
	if len(p.parked) != 0 {
		t.Errorf("%d of 50 pictures are kept", len(p.parked))
	}
}
