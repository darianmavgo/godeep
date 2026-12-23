package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Scripts change elements while the pictures of those elements download. A download that reads the element ends the program with
// "concurrent map read and map write".
func TestDownloadsLeaveElementsAlone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	const page = `<!doctype html><title></title><body><script>
		const im = document.createElement('img');
		im.crossOrigin = 'anonymous';
		for (let n = 0; n < 400; n++) {
			im.src = '/a' + n + '.png';
			for (let k = 0; k < 100; k++) im.setAttribute('data-' + k % 30, n);
			for (let k = 0; k < 30; k++) im.removeAttribute('data-' + k);
		}
		document.title = 'done';
	</script>`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := LoadHTMLWithOptions(ctx, srv.URL+"/", page, Options{ViewportWidth: 300, ViewportHeight: 200, AsyncImages: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := p.Doc.First("title"); got == nil || got.TextContent() != "done" {
		t.Error("the script did not finish")
	}
}
