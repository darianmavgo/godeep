package content

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

// at is a point of the page: the middle of the characters from from to from+1
// of the text of the element id.
func (p *Page) charAt(t *testing.T, id string, i int) (x, y float64) {
	t.Helper()
	n := p.Doc.ByID(id)
	r := p.TextRects(n.Children[0], i, i+1)
	if len(r) < 4 {
		t.Fatalf("no character %d in %s", i, id)
	}
	way := 0.2
	if id == "r" {
		way = 0.8 // from the right
	}
	return r[0] + r[2]*way, r[1] + r[3]/2 + p.scrollY
}

func drag(t *testing.T, p *Page, a string, i int, b string, j int) string {
	t.Helper()
	x0, y0 := p.charAt(t, a, i)
	x1, y1 := p.charAt(t, b, j)
	p.sel.clicks, p.sel.x = 0, -100
	p.unselect() // which would be dragged itself
	p.Press(x0, y0, nil)
	p.MouseMove((x0+x1)/2, (y0+y1)/2)
	p.MouseMove(x1, y1)
	p.Release(x1, y1, nil)
	return p.SelectedText()
}

const selectPage = `<body style="margin:8px;font:16px Arial;width:400px">
<p id=a>  First words
   of a <b id=b>bold</b> paragraph</p>
<p id=c>Second one, with more words than fit on one line of a page as narrow as this.</p>
<div id=n style="user-select:none">nobody</div>
<pre id=pre>one
  two</pre>
<p id=r dir=rtl>שלום עולם</p>
<table><tr><td id=t1>x</td><td>y</td></tr><tr><td>z</td><td id=t2>w!</td></tr></table>
<a id=l href="#there">a link</a><p id=z>End here</p>`

func TestDragSelects(t *testing.T) {
	p := pressPage(t, selectPage)
	for _, c := range []struct {
		a    string
		i    int
		b    string
		j    int
		want string
	}{
		{"a", 2, "a", 8, "First "},
		{"a", 6, "a", 2, "Firs"},
		{"a", 8, "b", 2, "words of a bo"},
		{"b", 2, "a", 8, "words of a bo"},
		{"b", 1, "c", 7, "old paragraph\n\nSecond "},
		{"c", 62, "pre", 1, "narrow as this.\n\no"},
		{"pre", 1, "pre", 7, "ne\n  t"},
		{"pre", 7, "pre", 8, "w"},
		{"r", 0, "r", 5, "שלום "},
		{"t1", 0, "t2", 1, "x\ty\nz\tw"},
	} {
		got := drag(t, p, c.a, c.i, c.b, c.j)
		if got != c.want {
			t.Errorf("from %s %d to %s %d: %q, want %q", c.a, c.i, c.b, c.j, got, c.want)
		}
	}
	x, y := p.charAt(t, "l", 2)
	if p.Press(x, y, nil); p.SelectedText() == "" {
		t.Error("a press on a link took the selection away")
	}
	p.CancelPress()
	x, y = p.charAt(t, "z", 2)
	p.Click(x, y, nil)
	if s := p.SelectedText(); s != "" {
		t.Errorf("a click left %q", s)
	}
}

func TestClicksSelect(t *testing.T) {
	p := pressPage(t, selectPage+`<script>let log=[];for (const e of ["click","dblclick","selectstart"]) document.addEventListener(e, (ev) => log.push(ev.type+(ev.detail||"")))</script>`)
	x, y := p.charAt(t, "c", 13)
	for i, want := range []string{"", "with", "Second one, with more words than fit on one line of a page as narrow as this."} {
		p.Click(x, y, nil)
		if got := p.SelectedText(); got != want {
			t.Errorf("click %d: %q, want %q", i+1, got, want)
		}
	}
	if got := eval(t, p, `log.join()`); got != "selectstart,click1,selectstart,click2,dblclick2,selectstart,click3" {
		t.Errorf("events %s", got)
	}
	p.SelectAll()
	if s := p.SelectedText(); !strings.HasPrefix(s, "First words of a bold paragraph\n\n") || !strings.HasSuffix(s, "\n\nEnd here") || strings.Contains(s, "nobody") {
		t.Errorf("all is %q", s)
	}
	// With Shift, the selection goes on from where it began.
	x, y = p.charAt(t, "c", 0)
	p.sel.clicks = 0
	p.Click(x, y, nil)
	x, y = p.charAt(t, "c", 7)
	p.Extend = true
	p.Click(x, y, nil)
	if s := p.SelectedText(); s != "Second " {
		t.Errorf("with Shift: %q", s)
	}
}

// What the user selects is what scripts see, and the other way round.
func TestSelectionAndScripts(t *testing.T) {
	p := pressPage(t, selectPage+`<script>let news=0;document.addEventListener("selectionchange",()=>news++)</script>`)
	drag(t, p, "b", 2, "a", 8)
	if got := eval(t, p, `(()=>{const s=getSelection(); return [s, s.anchorNode===b.firstChild, s.anchorOffset, s.focusNode===a.firstChild, s.focusOffset, s.direction].join("|")})()`); got != "words of a bo|true|2|true|8|backward" {
		t.Errorf("scripts see %s", got)
	}
	eval(t, p, `getSelection().selectAllChildren(z)`)
	if got := p.SelectedText(); got != "End here" {
		t.Errorf("a script selected %q", got)
	}
	eval(t, p, `getSelection().getRangeAt(0).setStart(z.firstChild, 4)`)
	if got := p.SelectedText(); got != "here" {
		t.Errorf("after setStart %q", got)
	}
	eval(t, p, `getSelection().removeAllRanges()`)
	if got := p.SelectedText(); got != "" {
		t.Errorf("after removeAllRanges %q", got)
	}
	eval(t, p, `document.addEventListener("selectstart",(e)=>e.preventDefault())`)
	if got := drag(t, p, "a", 2, "a", 8); got != "" {
		t.Errorf("a script kept the press, but %q is selected", got)
	}
}

func TestInnerText(t *testing.T) {
	p := pressPage(t, `<style>.u{text-transform:uppercase}</style><div id=d>  one <b>two</b>
		<span style="display:none">no</span><p>para</p>x<br>y<ul><li>i<li>j</ul><script>1</script><i class=u>up</i></div><div id=h style="display:none">a  <b>b</b></div>`)
	for _, c := range [][2]string{
		{`JSON.stringify(d.innerText)`, `one two\n\npara\n\nx\ny\ni\nj\nUP`},
		{`JSON.stringify(h.innerText)`, `a  b`},
		{`(h.innerText="p\nq<", h.innerHTML)`, `p<br>q&lt;`},
	} {
		src, want := c[0], c[1]
		got := strings.ReplaceAll(strings.Trim(eval(t, p, src), `\"`), `\\n`, `\n`)
		if got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
}

func TestSelectionColors(t *testing.T) {
	p := pressPage(t, `<style>.c::selection{background:#fc0;color:#c00}</style><div style="font:20px/40px Arial"><div id=a>llll</div><div class=c><b id=b>llll</b></div><div id=e>end</div></div>`)
	look := func() (out [2]color.NRGBA) {
		img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
		p.RenderViewport(img, 1, nil)
		return [2]color.NRGBA{img.NRGBAAt(1, 3), img.NRGBAAt(1, 43)}
	}
	white := color.NRGBA{255, 255, 255, 255}
	if got := look(); got != [2]color.NRGBA{white, white} {
		t.Errorf("before: %v", got)
	}
	drag(t, p, "a", 0, "e", 1)
	if got := look(); got != [2]color.NRGBA{{51, 103, 209, 255}, {255, 204, 0, 255}} {
		t.Errorf("selected: %v", got)
	}
	p.unselect()
	if got := look(); got != [2]color.NRGBA{white, white} {
		t.Errorf("after: %v", got)
	}
}
