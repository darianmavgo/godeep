package css

import (
	"math"
	"testing"
)

// The lengths are what Chromium makes of them.
func TestMathOfAngles(t *testing.T) {
	for val, want := range map[string]float64{
		"calc(sin(30deg)*200px)": 100, "calc(cos(.25turn) * 100px + 1px)": 1, "calc(tan(45deg)*10px)": 10, "calc(1px*pow(2,5))": 32,
		"calc(sqrt(81)*1px)": 9, "calc(1px*log(8,2))": 3, "calc(1px*exp(1))": 2.71828, "calc(pi*100px)": 314.159, "calc(e*100px)": 271.828,
		"calc(infinity*1px)": 33554431, "calc(sign(-5px)*-7px)": 7, "calc(atan2(1,1)/1deg*1px)": 45, "calc(1px*hypot(3,4))": 5,
		"calc(100px*sin(100grad))": 100, "calc(asin(1)/1rad*10px)": 15.708, "calc(1px/0)": 33554431, "sin(30deg)": -1,
	} {
		l, ok := parseLen(val)
		got := -1.0
		if ok {
			got, _ = Resolve(l, 16, 0)
		}
		if math.Abs(got-want) > 0.001 {
			t.Errorf("%s is %v, want %v", val, got, want)
		}
	}
	for val, want := range map[string]float64{"calc(180deg * -1)": -math.Pi, "calc(1turn / 4)": math.Pi / 2, "atan2(1, 1)": math.Pi / 4, "calc(sin(.5turn / 2) * 90deg)": math.Pi / 2} {
		if got, ok := parseAngle(val); !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s is %v, want %v", val, got, want)
		}
	}
}
