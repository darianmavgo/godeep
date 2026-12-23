package paint

import (
	"testing"

	"godeep/pkg/web/css"
)

// The sizes are what CSS Backgrounds 3 gives for a box of 100 by 50.
func TestBGSize(t *testing.T) {
	px := func(v float64) css.Length { return css.Length{Unit: css.UnitPx, Value: v} }
	for _, c := range []struct {
		bg           css.BGPlace
		w, h         float64
		shape        bool
		wantW, wantH float64
	}{
		{css.BGPlace{}, 30, 20, false, 30, 20},
		{css.BGPlace{}, 30, 30, true, 50, 50},
		{css.BGPlace{Fit: "cover"}, 20, 20, false, 100, 100},
		{css.BGPlace{Fit: "contain"}, 20, 20, false, 50, 50},
		{css.BGPlace{W: px(60)}, 30, 20, false, 60, 40},
		{css.BGPlace{H: px(10)}, 30, 20, false, 15, 10},
		{css.BGPlace{W: css.Length{Unit: css.UnitPercent, Value: 50}, H: px(4)}, 0, 0, false, 50, 4},
		{css.BGPlace{Fit: "contain"}, 0, 0, false, 100, 50},
	} {
		if w, h := bgSize(c.bg, 16, c.w, c.h, 100, 50, c.shape); w != c.wantW || h != c.wantH {
			t.Errorf("%+v of %v by %v: %v by %v, want %v by %v", c.bg, c.w, c.h, w, h, c.wantW, c.wantH)
		}
	}
	half := css.Length{Unit: css.UnitPercent, Value: 50}
	if v := bgOffset(half, false, 16, -90); v != -45 {
		t.Errorf("the middle of a picture bigger than its box is at %v", v)
	}
	if v := bgOffset(px(10), true, 16, 70); v != 60 {
		t.Errorf("10px from the end is at %v", v)
	}
}
