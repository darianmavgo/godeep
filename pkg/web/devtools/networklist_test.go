package devtools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkList compares with Chromium 162 which requests Network lists for small pages,
// and who asked for each: files that a page uses many times, the pictures of the controls
// of videos and sounds, and what is asked for once the parser pauses.
func TestNetworkList(t *testing.T) {
	t.Parallel() // it mostly waits
	pages := []string{
		`<video controls src=beep.webm></video>`,
		`<video controls muted src=beep.webm><track default src=subs.vtt></video>`,
		`<video controls></video>`,
		`<video controls src=none.webm></video>`,
		`<video controls autoplay muted loop src=beep.webm></video>`,
		`<video controls width=100 src=beep.webm></video>`,
		`<video controls preload=none src=beep.webm></video>`,
		`<video src=beep.webm></video>`,
		`<video hidden controls src=beep.webm></video>`,
		`<audio controls src=beep.wav></audio>`,
		`<audio controls muted src=beep.wav></audio>`,
		`<audio controls src=none.wav></audio>`,
		`<style>:root{color-scheme:dark}</style><audio controls src=beep.wav></audio>`,
		"<video controls src=beep.webm></video><video controls src=beep.webm></video>\n<p>\n",
		"<video src=beep.webm></video>\n<script>1</script>\n<p>later",
		"<video src=beep.webm></video>\n<script src=slow.js></script>\n<p>later",
		"<link rel=preload as=style href=site.css>\n<link rel=stylesheet href=site.css>\n<link rel=preload as=script href=site.js>\n<script src=site.js></script>",
		"<img src=pic.svg>\n<img src=pic.svg><img src=pic.svg><script>onload = () => { for (let i = 0; i < 3; i++) document.body.append(Object.assign(new Image, {src: 'pic.svg'})) }</script>",
		"<title>a</title>\n<link rel=stylesheet href=site.css><img src=pic.svg><iframe src=inner></iframe>",
	}
	page := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, text := "text/html", "<!doctype html>"
		switch r.URL.Path {
		case "/start":
		case "/p":
			text += page
		case "/inner":
			text += "<link rel=stylesheet href=site.css><img src=pic.svg><p>inner"
		case "/slow.js":
			time.Sleep(100 * time.Millisecond)
			kind, text = "text/javascript", "1"
		case "/site.js":
			kind, text = "text/javascript", "1"
		case "/site.css":
			kind, text = "text/css", "p { color: green }"
		case "/pic.svg":
			kind, text = "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`
		case "/subs.vtt":
			kind, text = "text/vtt", "WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n"
		case "/beep.webm", "/beep.wav":
			http.ServeFile(w, r, filepath.Join("..", "content", "testdata", r.URL.Path))
			return
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", kind)
		if kind != "text/html" {
			w.Header().Set("Cache-Control", "max-age=600")
		}
		_, _ = io.WriteString(w, text)
	}))
	defer server.Close()
	at := server.URL

	names := map[string]string{}
	icons, err := playerFiles.ReadDir("playericons")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range icons {
		b, _ := playerFiles.ReadFile("playericons/" + f.Name())
		names["data:image/svg+xml;base64,"+base64.StdEncoding.EncodeToString(bytes.ReplaceAll(b, []byte("\r"), nil))] = f.Name()
	}
	say := func(c asker) string {
		var all strings.Builder
		c.do("Network.enable", "")
		c.do("Page.enable", "")
		for _, page = range pages {
			got := c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/p"}`, at))
			for range 12 {
				time.Sleep(80 * time.Millisecond)
				got = append(got, c.run("0")...)
			}
			kept := map[string]string{}
			for _, m := range got {
				if strings.Contains(m, `"Network.requestServedFromCache"`) {
					var e struct{ Params struct{ RequestID string } }
					_ = json.Unmarshal([]byte(m), &e)
					kept[e.Params.RequestID] = " from memory"
				}
			}
			var l []string
			for _, m := range got {
				var e struct {
					Method string
					Params struct {
						RequestID, Type string
						Request         struct{ URL string }
						Initiator       struct {
							Type, URL                string
							LineNumber, ColumnNumber int
						}
					}
				}
				if !strings.Contains(m, `"Network.requestWillBeSent"`) || json.Unmarshal([]byte(m), &e) != nil {
					continue
				}
				p := e.Params
				if name := names[p.Request.URL]; name != "" { // whether the parser was through by then is up to the clock
					l = append(l, name+" "+p.Type+kept[p.RequestID])
					continue
				}
				if strings.HasSuffix(p.Request.URL, "/favicon.ico") {
					continue
				}
				// Once Chromium has seen the end of the text it is one further.
				if in := &p.Initiator; in.LineNumber == strings.Count(page, "\n") && p.Type != "Document" {
					end := len(page) - strings.LastIndex(page, "\n") - 1
					if in.LineNumber == 0 {
						end += len("<!doctype html>")
					}
					in.ColumnNumber = min(in.ColumnNumber, end)
				}
				l = append(l, fmt.Sprintf("%s %s by %s %s:%d:%d%s", strings.TrimPrefix(p.Request.URL, at), p.Type, p.Initiator.Type, strings.TrimPrefix(p.Initiator.URL, at),
					p.Initiator.LineNumber, p.Initiator.ColumnNumber, kept[p.RequestID]))
			}
			slices.Sort(l)
			fmt.Fprintf(&all, "=== %q\n%s\n", page, strings.Join(l, "\n"))
		}
		return all.String()
	}
	file := filepath.Join("testdata", "networklist.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/start"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/start")
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	if d := lineDiff(got, string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))); d != "" {
		t.Errorf("\n%s\nall:\n%s", d, got)
	}
}
