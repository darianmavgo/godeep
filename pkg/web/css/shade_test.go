package css

import "testing"

// Colors as scripts read them, from WPT's css-color tests.
func TestColorTexts(t *testing.T) {
	st := styleOf(t, "color: rgb(0 128 0)")
	for in, want := range map[string]string{
		"oklch(0.5 0.1 none / 50%)": "oklch(0.5 0.1 none / 0.5)", "lab(-40 10 calc(infinity))": "lab(0 10 calc(infinity))", "hsl(120 100% 25%)": "rgb(0, 128, 0)",
		"hsl(120 none 50%)": "hsl(120 none 50%)", "rgb(from red r g b / alpha)": "color(srgb 1 0 0)", "color(xyz 0.1 0.2 0.3)": "color(xyz-d65 0.1 0.2 0.3)",
		"color-mix(in srgb, red, blue)": "color(srgb 0.5 0 0.5)", "color-mix(in oklab, oklab(0.1 0.2 0.3) 30%, oklab(0.5 0.6 0.7) 30%)": "oklab(0.3 0.4 0.5 / 0.6)",
		"alpha(from oklab(0.1 0.2 0.3) / 0.5)": "oklab(0.1 0.2 0.3 / 0.5)", "contrast-color(yellow)": "rgb(0, 0, 0)", "contrast-color(navy)": "rgb(255, 255, 255)",
		"color(srgb calc(NaN) 1 0)": "color(srgb 0 1 0)", "color-mix(in lch, white, lch(50 20 120))": "lch(75 10 120)", "light-dark(oklab(0.1 0 0), red)": "oklab(0.1 0 0)",
	} {
		if got, ok := st.colorOf(in); !ok || got != want {
			t.Errorf("%s = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, s := range []string{"rgb(0, 0, 0,)", "rgb(1, 2%, 3)", "hsl(1, 2, 3)", "rgb(none, 1, 1)", "lab(1, 2, 3)", "alpha(from red)", "color(from red srgb l g b)", "blac\u212a", "color-mix(in lab, red 120%, blue)"} {
		if got, ok := st.colorOf(s); ok {
			t.Errorf("%s = %s, want nothing", s, got)
		}
	}
}

// Such colors go down to children and into what has the text's color, and an
// animation mixes them.
func TestShadesOfStyle(t *testing.T) {
	a := styleOf(t, "color: oklab(0.2 0 0); background-color: rgb(0 0 0); border: 1px solid")
	b := styleOf(t, "color: oklab(0.6 0 0); background-color: rgb(100 0 0)")
	if got := a.Computed("border-top-color", nil); got != "oklab(0.2 0 0)" {
		t.Errorf("the border is %s", got)
	}
	out := *a
	for _, p := range animatables {
		if p.name == "color" || p.name == "background-color" {
			p.mix(&out, a, b, 0.5)
		}
	}
	if got := out.Computed("color", nil); got != "oklab(0.4 0 0)" || a.Computed("color", nil) != "oklab(0.2 0 0)" {
		t.Errorf("half way is %s", got)
	}
	if got := out.Computed("background-color", nil); got != "rgb(50, 0, 0)" {
		t.Errorf("the background is %s", got)
	}
}
