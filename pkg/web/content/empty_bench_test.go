package content

import (
	"context"
	"testing"
)

// An empty page is mostly the browser's own scripts, which every frame has.
func BenchmarkEmptyPage(b *testing.B) {
	b.ReportAllocs()
	for range b.N {
		p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", `<!doctype html><body><script>1</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}
