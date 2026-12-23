package css

import (
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestComputed(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<div style="--Ratio: 16; --h: calc(var(--Ratio) * 1px); position:absolute; top:10%; left:2em;
		padding:1px 2px; border:3px solid #ff000080; z-index:4; width:50%; border-radius:4px 0 0 4px; max-width:60em">x</div>`))
	if err != nil {
		t.Fatal(err)
	}
	st := Compute(doc.First("div"), Initial(), nil)
	box := &Used{W: 200, H: 100, Pad: [4]float64{1, 2, 1, 2}, Border: [4]float64{3, 3, 3, 3}, Margin: [4]float64{0, 5, 0, 5}}
	for _, c := range []struct {
		prop string
		used *Used
		want string
	}{
		{"--Ratio", nil, "16"},
		{"--ratio", nil, ""},
		{"--h", nil, "calc(16 * 1px)"},
		{"position", nil, "absolute"},
		{"top", nil, "10%"},
		{"left", nil, "32px"},
		{"bottom", nil, "auto"},
		{"width", nil, "50%"},
		{"width", box, "190px"},
		{"height", box, "92px"},
		{"margin", box, "0px 5px"},
		{"padding", nil, "1px 2px"},
		{"border-top-width", nil, "3px"},
		{"border-left-color", nil, "rgba(255, 0, 0, 0.502)"},
		{"border-radius", nil, "4px 0px 0px 4px"},
		{"z-index", nil, "4"},
		{"max-width", nil, "960px"},
		{"max-height", nil, "none"},
		{"opacity", nil, "1"},
		{"line-height", nil, "normal"},
		{"-webkit-box-sizing", nil, "content-box"},
		{"background-color", nil, "rgba(0, 0, 0, 0)"},
		{"no-such-property", nil, ""},
	} {
		if got := st.Computed(c.prop, c.used); got != c.want {
			t.Errorf("%s: %q, want %q", c.prop, got, c.want)
		}
	}
}
