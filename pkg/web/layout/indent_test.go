package layout

import (
	"fmt"
	"strings"
	"testing"

	skia "godeep/pkg/web/raster"
)

// Where the lines begin is as in Chromium.
func TestHangingIndent(t *testing.T) {
	const text = `>aaa aaa aaa aaa aaa<br>bbb bbb bbb bbb bbb</div>`
	for style, want := range map[string]string{
		"text-indent:20px":                   "20 0 0 0",
		"text-indent:20px hanging":           "0 20 20 20 20",
		"text-indent:each-line 20px":         "20 0 20 0",
		"text-indent:hanging 2em each-line":  "0 32 0 32",
		"text-indent:10% hanging":            "0 10 10 10",
		"text-indent:-20px;margin-left:20px": "0 20 20 20 20",
	} {
		doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:16px Arial;width:100px}</style><div style="`+style+`"`+text)
		b := NewIndex(Layout(doc, styles, nil, skia.NewFonts(), 900)).Box(doc.First("div"))
		var got []string
		for _, ln := range b.Lines {
			got = append(got, fmt.Sprintf("%.0f", ln.Runs[0].X))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: lines begin at %s, want %s", style, s, want)
		}
	}
}
