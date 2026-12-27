package layout

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// oneWay has differ leave out in how many ways a box was laid out.
var oneWay bool

// sameNode reports whether a and b are one, or both made by a layout for the same.
func sameNode(a, b *dom.Node) bool {
	return a == b || a != nil && b != nil && a.Tag == b.Tag && strings.HasPrefix(a.Tag, "::")
}

// differ says where a and b aren't the same, "" if they are.
func differ(a, b *Box, at string) string {
	if a == nil || b == nil {
		if a != b {
			return at + ": only one has a box"
		}
		return ""
	}
	if a.Node != nil {
		at += "/" + a.Node.Tag + "#" + a.Node.Get("id")
	} else {
		at += "/-"
	}
	if !sameNode(a.Node, b.Node) || a.Anon != b.Anon || a.Focused != b.Focused || a.Image != b.Image || (a.Turn == nil) != (b.Turn == nil) || a.shares != b.shares {
		return at + ": another box"
	}
	nums := func(b *Box) []float64 {
		v := []float64{b.X, b.Y, b.W, b.H, b.ContentW, b.ContentH, b.end.pos, b.end.neg, b.moved[0], b.moved[1], b.clamped, b.least, b.most, b.base, b.strut, float64(b.rank),
			b.CaretX, b.CaretY, b.CaretH, b.Caption[0], b.Caption[1]}
		v = append(append(append(append(v, b.Pad[:]...), b.BorderW[:]...), b.Margin[:]...), b.GridCols...)
		v = append(v, b.gridRows...)
		if t := b.Turn; t != nil {
			v = append(v, t.A, t.B, t.C, t.D, t.OX, t.OY, t.E, t.F, t.G, t.H)
		}
		for _, r := range append(append([]Rule(nil), b.Rules...), b.Between...) {
			v = append(v, r.X, r.Y, r.W, r.H)
		}
		for _, s := range b.empties {
			v = append(v, s.x, s.y)
		}
		for _, l := range b.Lines {
			v = append(v, l.Y, l.H, l.Baseline, l.Full, l.Cleared)
			for _, r := range l.Runs {
				v = append(v, r.X, r.W, r.ImgW, r.ImgH, r.Rise)
				if r.picture() { // nothing else has a top of its own
					v = append(v, r.Y)
				}
			}
			for _, i := range l.Inlines {
				v = append(v, i.X, i.Y, i.W, i.H)
			}
		}
		for _, c := range b.abs {
			v = append(v, c.fx, c.fy, c.sx, c.sy, c.roomW, c.roomH)
		}
		if b.tracks != nil {
			v = append(v, b.tracks.size...)
		}
		if c := b.from; c != nil {
			many := 0.0
			if c.ways.many && !oneWay {
				many = 1
			}
			h := c.cbH
			if oneWay {
				h = 0 // that of a kept box is of another time, if nothing goes by it
			}
			v = append(append(append(v, c.cbW, h, many), c.at[0]-c.x, c.at[1]-c.y, c.at[2], c.at[3]), c.margin[:]...)
		}
		return v
	}
	x, y := nums(a), nums(b)
	if len(x) != len(y) {
		return at + ": other parts"
	}
	for i := range x {
		if x[i] != y[i] && !(math.Abs(x[i]-y[i]) <= 1e-6) {
			return fmt.Sprintf("%s: number %d is %v, not %v", at, i, y[i], x[i])
		}
	}
	for i := range a.Lines {
		for j := range a.Lines[i].Runs {
			p, q := &a.Lines[i].Runs[j], &b.Lines[i].Runs[j]
			if p.Text != q.Text || !sameNode(p.Node, q.Node) {
				return at + ": another run"
			}
			if d := differ(p.Box, q.Box, at); d != "" {
				return d
			}
		}
	}
	if len(a.Children) != len(b.Children) {
		return at + ": other children"
	}
	for i := range a.Children {
		if d := differ(a.Children[i], b.Children[i], at); d != "" {
			return d
		}
	}
	return differ(a.Legend, b.Legend, at)
}

// anyPage is a page of boxes in boxes with styles that have a say in the size
// of what is in them.
func anyPage(r *rand.Rand) string {
	one := func(of ...string) string { return of[r.Intn(len(of))] }
	id := 0
	var in func(depth int) string
	in = func(depth int) string {
		if depth == 0 || r.Intn(6) == 0 {
			return one("text", "a few more words that need lines", "<b>b</b> and <i>i</i>", "<input value=a>", "<p>one<p>two", "<span style='display:inline-block;width:50%'>c</span> d", "<button>ok</button>", "<textarea></textarea>", "<table><tr><td>a<td>b b b</table>", "")
		}
		var s strings.Builder
		for range 1 + r.Intn(3) {
			id++
			fmt.Fprintf(&s, "<div id=e%d style='", id)
			s.WriteString(one("display:flex;flex-direction:column;", "display:flex;flex-direction:column;", "display:flex;flex-direction:column;", "display:flex;", "display:flex;flex-wrap:wrap;", "display:flex;flex-flow:column wrap;", "display:flex;flex-direction:column-reverse;", "display:grid;grid-template:auto 1fr/1fr 2fr;", "display:grid;", "", "display:inline-flex;", "float:left;"))
			for range r.Intn(5) {
				s.WriteString(one("height:80px;", "height:100%;", "height:50%;", "min-height:0;", "min-height:40px;", "max-height:60px;", "max-height:50%;", "width:60%;", "width:70px;", "flex:1;", "flex:auto;", "flex:none;", "flex:0 0 30px;", "flex:1 1 40%;",
					"overflow:auto;", "overflow:hidden;", "overflow:scroll;", "position:relative;", "position:relative;top:10%;left:3px;", "position:absolute;bottom:0;", "position:absolute;inset:5%;", "position:absolute;", "position:fixed;top:1px;", "transform:rotate(9deg);", "transform:translate(10%,5px);",
					"align-items:center;", "align-self:flex-end;", "align-self:stretch;", "justify-content:space-between;", "margin:auto;", "margin:3%;", "margin-top:auto;", "margin:7px;", "padding:5%;", "padding:3px;", "border:2px solid;", "box-sizing:border-box;", "aspect-ratio:2;", "gap:4px;", "contain:size;", "contain:layout;",
					"order:-1;", "columns:2;", "text-align:center;", "white-space:nowrap;", "align-content:center;", "width:min-content;", "height:fit-content;", "min-height:min-content;", "direction:rtl;", "writing-mode:vertical-rl;", "-webkit-line-clamp:2;", "container-type:size;", "display:none;"))
			}
			s.WriteString("'>" + in(depth-1) + "</div>")
		}
		return s.String()
	}
	return one("<!DOCTYPE html>", "<!DOCTYPE html>", "<!DOCTYPE html>", "") + "<style>body{margin:0;font:14px/20px Arial}" + one("", "html,body{height:100%}", "body{display:flex;flex-direction:column;height:300px}") +
		one("", "div:nth-child(2n){position:relative} div::before{content:'';position:absolute;top:0;bottom:0;width:3px} div:nth-child(3n)::after{content:'after';display:block;height:50%}") + "</style>" + in(7)
}

// What is kept of a layout changes nothing in it.
func TestKeptLayouts(t *testing.T) {
	defer func() { keepsLayouts = true }()
	fonts, wrong := skia.NewFonts(), 0
	seeds := int64(300)
	for seed := range seeds {
		html := anyPage(rand.New(rand.NewSource(seed)))
		doc, styles := styled(t, html)
		keepsLayouts = false
		want := LayoutWithFocus(doc, styles, nil, fonts, 500, nil)
		keepsLayouts = true
		got := LayoutWithFocus(doc, styles, nil, fonts, 500, nil)
		if d := differ(want, got, ""); d != "" {
			t.Errorf("page %d: %s", seed, d)
			if wrong++; wrong > 5 {
				return
			}
		}
	}
}

// Boxes that once were laid out without end, or not at all.
func TestLaidOutTwice(t *testing.T) {
	doc, styles := styled(t, "<!DOCTYPE html><body style='margin:0'><div style='display:flex;height:80px'><div id=a style='contain:size'>a</div></div>")
	if b := findBoxByID(Layout(doc, styles, nil, nil, 500), "a"); b.H != 80 {
		t.Errorf("the box with contain: size is %v high", b.H)
	}
	doc, styles = styled(t, anyPage(rand.New(rand.NewSource(701))))
	Layout(doc, styles, nil, nil, 500)
}

// Each level of columns in columns costs as much as the one before.
func TestDeepColumns(t *testing.T) {
	const deep = 40
	const open = "<div style='display:flex;flex-direction:column;flex:auto'><div>a</div>"
	doc, styles := styled(t, "<!DOCTYPE html><div id=a style='display:flex;flex-direction:column;height:900px'>"+strings.Repeat(open, deep)+"end"+strings.Repeat("</div>", deep)+"</div>")
	b := findBoxByID(Layout(doc, styles, nil, nil, 500), "a")
	for range deep {
		b = b.Children[len(b.Children)-1]
	}
	if b.Y+b.H < 890 {
		t.Errorf("the innermost ends at %v", b.Y+b.H)
	}
}
