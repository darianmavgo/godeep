package layout

import (
	"math"
	"runtime"
	"testing"

	skia "godeep/pkg/web/raster"
)

// The sizes are Chromium's, with Windows' fonts.
func TestFieldSizing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the sizes are those of the fonts of Windows")
	}
	const head = `<!doctype html><style>*{field-sizing:content}body{font:16px Arial}</style>`
	for _, c := range []struct {
		html string
		w, h float64
	}{
		{`<input value=abc>`, 29.5, 21}, {`<input value="">`, 9, 21}, {`<input placeholder="hello there">`, 70.25, 21},
		{`<input value=a placeholder="hello there">`, 15.42, 21}, {`<input value=abc size=30>`, 29.5, 21}, {`<input type=number value=12>`, 37.83, 21},
		{`<input type=password value=abc>`, 22.02, 21}, {`<textarea></textarea>`, 7, 21}, {`<textarea>one line</textarea>`, 64.64, 21},
		{"<textarea>one\ntwo longer\n</textarea>", 79.3, 51}, {`<textarea rows=4 cols=9>x</textarea>`, 13.34, 21},
		{`<textarea placeholder="hold this"></textarea>`, 71.97, 21}, {`<select><option>a<option>much longer one</select>`, 29.42, 19},
		{`<input value="aaaaaaaaaaaa aaaaaaaaaaaaaaaaaaaaaa" style="max-width:100px">`, 108, 21},
		{`<textarea style="width:100px">many words that wrap over some lines here</textarea>`, 106, 66},
	} {
		doc, styles := styled(t, head+c.html)
		idx := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 900))
		n := doc.First("input")
		for _, tag := range []string{"textarea", "select"} {
			if n == nil {
				n = doc.First(tag)
			}
		}
		_, _, w, h, _ := idx.NodeRect(n)
		if math.Abs(w-c.w) > 0.6 || math.Abs(h-c.h) > 0.6 {
			t.Errorf("%s: %.2fx%.2f, want %vx%v", c.html, w, h, c.w, c.h)
		}
	}
}
