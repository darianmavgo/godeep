package content

import (
	"os"
	"testing"
)

// How high rows are in tables that are higher than what is in them. The answers
// are Chromium 162's.
func TestTableHeights(t *testing.T) {
	page, err := os.ReadFile("testdata/tableheights.html")
	if err != nil {
		t.Fatal(err)
	}
	const want = `grid: 21 0 20 20 239
filler: 20 0 140 140
cells: 20 250 30
fixed: 100 200
percent: 150 90 30 30
over: 231.8 58.2 10
heads: 150 150
bodies: 10 93.3 93.3 93.3 10
given: 60 240
givens: 200 10 90
shares: 60 240
spaced: 10 20 250
span: 35 20 35
spans: 10 70 10
spanempty: 0 0 90
none: 150 150
low: 20 10`
	p := loadHTML(t, string(page))
	if got := eval(t, p, `o.textContent`); got != want {
		t.Errorf("got\n%s", got)
	}
}
