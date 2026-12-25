package content

import (
	"os"
	"strings"
	"testing"
)

// What scripts read of declared values, beside what Chromium 162 answers on the
// same pages: braces in custom properties, and calculations, which Typed OM has
// as they were written.
func TestDeclaredValues(t *testing.T) {
	for _, name := range []string{"braces", "sums", "sheet"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/declared/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			text, err := os.ReadFile("testdata/declared/" + name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for line := range strings.Lines(scripted(t, string(page)).Doc.ByID("o").TextContent()) {
				got[strings.TrimSpace(line)] = true
			}
			asked := 0
			for line := range strings.Lines(string(text)) {
				if line = strings.TrimSpace(line); line != "" {
					if asked++; !got[line] {
						t.Errorf("Chromium has %s", line)
					}
				}
			}
			if asked < 7 {
				t.Fatalf("only %d questions", asked)
			}
		})
	}
}
