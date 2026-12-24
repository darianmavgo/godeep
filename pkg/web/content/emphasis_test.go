package content

import (
	"runtime"
	"testing"
)

// TestEmphasisRoom has the heights of lines with marks at their letters in
// Chromium 149 on Windows: over them, under them, and in lines with room.
func TestEmphasisRoom(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the heights are those of the fonts of Windows")
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", `
<!doctype html><style>body{margin:0;font-family:Arial}div{border:1px solid;float:left;text-emphasis:"x"}</style>
<div style="font-size:18px">a</div><div style="font-size:40px">a</div><div style="font-size:100px">a</div><div style="font-size:200px">a</div>
<div style="font-size:100px;text-emphasis:none">a</div><div style="font-size:200px;text-emphasis:none">a</div><div style="font-size:18px;text-emphasis:none">a</div><div style="font-size:100px;font-family:Georgia">a</div><div style="font-size:100px;font-family:Georgia;text-emphasis:none">a</div><div style="font-size:100px;text-emphasis-position:under">a</div><div style="font-size:100px;text-emphasis:circle">a</div>
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "28,61,151,302,115,230,21,150,114,163,151"
	got, err := p.EvalV8(t.Context(), `[...document.querySelectorAll("div")].map(d => d.offsetHeight-2).join()`)
	if got != want || err != nil {
		t.Errorf("%s, %v; want %s", got, err, want)
	}
}
