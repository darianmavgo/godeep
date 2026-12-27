package content

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"godeep/pkg/web/fetch"
)

// Computed values of elements that are moved by a transform, aren't shown or have no lines of
// the text around, as Chromium 162 gives them for this page.
func TestComputedOfMoved(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>*{margin:0}#p{position:relative;height:200px;border:3px solid;width:794px}
.a{position:absolute;padding:5px;height:18px;width:20px;transform:translate(-50%,-100%)}#h{display:none}
.t{transition-property:color,top}.u{transition:color 1s,top 2s}</style>
<div id=p><b id=m class=a style="left:50%;top:auto">q</b><i id=r class=a style="top:10px;transform:rotate(10deg)">z</i><i id=k class=a style="translate:3px 4px;transform:none;top:auto">z</i></div>
<div id=h><span id=n class=a>z</span></div><u>a<svg id=s width=9 height=9><title id=ti>x</title><g id=g></g></svg><button id=bt>q</button><b id=in>c</b></u>
<i id=ii class=t>k</i><b id=bb class=u>k</b><div style="display:flex"><p id=no style="display:none">q</p><p id=ye>q</p></div>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range [][3]string{
		{"m", "top", "0px"}, {"m", "bottom", "172px"}, {"m", "left", "397px"},
		{"r", "bottom", "162px"}, {"k", "top", "0px"}, {"k", "left", "0px"},
		{"n", "transform", "none"}, {"no", "min-width", "0px"}, {"ye", "min-width", "auto"},
		{"s", "-webkit-text-decorations-in-effect", "none"}, {"g", "-webkit-text-decorations-in-effect", "none"},
		{"bt", "-webkit-text-decorations-in-effect", "none"}, {"in", "-webkit-text-decorations-in-effect", "underline"},
		{"ti", "transform-origin", "0px 0px"}, {"ii", "transition-behavior", "normal"}, {"bb", "transition-behavior", "normal, normal"},
	} {
		if got := p.ComputedStyle(p.Doc.ByID(c[0]), c[1]); got != c[2] {
			t.Errorf("%s of %s is %q, not %q", c[1], c[0], got, c[2])
		}
	}
}
