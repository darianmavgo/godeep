package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/darianmavgo/gomium/web/fetch"
)

// The history of a tab whose first page is still to come has nothing to forget. A replay asks
// that of each window that the page opens.
func TestForgetOthersAtFirst(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<title>first</title>"))
		}
	}))
	defer srv.Close()
	b := newWebSite(t).window(t, Options{Fetcher: fetch.New()}, srv.URL+"/")
	w := b.win.tab()
	for i := 0; i < 500 && w.before == nil; i++ { // the load begins with a frame
		b.frame()
	}
	if w.web.has() || !w.forgetOthers() {
		t.Errorf("before the first page (there is one: %v) the history can't be pruned", w.web.has())
	}
	close(hold)
	b.title("first")
	if !w.forgetOthers() || len(w.history) != 1 {
		t.Errorf("with a page the history has %d entries, or can't be pruned", len(w.history))
	}
}
