package js

import "testing"

// Taking a shorthand apart and putting it together again has to give what
// Chromium says for it.
func TestShorthandsRoundTrip(t *testing.T) {
	for _, c := range [][3]string{
		{"margin", "1px 2px", "1px 2px"},
		{"border", "1px solid red", "1px solid red"},
		{"background", "red", "red"},
		{"background", `url("a.png") no-repeat`, `url("a.png") no-repeat`},
		{"flex", "1 1 0%", "1 1 0%"},
		{"overflow", "hidden", "hidden"},
		{"gap", "10px 20px", "10px 20px"},
		{"inset", "0px", "0px"},
		{"margin", "inherit", "inherit"},
	} {
		parts := cssomTakeApart(c[0], c[1])
		if len(parts) != len(cssomParts[c[0]]) {
			t.Errorf("%s: %s has parts %v", c[0], c[1], parts)
			continue
		}
		by := map[string]cssomPart{} // a style lists them in another order for some
		for _, p := range parts {
			by[p.name] = p
		}
		parts = nil
		for _, n := range cssomParts[c[0]] {
			parts = append(parts, by[n])
		}
		if got := cssomTogether(c[0], parts, make([]bool, len(parts))); got != c[2] {
			t.Errorf("%s: %s is together %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestShorthandText(t *testing.T) {
	for in, want := range map[string]string{
		"margin: 1px; margin-left: 2px":            "margin: 1px 1px 1px 2px;",
		"margin-top: 1px; margin-left: 2px":        "margin-top: 1px; margin-left: 2px;",
		"margin: 1px; margin-left: 2px !important": "margin-top: 1px; margin-right: 1px; margin-bottom: 1px; margin-left: 2px !important;",
		"overflow-x: hidden; overflow-y: scroll":   "overflow: hidden scroll;",
		"border: 1px solid red; color: blue":       "border: 1px solid red; color: blue;",
	} {
		if got := cssomText(cssomParse(in), false); got != want {
			t.Errorf("%s is %q, want %q", in, got, want)
		}
	}
	// What waits for a variable stays as it is written, before what was set since.
	if got, want := cssomText(cssomParse("margin: var(--a); margin-left: 2px"), true), "margin: var(--a); margin-left: 2px;"; got != want {
		t.Errorf("the attribute is %q, want %q", got, want)
	}
}
