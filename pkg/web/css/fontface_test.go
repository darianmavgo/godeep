package css

import (
	"reflect"
	"testing"
)

func TestFontFaces(t *testing.T) {
	screen := func(q string) bool { return q == "screen" }
	got := FontFaces(`@import "a;b{";
/* latin */
@font-face {
  font-family: 'Roboto'; font-style: normal; font-weight: 100 900; font-stretch: 100%;
  src: url(https://fonts.gstatic.com/s/roboto/v1/a.woff2) format('woff2');
  unicode-range: U+0000-00FF, U+0131, U+4??;
}
p { color: red }
@media print { @font-face { font-family: P; src: url(p.woff) } }
@media screen { @FONT-FACE { font-family: "Font Awesome 6"; font-weight: bold; font-style: italic;
  src: local("x"), url("fa.eot?#iefix") format("embedded-opentype"), url("fa.woff2") format("woff2"), url(fa.svg#x) format("svg"), url(data:font/ttf;base64,AAEA) } }
@font-face { font-family: none }`, screen)
	want := []FontFace{
		{Family: "roboto", Name: "Roboto", MinWeight: 100, MaxWeight: 900, MinWide: 100, MaxWide: 100, Stretch: "100%", URLs: []string{"https://fonts.gstatic.com/s/roboto/v1/a.woff2"},
			Ranges: [][2]rune{{0, 0xff}, {0x131, 0x131}, {0x400, 0x4ff}}},
		{Family: "font awesome 6", Name: "Font Awesome 6", MinWeight: 700, MaxWeight: 700, Italic: true, MinSlope: 14, MaxSlope: 14, URLs: []string{LocalFont + "x", "fa.woff2", "data:font/ttf;base64,AAEA"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	for _, s := range []string{"@font-face", "@font-face {", "@font-face { src: url(", `@font-face { src: url("a`, "@media {"} {
		FontFaces(s, screen) // must not panic
	}
}

func TestContentStrings(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{`"\f002"`, "\uf002", true},
		{`'\201C a'`, "\u201ca", true},
		{`"\"" 'b'`, `"b`, true},
		{`"\f0e0" / "Mail"`, "\uf0e0", true},
		{`""`, "", true},
		{`"a" url(x`, "", false},
		{`"open`, "", false},
		{`"a\`, "", false},
	} {
		parts, ok := contentParts(c.in)
		var got string
		if ok {
			got = parts[0].Text
		}
		if got != c.want || ok != c.ok || len(parts) > 1 {
			t.Errorf("%s: %q, %v", c.in, parts, ok)
		}
	}
}

func TestFontFamilyEscapes(t *testing.T) {
	// How Font Awesome 5 is minified.
	if got := firstFamily(`Font Awesome\ 5 Pro, "Font Awesome 5 Pro"`); got != "font awesome 5 pro, font awesome 5 pro" {
		t.Errorf("got %q", got)
	}
}
