package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A site icon that isn't there is an error in the console, once: it isn't asked for again.
func TestMissingIconInConsole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	icons := NewIcons(nil)
	for visit, want := range []int{1, 0} {
		f := fetch.New()
		defer f.Close()
		p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: f, Icons: icons, ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			p.Tick()
			if p.icon.done != nil {
				<-p.icon.done
				break
			}
		}
		n := 0
		p.devtoolsMu.Lock()
		for _, e := range p.notes {
			if e.URL == srv.URL+"/favicon.ico" && strings.Contains(e.Text, "404 (Not Found)") {
				n++
			}
		}
		if len(p.Network) > 1 {
			t.Errorf("visit %d: it counts as a file of the page: %v", visit, p.Network)
		}
		p.devtoolsMu.Unlock()
		if n != want {
			t.Errorf("visit %d: said %d times, want %d", visit, n, want)
		}
	}
}
