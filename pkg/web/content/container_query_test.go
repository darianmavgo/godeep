package content

import (
	"os"
	"strings"
	"testing"
)

// Container queries beside what Chromium 162 answers on the same page: style()
// in its forms, sizes, names, pseudo-elements, slots, and what changes later.
func TestContainerQueriesOfScripts(t *testing.T) {
	page, err := os.ReadFile("testdata/container/page.html")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile("testdata/container/page.txt")
	if err != nil {
		t.Fatal(err)
	}
	p := scripted(t, string(page))
	got := strings.Split(strings.TrimSpace(p.Doc.ByID("o").TextContent()), "\n")
	want := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(text), "\r", "")), "\n")
	if len(want) < 65 || len(got) != len(want) {
		t.Fatalf("%d answers for %d questions: %v", len(got), len(want), p.JSErrors)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s\nChromium has %s", got[i], want[i])
		}
	}
}
