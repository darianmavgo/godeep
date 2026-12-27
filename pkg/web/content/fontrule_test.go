package content

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

// What scripts read and write of @font-face rules, compared with what Chromium 162 wrote on
// the same page.
func TestFontRules(t *testing.T) {
	page, err := os.ReadFile("testdata/fontrule/page.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/fontrule/chromium162.txt")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(page)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	lines := func(s string) []string {
		return strings.Split(strings.TrimSpace(strings.ReplaceAll(s, "\r", "")), "\n")
	}
	got, wanted := lines(p.Doc.ByID("o").TextContent()), lines(string(want))
	if len(got) != len(wanted) {
		t.Errorf("%d lines, not %d", len(got), len(wanted))
	}
	for i := range min(len(got), len(wanted)) {
		if strings.TrimSpace(got[i]) != strings.TrimSpace(wanted[i]) {
			t.Errorf("line %d\n got  %s\n want %s", i+1, got[i], wanted[i])
		}
	}
}
