package content

import (
	"os"
	"runtime"
	"testing"
)

// TestFlexBasisSizes has Chromium 149's sizes of 11 flex containers and what
// is in them: flex: 1 is a basis of 0%, which is the content where the
// container has no height, and other bases say how high that gets.
func TestFlexBasisSizes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the sizes are those of the fonts of Windows")
	}
	page, err := os.ReadFile("testdata/flexbasis.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTML(t.Context(), "https://example.test/", string(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.EvalV8(t.Context(), `[...document.querySelectorAll(".c[id]")].map(c=>c.id+":"+[c,...c.children].map(e=>{const r=e.getBoundingClientRect();return Math.round(r.width)+"x"+Math.round(r.height)})).join("\n")`)
	want := `a:200x54,200x36,200x18
b:200x100,200x72,200x28
c:200x100,200x59,200x41
d:200x36,200x36,200x0
e:200x18,150x18,50x18
f:200x50,200x32,200x18
g:200x18,133x18,67x18
h:200x120,200x120
i:200x128,200x40,200x18,200x70
j:200x150,200x92,200x52
k:200x0,200x0`
	if err != nil || got != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
}
