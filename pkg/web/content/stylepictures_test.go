package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

// Pictures in the content of elements and pseudo-elements and those that stand for
// bullets have the room that Chromium 162 gives them.
func TestPicturesOfContentAndLists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, ok := map[string]string{"/r.svg": "width='20' height='14'", "/g.svg": "width='40' height='40'"}[r.URL.Path]
		if ok {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte("<svg xmlns='http://www.w3.org/2000/svg' " + size + "><rect width='99' height='99' fill='red'/></svg>"))
			return
		}
		if r.URL.Path != "/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><style>body { margin: 8px; font: 16px/20px Arial; width: 760px } div, ul { margin: 0 }
#a::before { content: url(r.svg) } #b::before { content: url(g.svg); width: 10px; height: 10px; display: inline-block } #c::before { content: url(r.svg); display: block }
#d::before { content: url(none.svg) } .r { content: url(r.svg) } .g { content: url(g.svg); width: 20px }
#l { list-style-image: url(g.svg) } #m { list-style: inside url(r.svg) } #n { list-style-image: url(none.svg) } #o { list-style: none }
</style><body><div id=a><i>x</i></div><div id=b><i>x</i></div><div id=c><i>x</i></div><div id=d><i>x</i></div>
<div><b id=e class=r>gone</b><img id=f class=g src=r.svg></div><div id=h class=g>gone</div>
<ul id=l><li><i>x</i></ul><ul id=m><li><i>x</i></ul><ul id=n><li><i>x</i></ul><ul id=o><li>x</ul>
<script>const at = (s, ...k) => { const r = document.querySelector(s).getBoundingClientRect(); return k.map((k) => Math.round(r[k])).join() }</script>`))
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL+"/", fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	origin := srv.URL
	evals(t, p, [][2]string{
		{`at("#a i", "left") + " " + at("#a", "height")`, "28 20"},
		{`at("#b i", "left") + " " + at("#b", "height")`, "18 45"},
		{`at("#c", "height")`, "40"},
		{`at("#d i", "left") + " " + at("#d", "height")`, "8 20"},
		{`at("#e", "width", "height") + " " + at("#f", "width", "height") + " " + at("#h", "width", "height")`, "20,14 20,20 20,20"},
		{`at("#l", "height") + " " + at("#l i", "left")`, "45 48"},
		{`at("#m", "height") + " " + at("#m i", "left")`, "20 75"},
		{`at("#n", "height") + " " + at("#n i", "left")`, "20 48"},
		{`getComputedStyle(l.firstChild).listStyleImage`, `url("` + origin + `/g.svg")`},
		{`getComputedStyle(o).listStyleImage + getComputedStyle(o).listStyleType`, "nonenone"},
		{`getComputedStyle(a, "::before").content`, `url("` + origin + `/r.svg")`},
	})
	if strings.Contains(strings.Join(p.Warnings, " "), "panic") {
		t.Error(p.Warnings)
	}
}

// What is under the pointer over a picture in generated content is the element
// that it is of.
func TestPictureOfContentUnderPointer(t *testing.T) {
	p := loadHTML(t, `<!doctype html><style>body { margin: 0 } a::before { content: url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='50' height='50'/>") } #b { content: url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' width='50' height='50'/>") }</style><a id=a href="#x"></a><b id=b></b>`)
	evals(t, p, [][2]string{
		{`document.elementFromPoint(20, 20).id`, "a"},
		{`document.elementFromPoint(70, 20).id`, "b"},
		{`a.getBoundingClientRect().width + " " + b.offsetWidth + " " + a.childNodes.length`, "50 50 0"},
	})
}
