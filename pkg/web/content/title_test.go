package content

import (
	"context"
	"testing"
)

// The title in a picture is not the page's, for scripts or for the tab.
func TestTitleInPicture(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body><svg id="s"><title>Logo</title></svg>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(src, want string) {
		t.Helper()
		if got, err := p.EvalV8(context.Background(), src); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
	if p.Title != "" {
		t.Errorf("tab says %q", p.Title)
	}
	eval(`document.title`, "")
	eval(`document.title = " A\n page "; document.title + "|" + document.head.innerHTML + "|" + s.innerHTML`, "A page|<title> A\n page </title>|<title>Logo</title>")
	p.Tick()
	if p.Title != "A page" {
		t.Errorf("tab says %q", p.Title)
	}
}
