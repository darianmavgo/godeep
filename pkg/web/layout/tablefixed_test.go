package layout

import (
	"slices"
	"testing"

	"godeep/pkg/web/css"
)

// The columns of fixed tables, as WPT's table-width-redistribution-fixed has them.
func TestFixedWidths(t *testing.T) {
	px := func(w float64) fixedCol { return fixedCol{w: w, set: true, known: true} }
	part := func(share float64) fixedCol { return fixedCol{share: share, known: true} }
	auto := fixedCol{w: 40, known: true}
	for _, c := range []struct {
		room float64
		cols []fixedCol
		want []float64
	}{
		{300, []fixedCol{px(100), px(100)}, []float64{150, 150}},
		{500, []fixedCol{auto, auto, auto, auto}, []float64{125, 125, 125, 125}},
		{100, []fixedCol{part(.5), px(30), auto}, []float64{50, 30, 20}},
		{100, []fixedCol{part(.2), part(.6), px(60)}, []float64{10, 30, 60}},
		{100, []fixedCol{part(.25), part(.15), part(.1)}, []float64{50, 30, 20}},
		{100, []fixedCol{px(0), px(0)}, []float64{50, 50}},
		{100, []fixedCol{px(0), auto}, []float64{0, 100}},
		{100, []fixedCol{px(0), px(50)}, []float64{0, 100}},
		{100, []fixedCol{px(0), part(.5)}, []float64{0, 100}},
	} {
		tab := &table{st: css.Initial(), fixed: c.cols}
		if got := tab.fixedWidths(c.room); !slices.Equal(got, c.want) {
			t.Errorf("%v share %g as %v, want %v", c.cols, c.room, got, c.want)
		}
	}
	if least, most := fixedAsk([]fixedCol{px(30), auto, part(.5)}); least != 30 || most != 140 {
		t.Errorf("fixedAsk = %g, %g, want 30, 140", least, most)
	}
}
