package css

import "testing"

func TestSizes(t *testing.T) {
	on := Screen{W: 1000, H: 700, Ratio: 1}
	for in, want := range map[string]float64{
		"": 1000, "50vw": 500, "10px, 20px": 10, "(max-width: 600px) 480px, 800px": 800, "(min-width: 600px) 480px, 800px": 480, "10%, 30px": 30, "-1px, 30px": 30,
		"0": 0, "5, 30px": 30, "calc(10px + 1vw)": 20, "min(-100px, 1px)": 0, "(foo) 10px, 30px": 30, "not (foo) 10px, 30px": 30, "10px 20px, 30px": 30,
		"(width) and (height) 10px": 10, "auto, 20px": 20, "max(1em, 2px) ": 16, "calc(1px / 0), 5px": 5, "(min-width:1px)10px": 10,
	} {
		if got := on.Sizes(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}
