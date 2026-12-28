package content

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// The boxes of testdata/containers.html are where Chrome has them.
func TestContainersAsInChrome(t *testing.T) { boxesAsInChrome(t, "containers") }

// So are pictures that say what shape they have, but not how big they are.
func TestShapedPicturesAsInChrome(t *testing.T) { boxesAsInChrome(t, "shapes") }

func boxesAsInChrome(t *testing.T, page string) {
	src, err := os.ReadFile("testdata/" + page + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + page + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", string(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	p.SetViewport(1000, 800)
	p.LayoutBox(1000, nil)
	var els []*dom.Node
	p.Doc.First("body").Walk(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.Tag != "body" {
			els = append(els, n)
		}
	})
	for i, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")), "\n") {
		var name string
		var w [4]float64
		if _, err := fmt.Sscan(line, &name, &w[0], &w[1], &w[2], &w[3]); err != nil {
			t.Fatal(line, err)
		}
		if name == "body" {
			continue
		}
		if len(els) == 0 || els[0].Tag != name {
			t.Fatalf("line %d: no element for %s", i+1, line)
		}
		var g [4]float64
		g[0], g[1], g[2], g[3], _ = p.Rect(els[0])
		for j := range g {
			if math.Abs(g[j]-w[j]) > 1 {
				t.Errorf("line %d: <%s> is at %.1f, want %.1f", i+1, name, g, w)
				break
			}
		}
		els = els[1:]
	}
}

const resizing = `<!doctype html><style>body{margin:0} #c{container-type:inline-size} #a{width:10px;height:10px}
@container (min-width:500px){#a{width:200px}} #u{width:10cqw}</style>
<div id="c"><div id="a"></div><div id="u"></div></div>`

// What is in a container follows the width of the window.
func TestContainerIsResized(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", resizing, nil)
	if err != nil {
		t.Fatal(err)
	}
	width := func(id string) float64 {
		_, _, w, _, _ := p.Rect(p.Doc.ByID(id))
		return w
	}
	see := func(vw, a, u float64) {
		t.Helper()
		p.SetViewport(vw, 600)
		p.LayoutBox(vw, nil)
		if ga, gu := width("a"), width("u"); ga != a || gu != u {
			t.Errorf("in %v: %v and %v wide, want %v and %v", vw, ga, gu, a, u)
		}
	}
	see(800, 200, 80)
	see(600, 200, 60)
	see(400, 10, 40)
	see(700, 200, 70)
}

// A script that asks for a style or a size gets the one with the layout.
func TestContainerInScript(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", resizing+`<p id="out"></p><script>
const c = document.getElementById('c'), a = document.getElementById('a'), out = [];
const moves = []; document.addEventListener('transitionrun', (e) => moves.push(e.propertyName));
a.style.transition = 'width 1ms'; c.offsetWidth; // nothing moves to where the first layout puts it
out.push(moves.length); a.style.transition = '';
c.style.width = '600px'; out.push(getComputedStyle(a).width, a.offsetWidth);
c.style.width = '300px'; out.push(getComputedStyle(a).width, a.offsetWidth, document.getElementById('u').offsetWidth);
c.style.containerType = 'normal'; c.style.width = '600px'; out.push(a.offsetWidth);
c.style.container = 'side / size'; out.push(getComputedStyle(c).containerType, getComputedStyle(c).containerName, c.offsetHeight, a.offsetWidth);
out.push(CSS.supports('container-type', 'inline-size'), CSS.supports('width', '10cqw'), CSS.supports('container-type', 'wide'));
document.getElementById('out').textContent = out.join(' ');
</script>`, Options{Settle: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	want := "0 200px 200 10px 10 30 10 size side 0 200 true true false"
	if got := p.Doc.ByID("out").TextContent(); got != want {
		t.Errorf("%s\nwant %s %v", got, want, p.JSErrors)
	}
}

// What the first layout puts in place doesn't move there; a later one does.
func TestContainerMotion(t *testing.T) {
	got := motionLog(t, `<style>#p { container-type: inline-size; width: 600px } #a { transition: width .1s }
		@container (min-width: 500px) { #a { width: 200px } }</style><script>
		hear(p, "transitionend"); a.offsetWidth; log.push(a.offsetWidth);
		setTimeout(() => { log.push(a.offsetWidth); p.style.width = "300px" }, 200)</script>`)
	if want := "200 200 transitionend:width@300/0.1"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestDecodeData(t *testing.T) {
	for in, want := range map[string]string{
		"data:,a%20b": "a b", "data:image/svg+xml,<svg width='100%' height='5%'/>": "<svg width='100%' height='5%'/>",
		"data:;base64,YWI=": "ab", "data:;base64,YWI": "ab", "data:;base64,YW%49%3D": "ab", "data:;base64,Y W\nI=": "ab", "data:,%": "%",
	} {
		if got, err := decodeData(in); string(got) != want || err != nil {
			t.Errorf("%s: %q, %v; want %q", in, got, err, want)
		}
	}
}

// Asking for the style of an element that is in no container doesn't take a
// layout, though the page has one.
func TestStyleOutsideContainersNeedsNoLayout(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", resizing+`<p id="out" style="color: red"></p>`, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p.LayoutBox(800, nil)
	out, in := p.Doc.ByID("out"), p.Doc.ByID("a")
	out.SetAttr("style", "color: lime; height: 9px")
	p.StyleChanged()
	if got := p.ComputedStyle(out, "color"); got != "rgb(0, 255, 0)" || !p.boxDirty {
		t.Errorf("outside: %s, laid out %v", got, !p.boxDirty)
	}
	if p.ComputedStyle(in, "color"); p.boxDirty {
		t.Error("in a container: not laid out")
	}
}
