package content_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

// TestMembersAsChromium runs the scripts in testdata/members, each of which
// gives a line for every answer. The .txt next to it is what Chromium 162 gave.
func TestMembersAsChromium(t *testing.T) {
	// What Gomium doesn't do yet.
	known := map[string]bool{
		"DOMMatrix.fromFloat32Array([1])":                       true, // which class of array it's given isn't checked
		"Object.keys(DOMMatrix.prototype).join()":               true, // the order of members
		"Object.keys(DOMMatrixReadOnly.prototype).join()":       true,
		"d.items===d.items":                                     true, // Chromium gives another object each time
		"d.types":                                               true, // Chromium keeps the capitals that add was given
		"Object.keys(DataTransferItem.prototype).sort().join()": true, // no getAsFileSystemHandle and webkitGetAsEntry
		"{const u=new SpeechSynthesisUtterance();u.rate='q'}":   true, // says double for float
		"noaccept": true, // the text leaves out the first of two methods
		"new DOMMatrix('translate(calc(1px + 2px))')": true,
	}
	scripts, _ := filepath.Glob("testdata/members/*.js")
	if len(scripts) == 0 {
		t.Fatal("no scripts")
	}
	for _, f := range scripts {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".js"), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			chromium, err := os.ReadFile(strings.TrimSuffix(f, ".js") + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			p, err := content.LoadHTMLWithOptions(context.Background(), "https://example.test/", "<!doctype html><title>t</title><body onload=0>", content.Options{ViewportWidth: 800, ViewportHeight: 600})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			v, err := p.Runtime.EvalAny(string(src))
			if err != nil {
				t.Fatal(err)
			}
			s, _ := v.(string)
			got, want := strings.Split(s, "\n"), strings.Split(strings.TrimSpace(strings.ReplaceAll(string(chromium), "\r", "")), "\n")
			if len(got) != len(want) {
				t.Fatalf("%d answers, not %d", len(got), len(want))
			}
			for i, w := range want {
				name, _, _ := strings.Cut(w, " => ")
				if got[i] != w && !known[name] {
					t.Errorf("%s\nnot\n%s", got[i], w)
				}
			}
		})
	}
}
