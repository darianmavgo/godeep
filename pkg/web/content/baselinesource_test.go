package content

import (
	"os"
	"testing"
)

// Where boxes stand on a line by baseline-source, and how high a line is that
// has only characters without a width. The wanted numbers are what Chromium
// 162 gives for the same files.
func TestBaselineSource(t *testing.T) {
	for file, want := range map[string]string{
		"baselinesource.html": "37:0,1 37:0,1 37:0,1 37:0,1 37:0,1 19:0,1 36:8,0 36:26,0 36:26,0 36:8,0 36:26,0 36:8,0 36:8,0 36:26,0 36:8,0 41:31,0 36:26,0 true,true,true,false first auto",
		"zerowidth.html":      "18 18 18 18 18 18 18 18 18 18 18 18",
	} {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := loadHTML(t, string(b)).EvalV8(t.Context(), "document.title")
		if err != nil || got != want {
			t.Errorf("%s: %v (%v)\nChromium: %s", file, got, err, want)
		}
	}
}
