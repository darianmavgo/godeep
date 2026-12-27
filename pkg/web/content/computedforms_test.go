package content

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"godeep/pkg/web/fetch"
)

// What Chromium 162 says of form elements that the browser draws or places by itself.
func TestComputedOfForms(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>.q{border-radius:0}</style><input type=radio id=a><input type=radio id=q class=q><input type=radio id=n style="appearance:none">
<input type=checkbox id=c><input type=password id=p><fieldset><legend id=l>x</legend></fieldset><fieldset><legend id=m style="margin:3px 4px">x</legend>y</fieldset>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	for _, c := range [][3]string{
		{"a", "border-top-left-radius", "50%"}, {"q", "border-top-left-radius", "50%"}, {"n", "border-top-left-radius", "0px"}, {"c", "border-top-left-radius", "0px"},
		{"p", "-webkit-text-security", "disc"}, {"a", "-webkit-text-security", "none"},
		{"l", "margin-top", "0px"}, {"l", "margin-bottom", "0px"}, {"m", "margin-top", "3px"}, {"m", "margin-block-end", "3px"}, {"m", "margin-left", "4px"},
	} {
		if got := p.ComputedStyle(p.Doc.ByID(c[0]), c[1]); got != c[2] {
			t.Errorf("%s of %s is %q, not %q", c[1], c[0], got, c[2])
		}
	}
}
