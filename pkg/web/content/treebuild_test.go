package content

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A script adds lines to a long page and asks for their size now and then: each time only
// what is new needs a layout.
func BenchmarkTreeBuild(b *testing.B) {
	var list strings.Builder
	for i := range 480 {
		fmt.Fprintf(&list, "<div class=\"row r%d\" data-n=\"%d\"><b>row</b> %d</div>\n", i%7, i, i)
	}
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", `<!doctype html><script>
function build() { const d = document.createElement("div"); document.body.append(d); for (let i = 0; i < 300; i++) { const p = document.createElement("p"); p.textContent = "row " + i; p.className = "r" + i % 7; d.append(p); if (i % 30 === 0) d.offsetHeight; } d.offsetHeight; d.remove(); return 1; }
</script>`+list.String(), Options{ViewportWidth: 1264, ViewportHeight: 805})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	b.ReportAllocs()
	for b.Loop() {
		if got, err := p.EvalConsole("build()"); got != "1" || err != nil {
			b.Fatal(got, err)
		}
	}
}
