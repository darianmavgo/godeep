package gofar

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func buildPage(t *testing.T, src string) *Block {
	t.Helper()
	doc, err := DetectAndParse("page.html", []byte(src))
	if err != nil || doc.Blocks == nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	return doc.Blocks
}

func TestBlocksStopAtFourLayers(t *testing.T) {
	page := buildPage(t, `<!doctype html><body>
		<main><section><article><div><p>deep <a href="/x">link</a> text</p><img src="a.png"></div></article></section></main>
		<p>Hello <b>world</b>, again.</p></body>`)
	if d := page.Depth(); d != MaxLayers {
		t.Fatalf("Depth = %d, want %d", d, MaxLayers)
	}
	var deep *Block
	page.Walk(func(b *Block) {
		if b.Tag == "div" {
			deep = b
		}
		if b.Tag == "p" && b.Layer > MaxLayers {
			t.Errorf("a <p> got a box at layer %d", b.Layer)
		}
	})
	if deep == nil || deep.Layer != 4 {
		t.Fatalf("the <div> should be the layer-4 box: %+v", deep)
	}
	if got := deep.Text(); !strings.Contains(got, "deep link text") {
		t.Errorf("flattened text = %q", got)
	}
	var link, img bool
	deep.Walk(func(b *Block) {
		for _, s := range b.Spans {
			link = link || (s.Href == "/x" && s.Text == "link")
		}
		img = img || (b.Kind == BlockImage && b.Src == "a.png")
	})
	if !link || !img {
		t.Errorf("deep content lost its link (%v) or image (%v)", link, img)
	}
	last := page.Children[len(page.Children)-1]
	if got := last.Text(); got != "Hello world, again." {
		t.Errorf("inline spacing: %q", got)
	}
}

func TestBlocksStructure(t *testing.T) {
	page := buildPage(t, `<body><h2>Title</h2><ol><li>one</li><li>two</li></ol>
		<table><tr><th>k</th><th>v</th></tr><tr><td>a</td><td>1</td></tr></table>
		<pre>line 1
  line 2</pre><script>bad()</script><div hidden>secret</div></body>`)
	kinds := []BlockKind{}
	for _, c := range page.Children {
		kinds = append(kinds, c.Kind)
	}
	if want := []BlockKind{BlockHeading, BlockList, BlockTable, BlockPre}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if page.Children[0].Level != 2 {
		t.Error("h2 level")
	}
	if l := page.Children[1]; !l.Ordered || l.Children[1].Index != 2 {
		t.Error("ordered list numbering")
	}
	if tb := page.Children[2]; len(tb.Children) != 2 || !tb.Children[0].Children[0].Header {
		t.Errorf("table rows: %d", len(tb.Children))
	}
	if got := page.Children[3].Text(); got != "line 1\n  line 2" {
		t.Errorf("pre = %q", got)
	}
	if strings.Contains(page.Text(), "bad()") || strings.Contains(page.Text(), "secret") {
		t.Error("script or hidden content shown")
	}
}

func TestResolveHrefLocal(t *testing.T) {
	cases := [][3]string{
		{"ram:site/index.html", "img/a.png", "ram:site/img/a.png"},
		{"/home/u/page.html", "../b.png", "/home/b.png"},
		{"ram:site/index.html", "#top", "ram:site/index.html"},
		{"https://ex.com/a/b.html", "c.png", "https://ex.com/a/c.png"},
	}
	for _, c := range cases {
		if got := ResolveHref(c[0], c[1]); got != c[2] {
			t.Errorf("ResolveHref(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestLoadImagesLocal(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "page.html")
	// A 1x1 PNG as a data URL and the same bytes as a file beside the page.
	const pix = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	if err := os.WriteFile(page, []byte(`<body><img src="data:image/png;base64,`+pix+`"><div><img src="dot.png"></div></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := decodeDataURL("data:image/png;base64," + pix)
	if err := os.WriteFile(filepath.Join(dir, "dot.png"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(context.Background(), page, os.ReadFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	doc.Blocks.Walk(func(b *Block) {
		if b.Kind == BlockImage && b.Image != nil {
			n++
		}
	})
	if n != 2 {
		t.Errorf("%d of 2 images loaded", n)
	}
}
