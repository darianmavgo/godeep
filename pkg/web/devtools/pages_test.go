package devtools

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestPageAndNetwork has a server's pages answer the commands that the panels Network,
// Sources and Application need.
func TestPageAndNetwork(t *testing.T) {
	var mu sync.Mutex
	var got []string // what the server was asked
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, strings.Join(strings.Fields(r.Method+" "+r.URL.Path+" "+r.Header.Get("Cache-Control")+" "+r.Header.Get("X-Mine")+" "+string(body)), " "))
		mu.Unlock()
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><title>One</title><body style="margin:0;background:#00f"><script src=/kept.js></script>`+
				`<div style="height:2000px"></div><div style="height:100px;background:#0f0"></div>`)
		case "/kept.js":
			w.Header().Set("Cache-Control", "max-age=1000")
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "// Größe\nvar before = window.early;")
		case "/map":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"version":3}`)
		case "/xhr":
			io.WriteString(w, "ok")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	at := server.URL
	asked := func(what string) (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range got {
			if s == what {
				n++
			}
		}
		return n
	}
	b := newTab(t, "about:blank")
	c := &listener{}
	var answers sync.Map
	s := NewSession(b, func(m []byte) {
		c.take(m)
		var a struct {
			ID     int
			Result map[string]any
			Error  *Error
		}
		if json.Unmarshal(m, &a) == nil && a.ID > 0 {
			answers.Store(a.ID, a.Result)
			if a.Error != nil {
				answers.Store(a.ID, map[string]any{"error": a.Error.Message})
			}
		}
	})
	defer s.Close()
	b.shown = s.Shows
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("never:", what)
			}
			b.tick()
		}
	}
	id := 0
	do := func(method string, params map[string]any) (out map[string]any) {
		t.Helper()
		id++
		m, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
		s.Receive(m)
		until(method, func() bool {
			a, ok := answers.Load(id)
			if ok {
				out = a.(map[string]any)
			}
			return ok
		})
		return out
	}
	run := func(js string) string {
		t.Helper()
		v, _, err := b.page.Runtime.EvalText(js, "test")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	same := func(what string, got any, want string) {
		t.Helper()
		if g := fmt.Sprint(got); g != want {
			t.Errorf("%s: %s, want %s", what, g, want)
		}
	}

	do("Network.enable", nil)
	early := do("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "window.early = 'first'"})
	b.Navigate(at + "/")
	same("the script for new documents", run("before"), "first")
	b.Navigate(at + "/")
	same("requests for what is kept", asked("GET /kept.js"), "1")
	do("Network.setCacheDisabled", map[string]any{"cacheDisabled": true})
	do("Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": early["identifier"]})
	b.Navigate(at + "/")
	same("requests with the cache disabled", asked("GET /kept.js no-cache"), "1")
	same("after that script was removed", run("String(before)"), "undefined")
	do("Network.setCacheDisabled", map[string]any{"cacheDisabled": false})
	b.Navigate(at + "/")
	same("requests with the cache enabled again", asked("GET /kept.js no-cache")+asked("GET /kept.js"), "2")
	same("a script that is gone", do("Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": early["identifier"]})["error"], "Script not found")

	run(`{const x = new XMLHttpRequest; x.open("POST", "/xhr"); x.setRequestHeader("X-Mine", "yes"); x.send("needle")}`)
	until("the request", func() bool { return asked("POST /xhr yes needle") == 1 })
	sent := func(path string) string {
		e := c.find(func(e event) bool { return e.Method == "Network.requestWillBeSent" && e.Params.Request.URL == at+path })
		return e.Params.RequestID
	}
	do("Network.replayXHR", map[string]any{"requestId": sent("/xhr")})
	until("the request once more", func() bool { return asked("POST /xhr yes needle") == 2 })
	same("no XHR", do("Network.replayXHR", map[string]any{"requestId": sent("/kept.js")})["error"], "Given id does not correspond to XHR")

	load := func(path string) map[string]any {
		r := do("Network.loadNetworkResource", map[string]any{"frameId": s.FrameID(), "url": at + path, "options": map[string]any{"disableCache": false, "includeCredentials": true}})
		a, _ := r["resource"].(map[string]any)
		return a
	}
	m := load("/map")
	same("a source map", m["success"], "true")
	same("its text", do("IO.read", map[string]any{"handle": m["stream"]}), `map[base64Encoded:false data:{"version":3} eof:false]`)
	same("its end", do("IO.read", map[string]any{"handle": m["stream"]}), `map[base64Encoded:false data: eof:true]`)
	do("IO.close", map[string]any{"handle": m["stream"]})
	same("a closed one", do("IO.read", map[string]any{"handle": m["stream"]})["error"], "Invalid stream handle")
	here := at
	at = strings.Replace(at, "127.0.0.1", "localhost", 1)
	m = load("/map")
	same("one of another site", do("IO.read", map[string]any{"handle": m["stream"]})["data"], `{"version":3}`)
	at = here
	m = load("/nothing")
	same("a missing source map", fmt.Sprint(m["success"], m["httpStatusCode"]), "false 404")
	if e := c.find(func(e event) bool { return e.Params.Request.URL == at+"/map" }); e != nil {
		t.Error("the panel is told of the source map's request")
	}

	tree := do("Page.getResourceTree", nil)["frameTree"].(map[string]any)["resources"]
	same("the files", tree, "[map[contentSize:41 mimeType:text/javascript type:Script url:"+at+"/kept.js]]")
	file := map[string]any{"frameId": s.FrameID(), "url": at + "/kept.js"}
	same("the text of one", do("Page.getResourceContent", file)["content"], "// GrÃ¶ÃŸe\nvar before = window.early;")
	file["url"] = at + "/./deep/../kept.js"
	same("the text by another way there", do("Page.getResourceContent", file)["base64Encoded"], "false")
	file["query"] = "EARLY"
	same("a search in it", do("Page.searchInResource", file)["result"], "[map[lineContent:var before = window.early; lineNumber:1]]")
	file["url"] = at + "/none"
	same("no file", do("Page.getResourceContent", file)["error"], "No resource with given URL found")

	same("sizes", do("Page.getLayoutMetrics", nil)["cssContentSize"], "map[height:2100 width:800 x:0 y:0]")
	picture := func(params map[string]any) string {
		t.Helper()
		data, _ := do("Page.captureScreenshot", params)["data"].(string)
		raw, _ := base64.StdEncoding.DecodeString(data)
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		r := img.Bounds()
		first := color.NRGBAModel.Convert(img.At(5, 5)).(color.NRGBA)
		last := color.NRGBAModel.Convert(img.At(r.Max.X-5, r.Max.Y-5)).(color.NRGBA)
		return fmt.Sprintf("%dx%d %v %v", r.Dx(), r.Dy(), first, last)
	}
	same("a picture", picture(map[string]any{}), "800x600 {0 0 255 255} {0 0 255 255}")
	same("a picture of all", picture(map[string]any{"captureBeyondViewport": true}), "800x2100 {0 0 255 255} {0 255 0 255}")
	same("a picture of a part", picture(map[string]any{"captureBeyondViewport": true, "clip": map[string]any{"x": 10, "y": 1990, "width": 30, "height": 20, "scale": 2}}),
		"60x40 {0 0 255 255} {0 255 0 255}")
	same("the page after them", run("innerWidth+' '+innerHeight+' '+devicePixelRatio+' '+scrollY"), "800 600 1 0")
}
