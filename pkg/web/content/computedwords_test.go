package content

import (
	"strings"
	"testing"
)

// What Chromium 162 answers for the computed values of these, set by a sheet
// on a div of 400px in one of the same width.
func TestComputedWords(t *testing.T) {
	var sheet, body strings.Builder
	cases := [][2]string{
		{"display: block flow-root list-item", "flow-root list-item"},
		{"display: inline flow-root", "inline-block"},
		{"display: block flex", "flex"},
		{"font-style: oblique 10deg", "oblique 10deg"},
		{"justify-content: flow-end", "flow-end"},
		{"align-items: unsafe center", "unsafe center"},
		{"justify-items: left legacy", "legacy left"},
		{"letter-spacing: 50%", "50%"},
		{"letter-spacing: 1px", "1px"},
		{"text-indent: calc(10px + 5%)", "calc(5% + 10px)"},
		{"border-spacing: calc(1px * 3)", "3px"},
		{"contain-intrinsic-width: min(10px, 2em)", "10px"},
		{"scroll-margin-top: calc(1px * 3)", "3px"},
		{"outline-offset: .1rem", "1px"},
		{"outline-offset: -.5px", "-1px"},
		{"unicode-bidi: normal", "normal"},
		{"unicode-bidi: -webkit-isolate", "isolate"},
		{"color: red", "rgb(255, 0, 0)"},
		{"stroke-dasharray: 3 3", "3px, 3px"},
		{"stroke-width: 1em", "16px"},
		{"fill-opacity: 1.5", "1"},
		{"scale: 100% 100%", "1"},
		{"object-position: bottom 10% right 20%", "80% 90%"},
		{"transform-origin: 1px 2px 3px", "1px 2px 3px"},
		{"text-wrap: pretty nowrap", "nowrap pretty"},
		{"color-scheme: only light", "light only"},
		{"flex-wrap: balance", "balance"},
		{"clear: inline-end", "inline-end"},
		{"resize: auto", "both"},
		{"background-repeat: no-repeat space", "no-repeat space"},
		{"paint-order: stroke fill", "stroke"},
		{"border-radius: 1px 2% / 3px 4px", "1px 2% / 3px 4px"},
		{"text-decoration: underline 10px", "underline 10px"},
		{"text-overflow: \"text\"", "\"text\""},
		{"-webkit-background-size: 10px", "10px 10px"},
		{"font-size: -webkit-xxx-large", "48px"},
		{"font-size: calc(30% - 40px)", "0px"},
	}
	for i, c := range cases {
		id := "e" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		sheet.WriteString("#" + id + "{" + c[0] + "}")
		body.WriteString("<div id=" + id + "></div>")
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", "<!doctype html><style>"+sheet.String()+"</style><body>"+body.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, c := range cases {
		id := "e" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		prop, _, _ := strings.Cut(c[0], ":")
		if got := p.ComputedStyle(p.Doc.ByID(id), prop); got != c[1] {
			t.Errorf("%s: got %q, want %q", c[0], got, c[1])
		}
	}
}
