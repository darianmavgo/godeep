package css

import (
	"fmt"
	"strings"
	"testing"
)

func TestImportPlaces(t *testing.T) {
	for text, want := range map[string]string{
		"@charset \"utf-8\";\n\n@import url(\"408.css\");\n\nli {\n}\n@import url(\"410.css\");": "[[3 1]]",
		"/* @import 'a';\n */ @import 'a'; é𝄞@import 'b';":                                        "[[2 5]]",
		"@import 'a';@import /* x\n */ 'b' screen;\n  @layer x;\n @import 'c'":                     "[[1 1] [1 13]]",
		"p{}": "[]",
	} {
		var got [][2]int
		for _, at := range ImportPlaces(text) {
			before := text[:at]
			got = append(got, [2]int{strings.Count(before, "\n") + 1, len([]rune(before[strings.LastIndex(before, "\n")+1:])) + 1})
		}
		if fmt.Sprint(got) != want {
			t.Errorf("%q: %v, want %s", text, got, want)
		}
	}
}
