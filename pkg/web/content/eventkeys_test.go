package content

import (
	"context"
	"testing"
)

// Scripts that list or stringify an event see isTrusted alone, as in Chrome.
func TestEventKeys(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.org/", `<!doctype html><script>
		seen = ""; addEventListener("x", (e) => { seen = JSON.stringify(e) + Object.keys(e) + (e.target === window) + e.detail });
		dispatchEvent(new CustomEvent("x", { detail: 7 }));
	</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = `{"isTrusted":false}isTrustedtrue7`
	if got, err := p.EvalV8(context.Background(), `seen`); err != nil || got != want {
		t.Errorf("%s, %v; want %s", got, err, want)
	}
}
