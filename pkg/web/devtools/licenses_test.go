package devtools

import (
	"strings"
	"testing"
)

// TestLicenses looks for the license of every library that the frontend has.
func TestLicenses(t *testing.T) {
	data, ok := File("LICENSES.txt")
	if !ok {
		t.Fatal("no LICENSES.txt")
	}
	text := string(data)
	want := map[string]bool{"devtools-frontend": true, "axe-core 4.14.1 (in lighthouse)": true, "libraries in lighthouse": true, "rxjs (in puppeteer)": true, "jpeg-js (in lighthouse)": true}
	for name := range files() {
		if rest, ok := strings.CutPrefix(name, "third_party/"); ok {
			part, _, _ := strings.Cut(rest, "/")
			want[part] = true
		}
	}
	if len(want) < 20 {
		t.Errorf("only %d libraries", len(want))
	}
	for part := range want {
		if !strings.Contains(text, "==== "+part+" ====\n") {
			t.Errorf("no license of %s", part)
		}
	}
}
