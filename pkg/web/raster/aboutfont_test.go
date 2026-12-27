package skia

import (
	"os"
	"testing"
)

// The axes are those of the file's own table; Chromium 162 tells the developer tools the same.
func TestAboutFont(t *testing.T) {
	for file, want := range map[string]string{
		"../../woff2/testdata/Inter.var.latin.woff2": "Inter",
		"roboto/Roboto-Bold.woff2":                   "Roboto",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		family, axes := AboutFont(b)
		t.Log(family, axes)
		if family != want {
			t.Errorf("%s is of %q, not %q", file, family, want)
		}
		for cut := 0; cut < len(b); cut += 997 { // a damaged one
			AboutFont(b[:cut])
		}
	}
}
