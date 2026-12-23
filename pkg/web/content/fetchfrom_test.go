package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scripts change elements while the pictures and scripts of those elements
// download. A download that reads the element ends the program with
// "concurrent map read and map write".
func TestDownloadsLeaveElementsAlone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	var b strings.Builder
	b.WriteString(`<!doctype html><body>`)
	for i := range 60 {
		b.WriteString(`<img crossorigin src="/a` + strconv.Itoa(i) + `.png">`)
	}
	b.WriteString(`<script>
		const all = [...document.images];
		for (let i = 0; i < 60; i++) {
			const s = document.createElement('script');
			s.src = '/b' + i + '.js';
			document.body.append(s);
			all.push(s);
		}
		for (let n = 0; n < 200; n++)
			for (const e of all) { e.setAttribute('data-' + n % 20, n); e.removeAttribute('data-' + (n + 7) % 20); }
		document.title = 'done';
	</script>`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := LoadHTMLWithOptions(ctx, srv.URL+"/", b.String(), Options{ViewportWidth: 300, ViewportHeight: 200, AsyncImages: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := p.Doc.First("title"); got == nil || got.TextContent() != "done" {
		t.Error("the script did not finish")
	}
}
