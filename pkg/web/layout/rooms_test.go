package layout

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

const roomsStyle = `p{width:300px}.e{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.c{-webkit-line-clamp:2;display:-webkit-box;-webkit-box-orient:vertical;overflow:hidden}i{display:inline-block;padding:3px}`

const roomsPage = `<!doctype html><p>Some text with <b>words</b> that go on several lines, and <i>a box <u>with text</u> of its own</i> in them.</p>` +
	`<p class=e>A line that is much too long to be shown as a whole in here</p><p class=c>Three lines of text of which two are to be seen, so that the last of them ends with dots instead</p>` +
	`<p>one<br><br>three   <span style="white-space:pre-wrap">spaces   </span></p><p dir=rtl>אבג text דהו</p><p style="text-align:justify">Words that are spread over the whole width of the line they are on, but for the last</p>`

func styledRooms(t testing.TB, html string) (*dom.Node, map[*dom.Node]*css.Style) {
	doc, err := dom.Parse(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	rules, order := css.ParseUserAgent()
	return doc, css.Apply(doc, append(rules, css.Parse(roomsStyle, css.OriginAuthor, &order)...))
}

func layoutRooms(t *testing.T, html string) *Box {
	doc, styles := styledRooms(t, html)
	return Layout(doc, styles, nil, nil, 400)
}

// linesOf is what is on the lines of b and the boxes in it, and where.
func linesOf(b *Box) string {
	var s strings.Builder
	var walk func(b *Box)
	walk = func(b *Box) {
		for _, l := range b.Lines {
			fmt.Fprintf(&s, "%v %v %v:", l.Y, l.H, l.Baseline)
			for i := range l.Runs {
				r := &l.Runs[i]
				fmt.Fprintf(&s, " %q %v %v %v", r.Text, r.X, r.W, r.Rise)
				if r.Box != nil {
					s.WriteString("[")
					walk(r.Box)
					s.WriteString("]")
				}
			}
			s.WriteString("\n")
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(b)
	return s.String()
}

// The lists that layouts hand on to each other have nothing of the earlier
// page in them, and a page that has been laid out no longer uses them.
func TestLayoutsShareLists(t *testing.T) {
	first := layoutRooms(t, roomsPage)
	want := linesOf(first)
	if strings.Count(want, "\n") < 12 {
		t.Fatalf("only these lines:\n%s", want)
	}
	for i := range 20 {
		layoutRooms(t, `<div style="width:90px">`+strings.Repeat("other text <i>and boxes</i><br>", 1+i%7)+`</div>`)
		if got := linesOf(layoutRooms(t, roomsPage)); got != want {
			t.Fatalf("round %d:\n%s\nwant\n%s", i, got, want)
		}
	}
	if got := linesOf(first); got != want {
		t.Fatalf("the first page is now\n%s\nwant\n%s", got, want)
	}
}

func BenchmarkLayoutText(b *testing.B) {
	doc, styles := styledRooms(b, strings.Repeat(roomsPage, 20))
	fonts := skia.NewFonts()
	b.ReportAllocs()
	for b.Loop() {
		LayoutWithFocus(doc, styles, nil, fonts, 400, nil)
	}
}
