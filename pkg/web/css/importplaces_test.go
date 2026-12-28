package css

import (
	"fmt"
	"testing"
)

func TestImportPlaces(t *testing.T) {
	for text, want := range map[string]string{
		"@charset \"utf-8\";\n\n@import url(\"408.css\");\n\nli {\n}\n@import url(\"410.css\");": "[[3 1]]",
		"/* @import 'a';\n */ @import 'a'; é𝄞@import 'b';":                                        "[[2 5]]",
		"@import 'a';@import /* x\n */ 'b' screen;\n  @layer x;\n @import 'c'":                     "[[1 1] [1 13]]",
		"p{}": "[]",
	} {
		head, _ := ImportHead(text)
		if got := fmt.Sprint(ImportPlaces(text, head)); got != want {
			t.Errorf("%q: %s of %q, want %s", text, got, head, want)
		}
	}
}
