package css

import "testing"

func TestZoomText(t *testing.T) {
	for in, want := range map[string]string{
		"10px": "20px", "-1.5px 2em": "-3px 2em", "calc(1rem + 5%)": "calc(2rem + 5%)", "1e1px": "20px", "a10px #10ab": "a10px #10ab",
		`url(1px.png) 1px "2px"`: `url(1px.png) 2px "2px"`, "matrix(1, 0, 0, 1, 5, 6)": "matrix(1, 0, 0, 1, 10, 12)", "scale(2) translate(.5px)": "scale(2) translate(1px)",
		"50vw 1fr 90deg": "100vw 1fr 90deg", "": "", "1px 'open": "2px 'open",
	} {
		if got := zoomText(in, 2, zoomUnit); got != want {
			t.Errorf("%s twice as large is %s, want %s", in, got, want)
		}
	}
}

// A zoomed element has larger lengths, and says what was written.
func TestZoom(t *testing.T) {
	st := styleOf(t, "zoom: 2; width: 10px; font-size: 20px; line-height: 1.5; margin-left: 1em; border: medium solid; padding: 5%")
	if st.Width.Value != 20 || st.FontSize != 40 || st.BorderWidth[0] != 6 || st.Zoomed() != 2 {
		t.Errorf("zoomed: width %v, font %v, border %v", st.Width, st.FontSize, st.BorderWidth[0])
	}
	for prop, want := range map[string]string{"width": "10px", "font-size": "20px", "border-top-width": "3px", "zoom": "2", "margin-left": "20px"} {
		if got := st.Computed(prop, nil); got != want {
			t.Errorf("%s is %s, want %s", prop, got, want)
		}
	}
	if st = styleOf(t, "width: 10px; zoom: 1"); st.Width.Value != 10 || st.Computed("zoom", nil) != "1" {
		t.Errorf("zoom: 1 changes something: %v", st.Width)
	}
	for s, want := range map[string]float64{"150%": 1.5, "0": 1, "normal": 1, "calc(1 + 1)": 2, "calc(1 + sign(1em - 1px))": 2, "-1": 1} {
		if got := parseZoom(s, 16); got != want {
			t.Errorf("zoom: %s is %v, want %v", s, got, want)
		}
	}
}
