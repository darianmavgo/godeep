package dom

import (
	"math/rand"
	"strings"
	"testing"

	"godeep/pkg/web/html"
)

// What a document that comes in parts adds up to is the document.
func TestStreamAsWhole(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i, src := range []string{
		`<!doctype html><html lang=en><head><title>a &amp; b</title><style>p > b { }</style></head><body class=x><p>one<p>two</body><!--c--></html> `,
		`<ul><li>a<li>b</ul><b id=x>bold<p>in</b> not</p><table><tr><td>1<div>foster</table>after<html lang=fr><body id=late>`,
		`<b><i><p>1</b>2</i>3</p><a>x<div>y<a>z</div>w<table><b>f<tr>g</table>`,
		`<div><template shadowrootmode=open><slot></slot><p>in</template><i>light</i></div><template><p>a<b>c</template><select><option>a<option>b</select>`,
		`<table>  <tbody> x <tr><p>y</table><script>if (1 < 2) {}</script><svg><g><path/></g></svg><pre>
line</pre>`,
	} {
		whole, err := Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		whole.AttachShadowRoots()
		want := whole.OuterHTML()
		for try := range 300 {
			s := NewStream(true)
			for rest, last := src, false; !last; {
				n := min(1, len(rest))
				if try > 0 && n > 0 {
					n = 1 + r.Intn(len(rest))
				}
				last = n == 0
				ps, err := s.Write(rest[:n], last)
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range ps {
					p.Add()
				}
				rest = rest[n:]
			}
			if got := s.Doc().OuterHTML(); got != want {
				t.Fatalf("document %d, try %d:\n got %s\nwant %s", i, try, got, want)
			}
			s.Doc().Walk(func(n *Node) {
				for _, k := range n.Children {
					if k.Parent != n || k.Owner != s.Doc() {
						t.Fatalf("document %d: %s in %s", i, k.Tag, n.Tag)
					}
				}
			})
		}
	}
}

func FuzzStream(f *testing.F) {
	f.Add("<b><i><p>1</b>2</i>3</p><a>x<div>y<a>z</div>w<table><b>f<tr>g</table>", 3)
	f.Add("<ul><li>a<li>b</ul><template shadowrootmode=open><p>x</template><svg><g></svg>", 5)
	f.Fuzz(func(t *testing.T, src string, size int) {
		size = min(max(size, 1), 1000)
		whole, werr := html.Parse(strings.NewReader(src))
		if werr != nil {
			return
		}
		doc := &Node{Type: TypeDocument}
		convertChildren(doc, doc, whole)
		s := NewStream(true)
		for rest, last := src, false; !last; {
			n := min(size, len(rest))
			last = n == 0
			ps, err := s.Write(rest[:n], last)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range ps {
				p.Shadow = false
				p.Add()
			}
			rest = rest[n:]
		}
		if got, want := s.Doc().OuterHTML(), doc.OuterHTML(); got != want {
			t.Fatalf("in parts of %d of %q:\n got %q\nwant %q", size, src, got, want)
		}
	})
}
