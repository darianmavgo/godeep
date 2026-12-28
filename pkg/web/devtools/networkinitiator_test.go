package devtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNetworkInitiator has what asks for a file said as closely as in Chromium: the innermost
// call only, unless a client looks at the scripts (V8Debugger::captureStackTrace), and the
// place of an @import only for the CSS of the tools (initiator-at-import-rule.js).
func TestNetworkInitiator(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		files := map[string]string{"/a.css": "/* a */\n\n  @import 'b.css';", "/b.css": "p {}",
			"/quiet": "<p>no scripts", "/frame": "<!doctype html>\n<style>\n@import 'a.css';</style>",
			"/c.css": "/* c */\n\n  @import 'd.css';", "/d.css": "p {}", "/other": "<!doctype html>\n<style>\n@import 'c.css';</style>"}
		kind := "text/html"
		if strings.HasSuffix(r.URL.Path, ".css") {
			kind = "text/css"
		}
		rw.Header().Set("Content-Type", kind)
		_, _ = rw.Write([]byte(files[r.URL.Path]))
	}))
	defer s.Close()
	c := newOwn(t, s.URL+"/")
	of := "" // the document and the frame of the last request
	by := func(script, file string) string {
		t.Helper()
		next := c.run(script)
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); next = c.run("0") {
			for _, m := range next {
				var e struct {
					Method string
					Params struct {
						Request              struct{ URL string }
						DocumentURL, FrameID string
						Initiator            struct {
							Type                     string
							LineNumber, ColumnNumber int
							Stack                    struct {
								CallFrames []struct{ FunctionName string }
							}
						}
					}
				}
				_ = json.Unmarshal([]byte(m), &e)
				if i := e.Params.Initiator; e.Method == "Network.requestWillBeSent" && strings.HasSuffix(e.Params.Request.URL, file) {
					of = e.Params.DocumentURL + " " + e.Params.FrameID
					return fmt.Sprint(i.Type, " ", i.LineNumber, ":", i.ColumnNumber, " ", i.Stack.CallFrames)
				}
			}
		}
		t.Fatal("no request for " + file)
		return ""
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	const asks = `function inner(to) { fetch(to) } function outer(to) { inner(to) } `
	const frame = `document.body.append(Object.assign(document.createElement("iframe"), {src: "/frame"})); 0`
	c.do("Network.enable", "")
	is("without Runtime", by(asks+`outer("/1"); 0`, "/1"), "script 0:0 [{inner}]")
	is("an import without CSS", by(frame, "/b.css"), "parser 0:0 []")
	c.do("Runtime.enable", "")
	is("with Runtime", by(asks+`outer("/2"); 0`, "/2"), "script 0:0 [{inner} {outer} {}]")
	by(`document.body.append(Object.assign(document.createElement("iframe"), {src: "/quiet"})); 0`, "/quiet")
	quiet := of
	c.settle(300 * time.Millisecond)
	is("the page has a frame ask", by(`const ask = (to) => frames[frames.length - 1].fetch(to); ask("/4"); 0`, "/4"), "script 0:0 [{ask} {}]")
	is("the request is of the frame", of, quiet)
	c.do("Runtime.disable", "")
	is("without it again", by(asks+`outer("/3"); 0`, "/3"), "script 0:0 [{inner}]")
	c.do("DOM.enable", "")
	c.do("CSS.enable", "")
	is("an import of the document", by(frame, "/a.css"), "parser 2:24 []")
	is("one of a file that is kept", by(frame, "/b.css"), "parser 0:0 []") // who asked first
	is("one of a file", by(strings.Replace(frame, "/frame", "/other", 1), "/d.css"), "parser 2:2 []")
}
