package content

import "testing"

// The places are those that Chromium 162 told of these speculation rules, or its parser's
// source has.
func TestJSONError(t *testing.T) {
	for text, want := range map[string]string{
		"nonsense":            "Line: 1, column: 1, Syntax error.",
		"{\"prefetch\":\n [}": "Line: 2, column: 3, Unexpected token.",
		"{} x":                "Line: 1, column: 4, Unexpected data after root element.",
		`{"a":"\q"}`:          "Line: 1, column: 9, Invalid escape sequence.",
		`{"a":01}`:            "Line: 1, column: 7, Syntax error.",
		"[1,]":                "Line: 1, column: 4, Unexpected token.",
		"":                    "Line: 1, column: 1, Syntax error.",
		`{"a":"\ud800"}`:      "Line: 1, column: 6, Unsupported encoding. JSON and all string literals must contain valid Unicode characters.",
		`"\x41"`:              "Line: 1, column: 4, Invalid escape sequence.",
		"null":                "",
		` {"a":[1,-2.5e3,{}],"b":"\ud83d\ude00é"} `: "",
	} {
		if got := jsonError(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
