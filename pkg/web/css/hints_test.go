package css

import "testing"

func TestLegacyColor(t *testing.T) {
	for in, want := range map[string]string{
		"red": "red", "#0f0": "#0f0", "ffcc00": "#ffcc00", "#00f": "#00f", " #123456 ": "#123456", "chucknorris": "#c00000",
		"": "", "transparent": "", "f": "#0f0000", "#12": "#010200", "zzz": "#000000", "#12345678": "#124578",
	} {
		if got, _ := legacyColor(in); got != want {
			t.Errorf("%q is %q, not %q", in, got, want)
		}
	}
}

func TestFontSizeAttribute(t *testing.T) {
	for in, want := range map[string]string{"1": "x-small", "3": "medium", " 5x": "x-large", "+1": "large", "-1": "small", "-9": "x-small", "+9": "xxx-large", "99": "xxx-large", "x": "", "": "", "+": ""} {
		if got := fontSize(in); got != want {
			t.Errorf("%q is %q, not %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"10": "10px", "10px": "10px", " 50%": "50%", "1.5": "1.5px", "x": "", "": "", "0": "0px"} {
		if got := htmlLength(in, true); got != want {
			t.Errorf("%q is %q, not %q", in, got, want)
		}
	}
}
