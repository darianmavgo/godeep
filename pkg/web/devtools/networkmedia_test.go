package devtools

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestNetworkMedia compares with Chromium 162 what Network tells of the files of videos
// and sounds, and of those that another site doesn't give.
func TestNetworkMedia(t *testing.T) {
	const picture = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`
	other := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, text := "text/html", ""
		switch r.URL.Path {
		case "/start", "/": // another page
		case "/media":
			text = `<!doctype html><title>Media</title>
<video id=v src=/beep.webm preload=metadata></video>
  <video poster=/poster.svg><source src=/none.webm type=video/webm><track src=/subs.vtt default></video>
<audio src=/beep.wav preload=metadata></audio>
<picture><source srcset=/set.svg><img src=/pic.svg></picture>
<img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg'/%3E">
<img crossorigin src="OTHER/cors.svg">
<script crossorigin src="OTHER/cors.js"></script>
<script>fetch("OTHER/data").catch(() => {});
const x = new XMLHttpRequest; x.open("PUT", "OTHER/put"); x.send("1");
fetch("OTHER/plain", {mode: "no-cors"}).catch(() => {});</script>
<img src="OTHER/page.png">
<img src="OTHER/gone.png">
<img src="OTHER/corp.svg">
<style>p { background: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='1'/%3E") }</style>
<p>text
<iframe sandbox src=/boxed></iframe>`
			text = strings.ReplaceAll(text, "OTHER", other)
		case "/boxed":
			text = "<title>Boxed</title>\n<img src=/boxed.png>\n<img src=/boxed.svg>"
		case "/boxed.svg", "/poster.svg", "/pic.svg", "/set.svg", "/cors.svg", "/corp.svg":
			if kind, text = "image/svg+xml", picture; r.URL.Path == "/corp.svg" {
				w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			}
		case "/subs.vtt":
			kind, text = "text/vtt", "WEBVTT\n\n00:00.000 --> 00:01.000\nHello\n"
		case "/cors.js":
			kind, text = "text/javascript", "1"
		case "/page.png", "/plain", "/data":
			text = "<!doctype html><title>No picture</title>"
		case "/beep.webm", "/beep.wav":
			f, err := os.Open(filepath.Join("..", "content", "testdata", r.URL.Path))
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			// Its own time is when it was checked out; this is what Chromium was told.
			http.ServeContent(w, r, r.URL.Path, time.Date(2026, 12, 25, 14, 11, 11, 0, time.UTC), f)
			return
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", kind)
		_, _ = io.WriteString(w, text)
	}))
	defer server.Close()
	at := server.URL
	other = strings.Replace(at, "127.0.0.1", "localhost", 1)

	say := func(c asker) map[string]string {
		got := c.do("Network.enable", "")
		got = append(got, c.do("Page.enable", "")...)
		got = append(got, c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/media"}`, at))...)
		for range 15 {
			time.Sleep(100 * time.Millisecond)
			got = append(got, c.run("0")...)
		}
		l := byRequest(t, got, at)
		for name, s := range l {
			s = strings.ReplaceAll(strings.ReplaceAll(s, other, "OTHER"), strings.TrimPrefix(other, "http://"), "HOST")
			l[name] = strings.ReplaceAll(s, "bytes=0-1048575", "bytes=0-") // Gomium takes files of media in parts
			if n := strings.Replace(name, other, "OTHER", 1); n != name {
				l[n] = l[name]
				delete(l, name)
			}
		}
		return l
	}
	// Opaque Response Blocking: Gomium gives these to the page.
	kept := map[string]bool{"OTHER/page.png": true, "OTHER/gone.png": true, "OTHER/plain": true}
	identity := [][2]string{{"  \"Accept-Encoding\": \"identity\",\n", ""}}
	differ := map[string][][2]string{"/beep.webm": identity, "/beep.wav": identity, "/none.webm": identity, "/subs.vtt": {{"\"Sec-Fetch-Dest\": \"track\"", "\"Sec-Fetch-Dest\": \"empty\""}}}
	file := filepath.Join("testdata", "networkmedia.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		var b strings.Builder
		l := say(newChromium(t, chromium, at+"/start"))
		for _, name := range slices.Sorted(keysOf(l)) {
			fmt.Fprintf(&b, "=== %s\n%s", name, l[name])
		}
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/start")
	o.byTime = true
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	for _, part := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")[1:] {
		name, want, _ := strings.Cut(part, "\n")
		if name == "/favicon.ico" {
			continue // the window asks for it, and here is none
		}
		switch {
		case name == "/none.webm": // Chromium may give it up before its end has come
			end := regexp.MustCompile(`(?s)(data: [^\n]*\n)?Network\.loading(Finished|Failed) \{.*?\n\}\n`)
			got[name], want = end.ReplaceAllString(got[name], ""), end.ReplaceAllString(want, "")
		case name == "/boxed": // Chromium tells of the end to the frame's own target
			got[name] = got[name][:strings.Index(got[name], "data: ")] + got[name][strings.Index(got[name], "Network.requestWillBeSentExtraInfo"):]
		case strings.HasPrefix(name, "data:") && strings.Contains(name, "width"): // Chromium says how far the parser is, which has gone on
			want = regexp.MustCompile(` +"(line|column)Number": \d+,\n`).ReplaceAllString(want, "")
		}
		// What Gomium asks and gets otherwise than Chromium so far.
		if kept[name] {
			delete(got, name)
			continue
		}
		for _, r := range differ[name] {
			want = strings.Replace(want, r[0], r[1], 1)
		}
		if d := lineDiff(got[name], want); d != "" {
			t.Errorf("%s:\n%s", name, d)
		}
		delete(got, name)
	}
	delete(got, "/favicon.ico")
	for name := range got {
		t.Errorf("%s isn't requested by Chromium", name)
	}
}
