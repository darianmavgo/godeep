package devtools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

// BenchmarkComputedStyle answers CSS.getComputedStyleForNode for the lines of a list, as the
// Elements panel asks for each line that it shows.
func BenchmarkComputedStyle(b *testing.B) {
	p, err := content.LoadHTMLWithOptions(context.Background(), "https://a.test/", "<style>p { margin: 3px; color: red }</style><div style='width:300px'>"+strings.Repeat("<p>a line", 20)+"</div>", content.Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	lines := p.Doc.First("div").Children
	b.ReportAllocs()
	for b.Loop() {
		for _, n := range lines {
			if _, err := json.Marshal(obj{"computedStyle": computedOf(p, n, "")}); err != nil {
				b.Fatal(err)
			}
		}
	}
}
