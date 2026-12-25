package layout

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/raster"
)

func lineTexts(b *Box) []string {
	var out []string
	for _, l := range b.Lines {
		s := ""
		for _, r := range l.Runs {
			s += r.Text
		}
		out = append(out, s)
	}
	for _, c := range b.Children {
		out = append(out, lineTexts(c)...)
	}
	return out
}

func TestWrapText(t *testing.T) {
	// In Go Mono at 10 px every character is 6 px wide: 10 fit in 61.
	const mono = "font:10px Go Mono;width:61px;"
	// Chinese characters have the width of whichever font has them.
	wide := fmt.Sprintf("width:%.1fpx", 10.1*skia.NewFonts().Face("Go Mono", 10, 400, false).Measure("一"))
	const clamp = "display:-webkit-box;-webkit-box-orient:vertical;overflow:hidden;-webkit-line-clamp:2;"
	for _, c := range []struct{ name, style, html, want string }{
		{"normal", "", "one  two\nthree four", "one two|three four"},
		{"nowrap", "white-space:nowrap", "one two three", "one two three"},
		{"pre", "white-space:pre", "one  two\n three", "one  two| three"},
		{"pre-wrap", "white-space:pre-wrap", "a  b two three\n four", "a  b two |three| four"}, // the space hangs over the edge
		{"pre-wrap in the middle", "white-space:pre-wrap;text-align:center", "one two  three", "one two  |three"},
		{"pre-wrap in a span", "", `<span style="white-space:pre-wrap">one two three</span>`, "one two |three"},
		{"pre-line", "white-space:pre-line", "a  b\nc", "a b|c"},
		{"spaces of two elements", "", "<b>a </b> <i> b</i>", "a b"},
		{"nowrap span", "", `one <span style="white-space:nowrap">two three</span> x`, "one|two three|x"},
		{"no-break space", "", "one two&nbsp;three", "one|two\u00a0three"},
		{"break-word", "overflow-wrap:break-word", "ab abcdefghijklmn", "ab|abcdefghij|klmn"},
		{"break-word fits", "word-wrap:break-word", "abcdef ghijkl", "abcdef|ghijkl"},
		{"break-all", "word-break:break-all", "ab abcdefghijklmn", "ab abcdefg|hijklmn"},
		{"long word", "", "ab abcdefghijklmn", "ab|abcdefghijklmn"},
		{"hyphen", "", "abcde well-known", "abcde|well-known"},
		{"hyphen breaks", "", "abcd well-known", "abcd well-|known"},
		{"minus", "", "abcdefgh -10", "abcdefgh|-10"},
		{"wbr", "", "abcdef<wbr>ghijkl", "abcdef|ghijkl"},
		{"chinese", wide, "一二三四五六七八九十甲乙。丙", "一二三四五六七八九十|甲乙。丙"},
		{"chinese full stop", wide, "一二三四五六七八九十。丙", "一二三四五六七八九|十。丙"},
		{"chinese keep-all", "word-break:keep-all;" + wide, "一二三四五六七八九十甲", "一二三四五六七八九十甲"},
		{"ellipsis", "white-space:nowrap;overflow:hidden;text-overflow:ellipsis", "one two three", "one two t…"},
		{"ellipsis after a space", "white-space:nowrap;overflow:hidden;text-overflow:ellipsis", "one two three four", "one two t…"},
		{"ellipsis keeps a space", "white-space:nowrap;overflow:hidden;text-overflow:ellipsis", "one twos three", "one twos …"},
		{"ellipsis not needed", "white-space:nowrap;overflow:hidden;text-overflow:ellipsis", "one two", "one two"},
		{"ellipsis without overflow", "white-space:nowrap;text-overflow:ellipsis", "one two three", "one two three"},
		{"clamp", clamp, "one two three four five six", "one two|three fou…"},
		{"clamp not needed", clamp, "one two three", "one two|three"},
		{"clamp pre-wrap span", clamp, `<a><span style="white-space:pre-wrap">one two three four five</span></a>`, "one two |three fou…"},
		{"clamp blocks", clamp, "<div>one</div><div>two three four</div><div>five</div>", "one|two three…"},
		{"clamp of an ordinary box", "-webkit-line-clamp:1", "one two three", "one two|three"},
	} {
		doc, styles := styled(t, `<body style="margin:0"><div id="t" style="`+mono+c.style+`">`+c.html+`</div>`)
		b := Layout(doc, styles, nil, skia.NewFonts(), 400).ByID("t")
		if got := strings.Join(lineTexts(b), "|"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The dots have the font and the color of the block, not of what they come after.
func TestDotsLookLikeTheBlock(t *testing.T) {
	for _, how := range []string{"white-space:nowrap;text-overflow:ellipsis", "display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:1"} {
		doc, styles := styled(t, `<!doctype html><div id="t" style="width:100px;overflow:hidden;font:10px Go Mono;color:#00f;`+how+`"><b style="font-size:20px;color:red">one two three</b></div>`)
		b := Layout(doc, styles, nil, skia.NewFonts(), 400).ByID("t")
		runs := b.TextLines()[0].Runs
		if r := runs[len(runs)-1]; r.Text != "…" || r.Face.Size != 10 || r.Color.B != 255 || r.Color.R != 0 {
			t.Errorf("%s: %q, %v px, %v", how, r.Text, r.Face.Size, r.Color)
		}
	}
}

// A clamped box is as high as the lines it shows.
func TestLineClampHeight(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0"><div id="t" style="width:61px;font:10px/20px Go Mono;display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2">one two three four five six seven</div><p id="after" style="margin:0">x`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	if b := root.ByID("t"); b.H != 40 {
		t.Errorf("height %v, want 40", b.H)
	}
	if b := root.ByID("after"); b.Y != 40 {
		t.Errorf("what follows is at %v, want 40", b.Y)
	}
}

// A field doesn't take the alignment and font size of what is around it.
func TestFieldText(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0;text-align:center;font-size:30px"><input id="f" value="ab"><input id="b" type="submit" value="ab" style="width:100px">`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 400)
	f, b := root.ByID("f"), root.ByID("b")
	if r := f.TextLines()[0].Runs[0]; r.X > f.X+4.5 || r.Face.Size > 14 {
		t.Errorf("the text of a field at %v is at %v, %v px high", f.X, r.X, r.Face.Size)
	}
	if r := b.Lines[0].Runs[0]; r.X < b.X+30 {
		t.Errorf("the text of a button at %v is at %v", b.X, r.X)
	}
}
