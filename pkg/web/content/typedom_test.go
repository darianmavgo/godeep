package content

import (
	"os"
	"strings"
	"testing"
)

// TestTypedOM asks for styles as objects, as scripts do with attributeStyleMap and
// computedStyleMap(). Each page in testdata/typedom writes what it is told into
// #o, "question => answer", and the text file next to it is what Chromium 162 says.
func TestTypedOM(t *testing.T) {
	for _, name := range []string{"page1", "page2", "page3"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/typedom/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			text, err := os.ReadFile("testdata/typedom/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			p := scripted(t, string(page))
			got := map[string]string{}
			for line := range strings.Lines(p.Doc.ByID("o").TextContent()) {
				ask, says, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " => ")
				got[ask] += says + "\n"
			}
			want := map[string]string{}
			var asked []string
			for line := range strings.Lines(string(text)) {
				ask, says, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " => ")
				if want[ask] == "" {
					asked = append(asked, ask)
				}
				want[ask] += says + "\n"
			}
			if len(asked) < 50 {
				t.Fatalf("only %d questions", len(asked))
			}
			for _, ask := range asked {
				if got[ask] != want[ask] {
					t.Errorf("%s: %s\tChromium %s", ask, got[ask], want[ask])
				}
			}
		})
	}
}
