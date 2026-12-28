package content

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// boxesText is everything that is seen of a layout, a line for each thing.
func boxesText(root *layout.Box, styles map[*dom.Node]*css.Style) []string {
	var out []string
	style := func(n *dom.Node, st *css.Style) string {
		if n == nil {
			return "" // it only holds text
		}
		if styles[n] != nil || st == nil {
			return fmt.Sprintf(" %p", st)
		}
		return fmt.Sprint(" ", st.Color, st.FontWeight, st.FontSize, st.Background) // made by the layout
	}
	name := func(n *dom.Node) string {
		if n == nil {
			return "-"
		}
		return n.Tag + "#" + n.Get("id")
	}
	num := func(v ...float64) string {
		var b strings.Builder
		for _, v := range v {
			// a little more, so that sums made in another order round the same way
			if v = math.Round(v*1000+1e-4) / 1000; v == 0 {
				v = 0 // not -0
			}
			fmt.Fprintf(&b, " %.3f", v)
		}
		return b.String()
	}
	var walk func(b *layout.Box, in string)
	walk = func(b *layout.Box, in string) {
		if b == nil {
			return
		}
		out = append(out, fmt.Sprint(in, name(b.Node), " at", num(b.X, b.Y, b.W, b.H), " content", num(b.ContentW, b.ContentH), " pad", num(b.Pad[:]...),
			" border", num(b.BorderW[:]...), " margin", num(b.Margin[:]...), " ", b.Anon, b.Pinned, b.Layer, b.Focused, " scrolled", num(b.Scrolled[:]...), " layers ", len(b.Layers), style(b.Node, b.Style)))
		for _, l := range b.Layers {
			out = append(out, fmt.Sprint(in, " layer ", name(l.Box.Node), l.Z, num(l.Box.X, l.Box.Y)))
		}
		if b.Turn != nil {
			t := *b.Turn
			out = append(out, fmt.Sprint(in, " turned ", num(t.A, t.B, t.C, t.D, t.OX, t.OY, t.E, t.F, t.G, t.H), t.Away))
		}
		for p := b.Inside; p != nil; p = p.Up {
			out = append(out, fmt.Sprint(in, " inside ", name(p.Box.Node), num(p.Box.X, p.Box.Y, p.Box.W, p.Box.H)))
		}
		for _, ln := range b.Lines {
			out = append(out, fmt.Sprint(in, " line", num(ln.Y, ln.H, ln.Baseline, ln.Full)))
			for _, r := range ln.Runs {
				if r.Img == nil {
					r.Y = 0 // nothing else has a top of its own
				}
				out = append(out, fmt.Sprintf("%s  %q %s%s %p %v", in, r.Text, name(r.Node), num(r.X, r.W, r.Y, r.Rise), r.Face, r.Color))
				walk(r.Box, in+"  ")
			}
			for _, l := range ln.Inlines {
				out = append(out, fmt.Sprintf("%s  inline %s%s%s", in, name(l.Node), num(l.X, l.Y, l.W, l.H), style(l.Node, l.Style)))
			}
		}
		for _, c := range b.Children {
			walk(c, in+" ")
		}
	}
	walk(root, "")
	return out
}

// randomPage is a page of nested boxes of all kinds.
func randomPage(r *rand.Rand) string {
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	var b strings.Builder
	b.WriteString("<!doctype html><style>body { margin: 0; font: 14px/1.3 Arial } ")
	decl := func() string {
		return pick(
			"display: flex", "display: grid", "display: grid; grid-template-columns: auto 1fr", "display: inline-block", "display: block", "display: flex; flex-direction: column", "display: none", "display: inline", "display: flow-root", "display: flex; align-items: baseline", "display: flex; flex-wrap: wrap; align-items: center",
			"width: 120px", "width: 50%", "width: calc(100% - 20px)", "width: min-content", "width: fit-content", "max-width: 150px", "min-width: 80px", "height: 60px", "height: 50%", "min-height: 40px", "max-height: 30px",
			"margin: 10px", "margin: 5px auto", "margin-top: -8px", "margin-bottom: 25px", "padding: 7px", "padding: 0 5%", "border: 2px solid",
			"position: relative; left: 5px", "position: absolute; right: 0; top: 10px", "position: absolute", "position: absolute; bottom: 0", "position: fixed; top: 3px", "position: sticky; top: 0",
			"float: left", "float: right", "clear: both", "overflow: hidden", "overflow: auto; height: 50px", "z-index: 2; position: relative", "opacity: 0.5",
			"font-weight: bold", "font-weight: bold", "font-size: 20px", "letter-spacing: 1px", "white-space: nowrap", "text-align: center", "line-height: 30px", "vertical-align: top", "text-transform: uppercase", "color: red", "background: blue", "visibility: hidden", "box-shadow: 3px 2px 9px 3px red", "outline: 3px solid green; outline-offset: 2px", "filter: blur(2px)",
			"flex: 1", "flex: none", "align-self: center", "order: -1", "justify-content: center", "gap: 6px", "columns: 2", "transform: translate(4px, 3px)", "transform: rotate(10deg)", "position: absolute; transform: rotate(10deg)", "display: list-item; margin-left: 20px",
			"counter-increment: n", "display: table", "display: table-cell", "-webkit-line-clamp: 2; display: -webkit-box; -webkit-box-orient: vertical; overflow: hidden", "aspect-ratio: 2", "direction: rtl")
	}
	for i := range 14 {
		fmt.Fprintf(&b, ".c%d { %s; %s }\n", i, decl(), pick("", decl()))
	}
	if r.IntN(3) == 0 {
		b.WriteString(`.c3::before { content: counter(n) " " } `)
	}
	b.WriteString(`.c4::after { content: "after" } .c5 > * { font-weight: bold } .c6 .c1 { width: 90px }</style>`)
	id := 0
	var tree func(depth int)
	tree = func(depth int) {
		id++
		tag := pick("div", "div", "div", "div", "p", "span", "b", "ul", "button", "section")
		class := ""
		for range r.IntN(3) {
			class += fmt.Sprintf("c%d ", r.IntN(14))
		}
		fmt.Fprintf(&b, `<%s id=e%d class="%s"%s>`, tag, id, class, pick("", "", "", "", "", "", " contenteditable"))
		for range 1 + r.IntN(3) {
			switch {
			case tag == "p" || depth == 0 || r.IntN(3) == 0:
				b.WriteString(pick("some words ", "a longer run of words that takes more than a line of the page ", "x ", "<br>", `<img width=20 height=12>`, `<input size=5>`, "<li>item</li>", "<table><tr><td>one<td>two cells</table>"))
			default:
				tree(depth - 1)
			}
		}
		fmt.Fprintf(&b, "</%s>", tag)
	}
	for range 6 {
		b.WriteString("<div>")
		tree(3)
		b.WriteString("</div>")
	}
	b.WriteString(strings.Repeat("<div>rest</div>", 400)) // so that it pays to leave it
	b.WriteString("<script>1</script>")
	return b.String()
}

// otherText gives n other text, as a script does.
func otherText(r *rand.Rand, p *Page, n *dom.Node) string {
	if !p.inDocument(n) {
		return "gone"
	}
	text := []string{"", "x", "0:07", "other words", "a longer run of other words that takes more than a line of the page"}[r.IntN(5)]
	how := fmt.Sprintf(`(e => { const t = [...e.childNodes].find(c => c.nodeType == 3), s = %q;
		switch (%d) {
		case 0: if (t) { t.data = s; break }
		case 1: e.append(s); break;
		case 2: if (t) t.remove(); break;
		case 3: if (!e.children.length) e.textContent = s; break;
		} })(document.getElementById(%q))`, text, r.IntN(4), n.Get("id"))
	if err := p.Runtime.Eval(how, "test"); err != nil {
		panic(err)
	}
	return n.Get("id") + ": " + how
}

// otherKids has something come into n, leave it or go elsewhere, as a script does.
func otherKids(r *rand.Rand, p *Page, n, to *dom.Node) string {
	what := []string{"<div>new</div>", `<span class="c1 c2">new <b class=c4>words</b></span>`, `<div class="c3 c5"><p class=c7>one<p class=c8>two</div>`, "<ul><li>a<li class=c9>b</ul>", "<li>c",
		`<div class=c10><div class=c11>in</div></div>`, "<table class=c12><tr><td>cell</table>", "<button class=c13>go</button>", "<img width=9 height=9>"}[r.IntN(9)]
	how := fmt.Sprintf(`{ const e = document.getElementById(%q), to = document.getElementById(%q), k = [...e.children], one = k[%d %% (k.length || 1)];
		const t = document.createElement("template"); t.innerHTML = %q;
		switch (%d) {
		case 0: e.append(t.content); break;
		case 1: e.prepend(t.content.firstChild); break;
		case 2: one?.remove(); break;
		case 3: if (one) e.append(one); break;
		case 4: if (to && one && !one.contains(to)) to.append(one); break;
		case 5: { const h = document.createElement("div"); h.attachShadow({mode: "open"}).innerHTML = "<style>i { padding: 4px }</style><i>in</i><slot></slot>"; h.append(...k.slice(0, 1).filter(c => !c.contains(e))); e.append(h); break }
		case 6: { const h = document.createElement("div"), i = document.createElement("p"); e.append(h); h.append(i, "text"); i.className = "c4"; i.append(t.content); if (one) h.append(one); h.firstChild.append("more"); break }
		} }`, n.Get("id"), to.Get("id"), r.IntN(5), what, r.IntN(7))
	if err := p.Runtime.Eval(how, "test"); err != nil {
		panic(err)
	}
	return how
}

// A layout of what is around a change alone is the same as one of the page.
func TestLayoutAround(t *testing.T) {
	kept, steps, kids := 0, 0, 0
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 7))
		src := randomPage(r)
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", src, Options{ViewportWidth: 600, ViewportHeight: 500})
		if err != nil {
			t.Fatal(err)
		}
		p.LayoutBox(600, nil)
		var els []*dom.Node
		p.Doc.Walk(func(n *dom.Node) {
			if strings.HasPrefix(n.Get("id"), "e") {
				els = append(els, n)
			}
		})
		var log []string
		var focused *dom.Node
		for range 12 {
			moved := false
			for range 1 + r.IntN(2) {
				n := els[r.IntN(len(els))]
				switch r.IntN(5) {
				case 0:
					log = append(log, otherText(r, p, n))
					continue
				case 1, 2:
					if p.inDocument(n) {
						log = append(log, otherKids(r, p, n, els[r.IntN(len(els))]))
						moved = true
					}
					continue
				}
				class := fmt.Sprintf("c%d c%d", r.IntN(14), r.IntN(14))
				log = append(log, n.Get("id")+"="+class)
				n.SetAttr("class", class)
			}
			p.stylesDirty = true
			was := p.lastBox
			if r.IntN(4) == 0 {
				focused = nil
				p.Doc.Walk(func(n *dom.Node) {
					if n.Tag == "input" && (focused == nil || r.IntN(3) == 0) {
						focused = n
					}
				})
				log = append(log, fmt.Sprintf("focus %p", focused))
			}
			got := p.LayoutBox(600, focused)
			steps++
			if got == was { // else what is the same was taken over from it
				if kept++; moved {
					kids++
				}
			}
			is := boxesText(got, p.Styles)
			p.lastBox.Forget()
			p.boxDirty = true
			want := boxesText(p.LayoutBox(600, focused), p.Styles)
			for i := range max(len(is), len(want)) {
				if i >= len(is) || i >= len(want) || is[i] != want[i] {
					a, b := "", ""
					if i < len(is) {
						a = is[i]
					}
					if i < len(want) {
						b = want[i]
					}
					t.Errorf("seed %d after %v, line %d:\n got %s\nwant %s\n%s", seed, log, i, a, b, src)
					break
				}
			}
		}
		p.Close()
	}
	t.Logf("%d of %d layouts kept, %d with other children", kept, steps, kids)
	if kept < steps/20 || kids < steps/40 {
		t.Errorf("only %d of %d layouts were kept, %d with other children", kept, steps, kids)
	}
}

// Painting only what is around a change gives the same picture as painting
// the page.
func TestPaintAround(t *testing.T) {
	kept, steps := 0, 0
	img, whole := image.NewNRGBA(image.Rect(0, 0, 600, 500)), image.NewNRGBA(image.Rect(0, 0, 600, 500))
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 11))
		src := randomPage(r)
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", src, Options{ViewportWidth: 600, ViewportHeight: 500})
		if err != nil {
			t.Fatal(err)
		}
		p.motions.shown = true
		p.LayoutBox(600, nil)
		var els []*dom.Node
		p.Doc.Walk(func(n *dom.Node) {
			if strings.HasPrefix(n.Get("id"), "e") {
				els = append(els, n)
			}
		})
		_, h := p.lastBox.Extent()
		y := r.IntN(1 + int(max(0, h-500)))
		p.ScrollTo(0, float64(y))
		img.Rect = image.Rect(0, y, 600, y+500)
		whole.Rect = img.Rect
		p.takeDirty()
		p.RenderViewport(img, 1, nil)
		var log []string
		for range 12 {
			n := els[r.IntN(len(els))]
			switch r.IntN(5) {
			case 0:
				log = append(log, otherText(r, p, n))
			case 1, 2:
				if p.inDocument(n) {
					log = append(log, otherKids(r, p, n, els[r.IntN(len(els))]))
				}
			default:
				class := fmt.Sprintf("c%d c%d", r.IntN(14), r.IntN(14))
				log = append(log, n.Get("id")+"="+class)
				n.SetAttr("class", class)
				p.StyleChanged()
			}
			steps++
			dirty := p.takeDirty()
			parts := p.TakeMoved()
			p.TakeShift()
			if dirty {
				p.RenderViewport(img, 1, nil)
				continue
			}
			kept++
			for _, part := range parts {
				p.PaintPart(img, 1, part)
			}
			p.RenderViewport(whole, 1, nil)
			if i := differ(img.Pix, whole.Pix); i >= 0 {
				t.Errorf("seed %d after %v: another picture at %d, %d, painted %v\n%s", seed, log, i/4%600, y+i/4/600, parts, src)
				break
			}
		}
		p.Close()
	}
	t.Logf("%d of %d pictures kept", kept, steps)
	if kept < steps/20 {
		t.Errorf("only %d of %d pictures were kept", kept, steps)
	}
}

func differ(a, b []byte) int {
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -1
}

// A player's time and bar that change are painted alone.
func TestPaintPlayerTime(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
		body { margin: 0; font: 14px Arial } #player { position: relative; width: 640px; height: 360px; background: #000; color: #fff }
		#controls { position: absolute; bottom: 0; left: 12px; right: 12px; height: 48px }
		#bar { position: absolute; top: 0; height: 3px; background: red }
		#left { display: flex; height: 48px } #time { display: inline-block; line-height: 48px; padding: 0 5px; white-space: nowrap } button { width: 46px }
		</style><div id=player><div id=controls><div id=bar style="width: 1px"></div>
		<div id=left><button>P</button><div id=time><span id=now>0:00</span><span> / </span><span>4:13</span></div></div></div></div>`+
		strings.Repeat("<p>text around it</p>", 200)+`<script>const now = document.getElementById("now"), bar = document.getElementById("bar")</script>`,
		Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.ShowMotion()
	img, whole := image.NewNRGBA(image.Rect(0, 0, 800, 600)), image.NewNRGBA(image.Rect(0, 0, 800, 600))
	p.RenderViewport(img, 1, nil)
	p.takeDirty()
	p.TakeMoved()
	for i, set := range []string{"now.textContent = s", "now.firstChild.data = s", "now.replaceChildren(s)", "now.firstChild.remove(); now.append(s)", "now.innerText = s"} {
		if err := p.Runtime.Eval(fmt.Sprintf(`{ const s = "0:0%d"; %s; bar.style.width = "%dpx" }`, i+1, set, 10*i+20), "test"); err != nil {
			t.Fatal(err)
		}
		if p.takeDirty() {
			t.Errorf("%s: the whole page is painted again", set)
			p.RenderViewport(img, 1, nil)
			p.TakeMoved()
			continue
		}
		size := 0
		for _, r := range p.TakeMoved() {
			size += r.Dx() * r.Dy()
			p.PaintPart(img, 1, r)
		}
		if size == 0 || size > 640*60 {
			t.Errorf("%s: %d pixels are painted again", set, size)
		}
		if p.RenderViewport(whole, 1, nil); differ(img.Pix, whole.Pix) >= 0 {
			t.Errorf("%s: the parts alone give another picture than the whole page", set)
		}
	}
}

// Redrawing a visible canvas inside a scaled/blurred ancestor repaints only
// that ancestor's region, and redrawing hidden or detached canvases is a no-op.
func TestPaintCanvasRedraw(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
		html,body{margin:0;background:#111}
		#glow{position:absolute;left:40px;top:40px;width:100px;height:60px;transform:scale(1.5,2);filter:blur(8px)}
		#glow canvas{position:absolute;inset:0;width:100%;height:100%}
		#hidden{display:none}
		</style>
		<div id=glow><canvas id=c width=20 height=10></canvas></div>
		<canvas id=hidden width=20 height=10></canvas>
		<script>
		window.paintC = (col) => { const x = c.getContext('2d'); x.fillStyle = col; x.fillRect(0, 0, 20, 10); };
		window.paintHidden = (col) => { const x = hidden.getContext('2d'); x.fillStyle = col; x.fillRect(0, 0, 20, 10); };
		window.off = document.createElement('canvas'); off.width = 20; off.height = 10;
		window.paintOff = (col) => { const x = off.getContext('2d'); x.fillStyle = col; x.fillRect(0, 0, 20, 10); };
		paintC('#ff0000');
		</script>`,
		Options{ViewportWidth: 400, ViewportHeight: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.ShowMotion()
	img, whole := image.NewNRGBA(image.Rect(0, 0, 400, 300)), image.NewNRGBA(image.Rect(0, 0, 400, 300))
	p.RenderViewport(img, 1, nil)
	p.TakeDirty()
	p.TakeMoved()

	if err := p.Runtime.Eval(`paintC('#00ff00')`, "test"); err != nil {
		t.Fatal(err)
	}
	if p.TakeDirty() {
		t.Fatalf("visible canvas redraw marked whole page dirty")
	}
	parts := p.TakeMoved()
	if len(parts) == 0 {
		t.Fatalf("visible canvas redraw reported no moved parts")
	}
	for _, r := range parts {
		p.PaintPart(img, 1, r)
	}
	if p.RenderViewport(whole, 1, nil); differ(img.Pix, whole.Pix) >= 0 {
		t.Fatalf("partial canvas repaint differs from full RenderViewport (parts=%v)", parts)
	}

	// Hidden and detached canvases must not dirty the page or report moved parts.
	if err := p.Runtime.Eval(`paintHidden('#0000ff'); paintOff('#ffff00')`, "test"); err != nil {
		t.Fatal(err)
	}
	if p.TakeDirty() {
		t.Fatalf("hidden/detached canvas redraw marked page dirty")
	}
	if got := p.TakeMoved(); len(got) != 0 {
		t.Fatalf("hidden/detached canvas redraw reported moved parts: %v", got)
	}
}

// Restyling a non-shared inline SVG on a page that also has <use> repaints
// only the SVG's region and matches a full RenderViewport pixel-for-pixel.
func TestPaintInlineSVGWithUse(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
		html,body{margin:0;background:#fff}
		.on rect{fill:#00aa44}
		.off rect{fill:#cc2233}
		</style>
		<svg width=40 height=40><defs><circle id=dot cx=20 cy=20 r=8 fill=#222></circle></defs></svg>
		<svg width=40 height=40><use href="#dot"></use></svg>
		<div id=wrap><svg id=btn class=off width=60 height=40><rect x=5 y=5 width=50 height=30></rect></svg></div>`+
		strings.Repeat("<p>surrounding text</p>", 10)+`<script></script>`,
		Options{ViewportWidth: 400, ViewportHeight: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.ShowMotion()
	img, whole := image.NewNRGBA(image.Rect(0, 0, 400, 300)), image.NewNRGBA(image.Rect(0, 0, 400, 300))
	p.RenderViewport(img, 1, nil)
	p.TakeDirty()
	p.TakeMoved()

	if err := p.Runtime.Eval(`document.getElementById('btn').setAttribute('class', 'on')`, "test"); err != nil {
		t.Fatal(err)
	}
	if p.TakeDirty() {
		t.Fatalf("non-shared inline SVG restyle marked whole page dirty despite <use> elsewhere")
	}
	parts := p.TakeMoved()
	if len(parts) == 0 {
		t.Fatalf("inline SVG restyle reported no moved parts")
	}
	for _, r := range parts {
		p.PaintPart(img, 1, r)
	}
	if p.RenderViewport(whole, 1, nil); differ(img.Pix, whole.Pix) >= 0 {
		t.Fatalf("partial inline SVG repaint differs from full RenderViewport (parts=%v)", parts)
	}
}

// TestBlitVideos verifies overlay-masked direct video blitting, scanline run
// caching, invalidation after overlay repaints, and fallback when >50% of a
// video is occluded.
func TestBlitVideos(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
		html,body{margin:0;background:#000}
		#wrap{position:relative;width:100px;height:60px}
		#v{position:absolute;left:0;top:0;width:100px;height:60px;display:block}
		#ov{position:absolute;left:10px;top:10px;width:20px;height:10px;background:#ffffff}
		</style>
		<div id=wrap><video id=v width=100 height=60></video><div id=ov></div></div>`+
		strings.Repeat("<p>surrounding text</p>", 20)+`<script></script>`,
		Options{ViewportWidth: 200, ViewportHeight: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.ShowMotion()

	fill := func(c color.NRGBA) *image.NRGBA {
		im := image.NewNRGBA(image.Rect(0, 0, 100, 60))
		for y := 0; y < 60; y++ {
			for x := 0; x < 100; x++ {
				im.SetNRGBA(x, y, c)
			}
		}
		return im
	}

	var vNode *dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if n.Get("id") == "v" {
			vNode = n
		}
	})
	if vNode == nil {
		t.Fatal("missing <video> node")
	}

	red := fill(color.NRGBA{R: 200, G: 10, B: 10, A: 255})
	green := fill(color.NRGBA{R: 10, G: 200, B: 20, A: 255})
	blue := fill(color.NRGBA{R: 10, G: 40, B: 220, A: 255})
	purple := fill(color.NRGBA{R: 180, G: 20, B: 200, A: 255})

	plCtx, plCancel := context.WithCancel(t.Context())
	pl := &mediaPlayer{node: vNode, gen: 1, ctx: plCtx, cancel: plCancel}
	pl.wake = sync.NewCond(&pl.mu)
	pl.pic = &mediaPicture{size: image.Pt(100, 60), frame: red, pl: pl}
	p.mediaEls = &mediaHost{players: map[int]*mediaPlayer{1: pl}}
	p.setPicture(vNode, pl.pic)
	p.boxDirty = true

	dst := image.NewNRGBA(image.Rect(0, 0, 200, 120))
	p.RenderViewport(dst, 1, nil)
	p.TakeDirty()
	p.TakeMoved()

	var cache VideoBlitCache
	viewPx := image.Pt(200, 120)

	// Frame 1: builds cached runs and preserves white overlay at (10,10)-(30,20).
	pl.pic.frame = green
	pl.late.dirty = true
	if !p.HasDirtyVideos() {
		t.Fatal("expected HasDirtyVideos to be true")
	}
	blitted, fallback := p.BlitVideos(dst, 1, &cache, 1, 0, viewPx)
	if len(blitted) != 1 || len(fallback) != 0 {
		t.Fatalf("frame 1: got blitted=%v fallback=%v", blitted, fallback)
	}
	if p.HasDirtyVideos() {
		t.Fatal("expected HasDirtyVideos to be false after BlitVideos")
	}
	if got := dst.NRGBAAt(5, 5); got != (color.NRGBA{R: 10, G: 200, B: 20, A: 255}) {
		t.Fatalf("frame 1 unoccluded pixel = %v, want green", got)
	}
	if got := dst.NRGBAAt(15, 15); got != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("frame 1 overlay pixel = %v, want white", got)
	}
	e1 := cache.entries[pl]
	if e1 == nil {
		t.Fatal("frame 1 did not populate cache entry")
	}

	// Frame 2: reuses the exact same cached entry and keeps overlay intact.
	pl.pic.frame = blue
	pl.late.dirty = true
	blitted, fallback = p.BlitVideos(dst, 1, &cache, 1, 0, viewPx)
	if len(blitted) != 1 || len(fallback) != 0 {
		t.Fatalf("frame 2: got blitted=%v fallback=%v", blitted, fallback)
	}
	if cache.entries[pl] != e1 {
		t.Fatal("frame 2 did not reuse cached videoBlitEntry")
	}
	if got := dst.NRGBAAt(5, 5); got != (color.NRGBA{R: 10, G: 40, B: 220, A: 255}) {
		t.Fatalf("frame 2 unoccluded pixel = %v, want blue", got)
	}
	if got := dst.NRGBAAt(15, 15); got != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("frame 2 overlay pixel = %v, want white", got)
	}

	// Move/resize overlay, repaint it via PaintPart, and invalidate cache.
	if err := p.Runtime.Eval(`ov.style.left='40px'; ov.style.width='20px'; ov.style.background='#ffff00'`, "test"); err != nil {
		t.Fatal(err)
	}
	if d := p.TakeDirty(); d {
		t.Fatalf("overlay change marked whole page dirty: %s", p.TakeDirtyWhy())
	}
	parts := p.TakeMoved()
	if len(parts) == 0 {
		t.Fatal("overlay change reported no moved parts")
	}
	for _, r := range parts {
		part := p.PaintPart(dst, 1, r)
		cache.Invalidate(part)
	}
	if cache.entries[pl] != nil {
		t.Fatal("expected cache entry to be invalidated after overlapping PaintPart")
	}

	// Frame 3: recomputes mask, unmasks old overlay spot (15,15), protects new overlay (45,15).
	pl.pic.frame = purple
	pl.late.dirty = true
	blitted, fallback = p.BlitVideos(dst, 1, &cache, 1, 0, viewPx)
	if len(blitted) != 1 || len(fallback) != 0 {
		t.Fatalf("frame 3: got blitted=%v fallback=%v", blitted, fallback)
	}
	if got := dst.NRGBAAt(15, 15); got != (color.NRGBA{R: 180, G: 20, B: 200, A: 255}) {
		t.Fatalf("frame 3 old overlay pixel = %v, want purple", got)
	}
	if got := dst.NRGBAAt(45, 15); got != (color.NRGBA{R: 255, G: 255, B: 0, A: 255}) {
		t.Fatalf("frame 3 new overlay pixel = %v, want yellow", got)
	}

	// Occlude >50% of the video: must fall back to PaintPart and drop cache entry.
	if err := p.Runtime.Eval(`ov.style.left='0px'; ov.style.top='0px'; ov.style.width='80px'; ov.style.height='60px'`, "test"); err != nil {
		t.Fatal(err)
	}
	if d := p.TakeDirty(); d {
		p.RenderViewport(dst, 1, nil)
		cache.Clear()
	} else {
		for _, r := range p.TakeMoved() {
			part := p.PaintPart(dst, 1, r)
			cache.Invalidate(part)
		}
	}
	pl.pic.frame = red
	pl.late.dirty = true
	blitted, fallback = p.BlitVideos(dst, 1, &cache, 1, 0, viewPx)
	if len(blitted) != 0 || len(fallback) != 1 {
		t.Fatalf("occluded frame: got blitted=%v fallback=%v, want 0/1", blitted, fallback)
	}
	if cache.entries[pl] != nil {
		t.Fatal("occluded frame must not leave cache entry")
	}
}
