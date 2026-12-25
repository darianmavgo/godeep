package content

import (
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A picture of a style that comes while a mouse rests over a page with a new layout
// is painted: the look at what is under the mouse doesn't keep that to itself.
func TestLatePictureUnderRestingMouse(t *testing.T) {
	let, sent := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/late.png" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><style>#a.on{background:url(/late.png)}</style><div id=a style="height:50px">x</div><p id=b>y</p>`))
			return
		}
		<-let
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 4, 4)))
		close(sent)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{ViewportWidth: 300, ViewportHeight: 200, Fetcher: &fetch.Fetcher{}, WallClock: true, AsyncImages: true, OnUpdate: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(300, nil)
	p.MouseMove(20, 20)
	if _, err := p.EvalConsole(`document.getElementById("a").className = "on"`); err != nil {
		t.Fatal(err)
	}
	for range 10 { // which asks for the picture
		if dirty, _, _ := p.Tick(); dirty {
			p.LayoutBox(300, nil)
		}
	}
	if _, err := p.EvalConsole(`document.getElementById("b").textContent = "another layout"`); err != nil {
		t.Fatal(err)
	}
	p.ConsumeDOMChanged()
	p.LayoutBox(300, nil)
	close(let)
	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("nobody has asked for the picture")
	}
	for end := time.Now().Add(5 * time.Second); len(p.Runtime.Posted()) == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if dirty, _, _ := p.Tick(); !dirty {
		t.Error("the picture has come, and the page says that nothing has changed")
	}
}
