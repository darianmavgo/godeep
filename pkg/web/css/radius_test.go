package css

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestCornerRadius(t *testing.T) {
	for _, c := range []struct {
		css  string
		want [4]float64
	}{
		{"border-radius: 40px 0 0 40px", [4]float64{40, 0, 0, 40}},
		{"border-radius: 0 40px 40px 0", [4]float64{0, 40, 40, 0}},
		{"border-radius: 8px", [4]float64{8, 8, 8, 8}},
		{"border-radius: 1px 2px 3px / 9px", [4]float64{1, 2, 3, 2}},
		{"border-radius: 8px; border-top-right-radius: 0", [4]float64{8, 0, 8, 8}},
		{"border-end-start-radius: 5px", [4]float64{0, 0, 0, 5}},
		{"--r: 4px 6px; border-radius: var(--r)", [4]float64{4, 6, 4, 6}},
		{"border-radius: clamp(4px, calc(24px - 24px), 6px)", [4]float64{4, 4, 4, 4}},
		{"border-radius: calc(50% - 4px) 0 max(3px, 1em) 0", [4]float64{46, 0, 16, 0}},
		{"border-radius: calc(40px / 4) / 9px", [4]float64{10, 10, 10, 10}},
		{"--r: calc(30px / 2); border-radius: var(--r)", [4]float64{15, 15, 15, 15}},
	} {
		doc, err := dom.Parse(strings.NewReader(`<div id=a style="` + c.css + `">x</div>`))
		if err != nil {
			t.Fatal(err)
		}
		st := Compute(doc.First("div"), Initial(), nil)
		var got [4]float64
		for i, l := range st.corners() {
			got[i], _ = Resolve(l, 16, 100)
		}
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.css, got, c.want)
		}
	}
}
