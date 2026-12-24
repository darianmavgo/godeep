package gomiumgio

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
)

// A page is there while its document is still coming in: it is drawn, and its load
// can be stopped or left for another page.
func TestPageWhileItArrives(t *testing.T) {
	for _, script := range []string{"", "<script>window.n = 1</script>"} {
		for _, end := range []string{"end", "stop", "leave", "break"} {
			t.Run(end+" "+strings.Trim(script, "<>/"), func(t *testing.T) {
				step, gone := make(chan bool), make(chan bool, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					if r.URL.Path != "/parts" {
						io.WriteString(w, "<!doctype html><title>Other</title><p>other")
						return
					}
					for _, part := range []string{"<!doctype html><title>Parts</title>" + script + "<p>first</p>", "<p>second</p>", "<p>third</p>"} {
						io.WriteString(w, part)
						w.(http.Flusher).Flush()
						select {
						case more := <-step:
							if !more {
								panic(http.ErrAbortHandler)
							}
						case <-r.Context().Done():
							gone <- true
							return
						}
					}
				}))
				defer srv.Close()
				w := open(t, srv.URL+"/")
				r := newRig(image.Pt(800, 600))
				text := func() string {
					if w.web.page == nil {
						return ""
					}
					w.takeBack(time.Second)
					b := w.web.page.Doc.First("body")
					if b == nil {
						return ""
					}
					return strings.Join(strings.Fields(strings.ReplaceAll(b.InnerHTML(), "</p>", " ")), " ")
				}
				until := func(what string, ok func() bool) {
					t.Helper()
					for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
						if time.Now().After(end) {
							t.Fatalf("no %s: %q", what, text())
						}
						r.frame(16*time.Millisecond, func(gtx layout.Context) { w.win.Frame(gtx) })
					}
				}
				w.navigate(srv.URL+"/parts", true)
				until("first part", func() bool { return text() == "<p>first" && w.web.cacheValid && w.title() == "Parts" })
				step <- true
				until("second part", func() bool { return text() == "<p>first <p>second" })
				if !w.loading {
					t.Error("the load is over")
				}
				want := "<p>first <p>second"
				switch end {
				case "end":
					step <- true
					step <- true
					want += " <p>third"
				case "break":
					step <- false
				case "stop":
					r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
				case "leave":
					w.navigate(srv.URL+"/", true)
					want = "<p>other"
				}
				until("end", func() bool { return !w.loading && text() == want })
				if end == "stop" || end == "leave" {
					select {
					case <-gone:
					case <-time.After(5 * time.Second):
						t.Error("the download goes on")
					}
				}
				if at := w.history[w.at]; end != "leave" && at != srv.URL+"/parts" {
					t.Error("the address is", at)
				}
			})
		}
	}
}
